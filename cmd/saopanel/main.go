// Command saopanel is the control plane: HTTP/SSE API, web UI, AI
// orchestration, scheduling and audit.
//
// M0-1 scope: flags (-version/-data/-config/-listen, plus -dev in dev builds),
// config precedence, data dir, sqlite store and /api/health. Business routes
// arrive with the module registry in M0-2 — nothing here may bypass it.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"saopanel/internal/api"
	"saopanel/internal/core/config"
	"saopanel/internal/core/store"
)

const (
	defaultDataDir    = "/var/lib/saopanel"
	defaultConfigPath = "/etc/saopanel/config.yaml"
	defaultListen     = "127.0.0.1:8080"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintf(os.Stderr, "saopanel: %v\n", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	fs := flag.NewFlagSet("saopanel", flag.ContinueOnError)
	var (
		showVersion = fs.Bool("version", false, "print version and exit")
		dataFlag    = fs.String("data", defaultDataDir, "data directory (db, snapshots, logs)")
		configFlag  = fs.String("config", defaultConfigPath, "config file; wins over -data/-listen")
		listenFlag  = fs.String("listen", defaultListen, "listen address")
	)
	devFlag := registerDevFlags(fs)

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

	// Precedence: defaults < flags < config file. -config is authoritative.
	dataDir := *dataFlag
	if cfg.DataDir != "" && cfg.DataDir != dataDir {
		logger.Warn("config overrides -data", "flag", dataDir, "config", cfg.DataDir)
		dataDir = cfg.DataDir
	}
	listen := *listenFlag
	if cfg.Listen != "" && cfg.Listen != listen {
		logger.Warn("config overrides -listen", "flag", listen, "config", cfg.Listen)
		listen = cfg.Listen
	}

	if devFlag != nil && *devFlag {
		listen = forceLoopback(listen, logger)
		logger.Warn("dev mode: authentication disabled", "listen", listen, "scope", "loopback only")
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return fmt.Errorf("create data dir %s: %w", dataDir, err)
	}
	db, err := store.Open(ctx, filepath.Join(dataDir, "saopanel.db"))
	if err != nil {
		return fmt.Errorf("open store: %w", err)
	}
	defer db.Close()

	srv := &http.Server{
		Handler: api.New(api.Options{
			Logger:  logger,
			Version: Version,
			Commit:  Commit,
			DataDir: dataDir,
			DB:      db,
		}),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		IdleTimeout:       120 * time.Second,
		BaseContext:       func(net.Listener) context.Context { return ctx },
	}

	ln, err := net.Listen("tcp", listen)
	if err != nil {
		return fmt.Errorf("listen %s: %w", listen, err)
	}
	logger.Info("saopanel started", "version", Version, "listen", listen, "data", dataDir)

	serveErr := make(chan error, 1)
	go func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serveErr <- err
		}
	}()

	select {
	case <-ctx.Done():
		logger.Info("shutdown signal received")
	case err := <-serveErr:
		return fmt.Errorf("serve: %w", err)
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return srv.Shutdown(shutdownCtx)
}

// forceLoopback keeps dev mode reachable only from this host: a dev build is
// never allowed to listen on a public interface, whatever -listen says.
func forceLoopback(addr string, logger *slog.Logger) string {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		logger.Warn("unparsable listen address, falling back to loopback", "addr", addr)
		return defaultListen
	}
	if host == "localhost" {
		return addr
	}
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		return addr
	}
	logger.Warn("dev mode forces 127.0.0.1", "requested", addr)
	return net.JoinHostPort("127.0.0.1", port)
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
