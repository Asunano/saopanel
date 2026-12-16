// Command agent is the node executor: it dials the control plane over WSS,
// answers tool calls and collects host metrics by reading /proc.
//
// M0-3 scope: handshake with a bearer token, 10s heartbeat, full snapshot after
// every (re)connect, exponential backoff with jitter, and host.info. The token
// is never placed in the URL — only in the Authorization header.
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"path/filepath"
	"saopanel/internal/agentcore"
	"saopanel/internal/config"
	"saopanel/internal/core/audit"
	"saopanel/internal/core/cronrepo"
	"saopanel/internal/core/jobrepo"
	"saopanel/internal/core/profile"
	"saopanel/internal/core/store"
	"saopanel/internal/jobs/appinstall"
	"saopanel/internal/paths"
	"saopanel/internal/selfbackup"
)

const defaultServer = "wss://127.0.0.1:8080/agent"

// nodeClientID is the client identity the agent's own HTTP API authenticates as
// (agentcore.apiClientIDLocal). Node audit rows carry it so a row from the local
// admin surface is distinguishable from one written for a panel call.
const nodeClientID = "local"

// The defaults are the layout's, evaluated once at startup: the unit passes both
// paths explicitly, so these are for a hand-started agent.
var (
	defaultDataDir    = paths.DefaultRoot
	defaultConfigPath = paths.AgentConfig()
	defaultTokenPath  = paths.AgentToken()
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintf(os.Stderr, "saopanel-agent: %v\n", err)
		os.Exit(1)
	}
}

// agentOpts is the command line before the config file gets a say.
type agentOpts struct {
	data        string
	config      string
	server      string
	tokenFile   string
	tiny        bool
	showVersion bool
	token       *string
	explicit    map[string]bool
}

func run(args []string) error {
	// A job scope child (M2-C) is not the daemon: it parses no config, dials
	// nothing, and exits with the job's status.
	if len(args) > 0 && args[0] == "run-job" {
		return runJobCommand(args[1:])
	}
	o, err := parseAgentFlags(args)
	if err != nil {
		return err
	}
	if o.showVersion {
		fmt.Println(versionString())
		return nil
	}

	prof := profile.Agent(o.tiny)
	if err := prof.Apply(); err != nil {
		return fmt.Errorf("memory profile: %w", err)
	}
	cfg, err := config.Load(o.config)
	if err != nil {
		return fmt.Errorf("config %s: %w", o.config, err)
	}
	logger := newLogger(cfg.LogLevel)
	slog.SetDefault(logger)

	dataDir, server := resolveTargets(o, cfg, logger)
	token, source, err := resolveToken(o.token, o.tokenFile, cfg.Token)
	if err != nil {
		return err
	}
	if source != "flag" {
		logger.Debug("node token loaded", "source", source)
	}
	return runAgent(o, prof, logger, dataDir, server, token, cfg.Site, cfg.DockerSocket(), cfg.Agent.API, cfg.LogLifecycle, cfg.SelfBackup)
}

func parseAgentFlags(args []string) (agentOpts, error) {
	fs := flag.NewFlagSet("saopanel-agent", flag.ContinueOnError)
	var o agentOpts
	fs.BoolVar(&o.showVersion, "version", false, "print version and exit")
	fs.StringVar(&o.data, "data", defaultDataDir, "data directory")
	fs.StringVar(&o.config, "config", defaultConfigPath, "config file; wins over flags")
	fs.StringVar(&o.server, "server", defaultServer, "control plane agent endpoint (wss://)")
	fs.StringVar(&o.tokenFile, "token-file", defaultTokenPath, "file holding the node token (0600)")
	fs.BoolVar(&o.tiny, "tiny", false, "low-memory profile fallback (deprecated; panel settings apply on connect)")
	// -token is compiled into dev builds only; production reads the file. The
	// token must never appear in argv: ps shows it to every local user.
	o.token = registerTokenFlag(fs)
	if err := fs.Parse(args); err != nil {
		return o, err
	}
	o.explicit = map[string]bool{}
	fs.Visit(func(f *flag.Flag) { o.explicit[f.Name] = true })
	return o, nil
}

// resolveTargets applies the documented precedence (flags < config) and warns
// only when the operator typed a conflicting flag.
func resolveTargets(o agentOpts, cfg config.Config, logger *slog.Logger) (string, string) {
	dataDir, server := o.data, o.server
	if cfg.DataDir != "" {
		if o.explicit["data"] && cfg.DataDir != dataDir {
			logger.Warn("config overrides -data", "flag", dataDir, "config", cfg.DataDir)
		}
		dataDir = cfg.DataDir
	}
	if cfg.Server != "" {
		if o.explicit["server"] && cfg.Server != server {
			logger.Warn("config overrides -server", "flag", server, "config", cfg.Server)
		}
		server = cfg.Server
	}
	return dataDir, server
}

func runAgent(o agentOpts, prof profile.Profile, logger *slog.Logger, dataDir, server, token string,
	siteCfg config.Site, dockerSocket string, apiCfg config.AgentAPI, logCfg config.LogLifecycle, selfCfg config.SelfBackup) error {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	// data_dir is the installation root for both halves (docs/design/path-model.md).
	paths.SetRoot(dataDir)

	nodeDB, err := openNodeDB(ctx)
	if err != nil {
		return err
	}
	defer nodeDB.Close()
	agent, err := agentcore.New(agentcore.Options{
		Server:       server,
		Token:        token,
		TokenFile:    o.tokenFile,
		DataDir:      paths.AgentDir(),
		Root:         paths.Root(),
		DB:           nodeDB,
		Logger:       logger,
		Version:      Version,
		Tiny:         o.tiny,
		SampleEvery:  prof.SampleEvery,
		DockerSocket: dockerSocket,
		Site:         agentSiteOptions(siteCfg),
	})
	if err != nil {
		return err
	}

	// Fail closed: without a verifiable trail the agent must not run.
	auditSink, err := installAuditSink(ctx, nodeDB, agent.NodeID(), logger)
	if err != nil {
		return err
	}
	defer auditSink.Close()

	stopAPI, apiLocalURL, err := startAgentSurface(ctx, agent, nodeDB, apiCfg, logCfg, selfCfg, o.config, logger)
	if err != nil {
		return err
	}
	defer stopAPI()

	// P8-2b: the data-plane tunnel goes up after the listener it proxies to
	// exists, and never blocks or fails the agent (plan 20 §8). It is skipped
	// for transport mtls: the tunnel proxy speaks plaintext loopback HTTP, so
	// the panel calls the advertised mTLS origin directly.
	startAgentTunnel(ctx, apiLocalURL, server, o.tokenFile, token, apiCfg, logger)

	// Which half runs an app's process: systemd when the machine has it, the
	// agent itself in a container. Worth one line: an operator should not have to
	// guess why `systemctl status` knows nothing about an app that is running.
	logger.Info("service backend", "backend", appinstall.DefaultBackendKind())
	logAgentStartup(logger, o, prof, agent, server, dataDir)
	if err := agent.Run(ctx); err != nil {
		return err
	}
	logger.Info("saopanel-agent stopped")
	return nil
}

// startJobRunner starts the node job worker and the cron scheduler. The domain
// modules own their kinds; the appstore and cron executors are registered here
// because the agent is the only thing that can run a scope child. An unwired
// kind fails its job instead of sitting in the queue forever. Both loops exit
// with ctx; a job still executing then stays running and the next start marks
// it interrupted.
func startJobRunner(ctx context.Context, agent *agentcore.Agent, db *store.DB, logger *slog.Logger) {
	if agent == nil || db == nil || db.SQL() == nil {
		logger.Error("job runner not started: node database is unavailable")
		return
	}
	repo := jobrepo.New(db.SQL(), agent.NodeID(), time.Now)
	runner := agentcore.NewJobRunner(repo, logger, agentcore.JobRunnerOptions{})
	cronRepo := cronrepo.New(db.SQL(), agent.NodeID(), time.Now)
	// Registered before Run so the first job the API queued finds a handler.
	// Missing app paths or a missing cron store do not skip the registration:
	// an app job fails at execution with the child's error, and a cron job runs
	// but cannot record its last run.
	agentcore.RegisterAppstoreExecutors(agent, runner, db)
	agentcore.RegisterCronExecutors(agent, runner, cronRepo, db)
	agentcore.RegisterDatabaseExecutors(agent, runner, db)
	go func() {
		if err := runner.Run(ctx); err != nil {
			logger.Error("job runner stopped", "err", err)
		}
	}()
	// One scheduler per agent. It shares the runner's job store, so a tick can
	// never queue into a different queue than the worker drains, and it starts
	// only after the API is listening (startJobRunner is called there).
	sched := agentcore.NewCronScheduler(cronRepo, repo, logger, time.Now, nil)
	go sched.Run(ctx)
}

// logAgentStartup reports the identity and profile the process came up with.
func logAgentStartup(logger *slog.Logger, o agentOpts, prof profile.Profile, agent *agentcore.Agent,
	server, dataDir string) {
	logger.Info("saopanel-agent started",
		"version", Version, "server", server, "data", dataDir,
		"node_id", agent.NodeID(), "tiny", o.tiny,
		"profile", prof.Name, "sample_every", prof.SampleEvery,
		"api_addr", agent.APIAddr())
}

// installAuditSink opens the node's hash chain and makes it the process sink.
// The structured journal line stays as the second sink so journalctl-based
// diagnostics keep working; the caller owns Close so the queue drains before
// the database handle is closed.
func installAuditSink(ctx context.Context, db *store.DB, nodeID string,
	logger *slog.Logger) (*audit.NodeSink, error) {
	sink, err := audit.NewNodeSink(audit.NodeOptions{
		DB:       db.SQL(),
		NodeID:   nodeID,
		ClientID: nodeClientID,
		Logger:   logger,
	})
	if err != nil {
		return nil, fmt.Errorf("node audit sink: %w", err)
	}
	audit.SetSink(audit.MultiSink{Sinks: []audit.Sink{audit.NewLogSink(logger), sink}})
	sink.Start(ctx)
	return sink, nil
}

// openNodeDB opens the agent's own database (P1-7). It is opened at startup so
// an unwritable or broken state/node.db stops the agent instead of surfacing at
// the first audit write; the audit sink writes into it from the first event.
func openNodeDB(ctx context.Context) (*store.DB, error) {
	db, err := store.OpenNode(ctx, paths.NodeDB())
	if err != nil {
		return nil, fmt.Errorf("node db %s: %w", paths.NodeDB(), err)
	}
	return db, nil
}

// agentSiteOptions is where nginx, the web root and the trash live for this
// agent. Zero values keep the documented defaults.
func agentSiteOptions(c config.Site) agentcore.SiteOptions {
	return agentcore.SiteOptions{
		NginxBin:    c.NginxBin,
		ConfDir:     c.ConfDir,
		IncludePath: c.IncludePath,
		WebRoot:     c.WebRoot,
		LogDir:      c.LogDir,
		// The trash is under the agent's own data directory by default, which is
		// where the unit grants writing.
		TrashDir: c.TrashDir,
		CertDir:  c.CertDir,
		AcmeRoot: c.AcmeRoot,
		// The site surface has to know where an installed nginx lives: the app
		// store's build is the one that serves on a machine without a distro
		// nginx, and it must be tested and reloaded with its own -c/-p.
		AppsRoot: paths.Apps(),
	}
}

// resolveToken returns the node token and where it came from. Precedence is
// dev flag (only compiled with -tags dev) > token file (0600) > config file.
//
// The permission check is deliberate: a token file readable by other users is
// a token leak, and silently accepting it would teach operators the wrong
// habit.
func resolveToken(flagToken *string, path, configToken string) (string, string, error) {
	if flagToken != nil && *flagToken != "" {
		return *flagToken, "flag", nil
	}

	if path != "" {
		fi, err := os.Stat(path)
		switch {
		case err == nil:
			if perm := fi.Mode().Perm(); perm&0o077 != 0 {
				return "", "", fmt.Errorf("token file %s is mode %04o, want 0600", path, perm)
			}
			raw, err := os.ReadFile(path)
			if err != nil {
				return "", "", fmt.Errorf("read token file %s: %w", path, err)
			}
			if tok := strings.TrimSpace(string(raw)); tok != "" {
				return tok, path, nil
			}
		case os.IsNotExist(err):
			// Fall through to the config file: a hand-started agent on a
			// laptop does not have /etc/saopanel yet.
		default:
			return "", "", fmt.Errorf("stat token file %s: %w", path, err)
		}
	}

	if configToken != "" {
		return configToken, "config", nil
	}
	return "", "", fmt.Errorf("node token is missing: create %s (0600) or use `saopanel-agent enroll`", path)
}

func newLogger(level string) *slog.Logger {
	var lv slog.Level
	switch strings.ToLower(strings.TrimSpace(level)) {
	case "debug":
		lv = slog.LevelDebug
	case "warn":
		lv = slog.LevelWarn
	case "error":
		lv = slog.LevelError
	default:
		lv = slog.LevelInfo
	}
	return slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: lv}))
}

func startAgentSurface(ctx context.Context, agent *agentcore.Agent, db *store.DB,
	apiCfg config.AgentAPI, logCfg config.LogLifecycle, selfCfg config.SelfBackup, configPath string, logger *slog.Logger) (func(), string, error) {
	// Repair the installed-app ledger before the API answers GET /v1/apps: an
	// app installed before its row was written is running, and the panel must
	// not show it as "not installed".
	reconcileInstalledApps(ctx, agent, db, logger)
	life, err := newAgentLogLife(logCfg, configPath, logger)
	if err != nil {
		return nil, "", err
	}
	life.Start(ctx)
	backupDir := config.Config{SelfBackup: selfCfg}.SelfBackupSettings(filepath.Join(paths.Backups(), "panel"))
	backups, err := selfbackup.New(selfbackup.Options{
		DB: db.SQL(), DBPath: paths.DB(), Dir: backupDir.Dir,
		AuthKeyPath: paths.AuthKey(), ConfigPath: configPath,
		Version: Version, Commit: Commit,
		Enabled: backupDir.Enabled, Keep: backupDir.Keep, At: backupDir.At,
		Logger: logger,
	})
	if err != nil {
		return nil, "", fmt.Errorf("panel backups: %w", err)
	}
	backups.Start(ctx)
	stopAPI, localURL, err := startAgentAPI(ctx, agent, db, apiCfg, life, backups, logger)
	if err != nil {
		return nil, "", err
	}
	startJobRunner(ctx, agent, db, logger)
	return stopAPI, localURL, nil
}
