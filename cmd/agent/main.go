// Command agent is the node executor: it dials the control plane over WSS,
// runs tool argv and collects metrics without forking.
//
// M0-1 scope: flags (-version/-data/-config/-server), config precedence and
// lifecycle. The handshake, heartbeat and backoff reconnect land in M0-3, so
// this binary currently idles and logs — it never pretends to be connected.
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"saopanel/internal/core/config"
)

const (
	defaultDataDir    = "/var/lib/saopanel"
	defaultConfigPath = "/etc/saopanel/config.yaml"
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
		configFlag  = fs.String("config", defaultConfigPath, "config file; wins over -data")
		serverFlag  = fs.String("server", defaultServer, "control plane agent endpoint")
	)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *showVersion {
		fmt.Println(versionString())
		return nil
	}

	cfg, err := config.Load(*configFlag)
	if err != nil {
		return fmt.Errorf("config %s: %w", *configFlag, err)
	}

	logger := newLogger(cfg.LogLevel)
	slog.SetDefault(logger)

	dataDir := *dataFlag
	if cfg.DataDir != "" && cfg.DataDir != dataDir {
		logger.Warn("config overrides -data", "flag", dataDir, "config", cfg.DataDir)
		dataDir = cfg.DataDir
	}
	_ = filepath.Clean(dataDir)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	logger.Info("saopanel-agent started",
		"version", Version, "server", *serverFlag, "data", dataDir,
		"handshake", "pending M0-3")

	<-ctx.Done()
	logger.Info("saopanel-agent stopped")
	return nil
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
