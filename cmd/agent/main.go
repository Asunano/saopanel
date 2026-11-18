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
)

const (
	defaultDataDir    = "/var/lib/saopanel"
	defaultConfigPath = "/etc/saopanel/config.yaml"
	defaultTokenPath  = "/etc/saopanel/agent.token"
	defaultServer     = "wss://127.0.0.1:8080/agent"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintf(os.Stderr, "saopanel-agent: %v\n", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	fs := flag.NewFlagSet("saopanel-agent", flag.ContinueOnError)
	var (
		showVersion = fs.Bool("version", false, "print version and exit")
		dataFlag    = fs.String("data", defaultDataDir, "data directory")
		configFlag  = fs.String("config", defaultConfigPath, "config file; wins over flags")
		serverFlag  = fs.String("server", defaultServer, "control plane agent endpoint (wss://)")
		tokenFile   = fs.String("token-file", defaultTokenPath, "file holding the node token (0600)")
		tinyFlag    = fs.Bool("tiny", false, "low-memory profile (05 §M0-5)")
	)
	// -token is compiled into dev builds only; production reads the file. The
	// token must never appear in argv: ps shows it to every local user.
	tokenFlag := registerTokenFlag(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	explicit := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { explicit[f.Name] = true })
	if *showVersion {
		fmt.Println(versionString())
		return nil
	}

	prof := profile.Agent(*tinyFlag)
	if err := prof.Apply(); err != nil {
		return fmt.Errorf("memory profile: %w", err)
	}

	cfg, err := config.Load(*configFlag)
	if err != nil {
		return fmt.Errorf("config %s: %w", *configFlag, err)
	}

	logger := newLogger(cfg.LogLevel)
	slog.SetDefault(logger)

	dataDir := *dataFlag
	if cfg.DataDir != "" {
		if explicit["data"] && cfg.DataDir != dataDir {
			logger.Warn("config overrides -data", "flag", dataDir, "config", cfg.DataDir)
		}
		dataDir = cfg.DataDir
	}
	server := *serverFlag
	if cfg.Server != "" {
		if explicit["server"] && cfg.Server != server {
			logger.Warn("config overrides -server", "flag", server, "config", cfg.Server)
		}
		server = cfg.Server
	}
	token, source, err := resolveToken(tokenFlag, *tokenFile, cfg.Token)
	if err != nil {
		return err
	}
	if source != "flag" {
		logger.Debug("node token loaded", "source", source)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	agent, err := agentcore.New(agentcore.Options{
		Server:      server,
		Token:       token,
		DataDir:     dataDir,
		Logger:      logger,
		Version:     Version,
		Tiny:        *tinyFlag,
		SampleEvery: prof.SampleEvery,
	})
	if err != nil {
		return err
	}

	logger.Info("saopanel-agent started",
		"version", Version, "server", server, "data", dataDir,
		"node_id", agent.NodeID(), "tiny", *tinyFlag,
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
