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

	"saopanel/internal/agentcore"
	"saopanel/internal/config"
	"saopanel/internal/core/profile"
	"saopanel/internal/jobs/appinstall"
	"saopanel/internal/paths"
)

const defaultServer = "wss://127.0.0.1:8080/agent"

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
	return runAgent(o, prof, logger, dataDir, server, token, cfg.Site, cfg.DockerSocket())
}

func parseAgentFlags(args []string) (agentOpts, error) {
	fs := flag.NewFlagSet("saopanel-agent", flag.ContinueOnError)
	var o agentOpts
	fs.BoolVar(&o.showVersion, "version", false, "print version and exit")
	fs.StringVar(&o.data, "data", defaultDataDir, "data directory")
	fs.StringVar(&o.config, "config", defaultConfigPath, "config file; wins over flags")
	fs.StringVar(&o.server, "server", defaultServer, "control plane agent endpoint (wss://)")
	fs.StringVar(&o.tokenFile, "token-file", defaultTokenPath, "file holding the node token (0600)")
	fs.BoolVar(&o.tiny, "tiny", false, "low-memory profile (05 §M0-5)")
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
	siteCfg config.Site, dockerSocket string) error {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	// data_dir is the installation root for both halves; everything the agent
	// touches is derived from it (docs/design/path-model.md).
	paths.SetRoot(dataDir)

	agent, err := agentcore.New(agentcore.Options{
		Server:       server,
		Token:        token,
		DataDir:      paths.AgentDir(),
		Root:         paths.Root(),
		Logger:       logger,
		Version:      Version,
		Tiny:         o.tiny,
		SampleEvery:  prof.SampleEvery,
		DockerSocket: dockerSocket,
		Site: agentcore.SiteOptions{
			NginxBin:    siteCfg.NginxBin,
			ConfDir:     siteCfg.ConfDir,
			IncludePath: siteCfg.IncludePath,
			WebRoot:     siteCfg.WebRoot,
			LogDir:      siteCfg.LogDir,
			// The trash is under the agent's own data directory by default,
			// which is where the unit grants writing.
			TrashDir: siteCfg.TrashDir,
			CertDir:  siteCfg.CertDir,
			AcmeRoot: siteCfg.AcmeRoot,
			// The site surface has to know where an installed nginx lives: the
			// app store's build is the one that serves on a machine without a
			// distro nginx, and it must be tested and reloaded with its own -c/-p.
			AppsRoot: paths.Apps(),
		},
	})
	if err != nil {
		return err
	}

	// Which half runs an app's process: systemd when the machine has it, the
	// agent itself in a container. Worth one line: an operator should not have to
	// guess why `systemctl status` knows nothing about an app that is running.
	logger.Info("service backend", "backend", appinstall.DefaultBackendKind())
	logger.Info("saopanel-agent started",
		"version", Version, "server", server, "data", dataDir,
		"node_id", agent.NodeID(), "tiny", o.tiny,
		"profile", prof.Name, "sample_every", prof.SampleEvery)
	if err := agent.Run(ctx); err != nil {
		return err
	}
	logger.Info("saopanel-agent stopped")
	return nil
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
