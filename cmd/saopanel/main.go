// Command saopanel is the control plane: HTTP/SSE API, web UI, AI
// orchestration, scheduling and audit.
//
// M0-4 scope: the node link from M0-3 plus the web skeleton — embedded SPA,
// session login, /api/modules and a dashboard driven by /api/nodes. Nothing
// here may bypass the registry (red line 4).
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
	"runtime"
	"runtime/debug"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"saopanel/internal/api"
	"saopanel/internal/auth"
	"saopanel/internal/config"
	"saopanel/internal/core/invoke"
	"saopanel/internal/core/nodehub"
	"saopanel/internal/core/profile"
	"saopanel/internal/core/registry"
	"saopanel/internal/core/store"
	"saopanel/internal/modules"
	"saopanel/internal/webui"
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
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		switch args[0] {
		case "module":
			return runModuleCmd(args[1:])
		case "help":
			usage()
			return nil
		default:
			return fmt.Errorf("unknown command %q (try: saopanel module list)", args[0])
		}
	}

	fs := flag.NewFlagSet("saopanel", flag.ContinueOnError)
	var (
		showVersion = fs.Bool("version", false, "print version and exit")
		dataFlag    = fs.String("data", defaultDataDir, "data directory (db, snapshots, logs)")
		configFlag  = fs.String("config", defaultConfigPath, "config file; wins over -data/-listen")
		listenFlag  = fs.String("listen", defaultListen, "listen address")
		tinyFlag    = fs.Bool("tiny", false, "low-memory profile (01 §1.2, 05 §M0-5)")
	)
	devFlag := registerDevFlags(fs)

	if err := fs.Parse(args); err != nil {
		return err
	}
	if *showVersion {
		fmt.Println(versionString())
		return nil
	}

	prof := profile.Panel(*tinyFlag)
	if err := prof.Apply(); err != nil {
		return fmt.Errorf("memory profile: %w", err)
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

	// Last real request, used by the Tiny idle release. Health probes do not
	// count (see api.trackActivity).
	var lastActivity atomic.Int64
	lastActivity.Store(time.Now().UnixNano())
	if prof.Tiny {
		go idleRelease(ctx, &lastActivity, logger)
	}

	reg, err := buildRegistry(time.Now())
	if err != nil {
		return err
	}
	// Deployment-level module set. Unknown names fail startup: a typo must not
	// leave a module running that the operator believes is off.
	if err := reg.Disable(cfg.DisabledModules...); err != nil {
		return err
	}

	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return fmt.Errorf("create data dir %s: %w", dataDir, err)
	}

	// Node link (01 §4.9). Tools published under the "host" namespace are
	// executed by the agent on the node, not in the panel process.
	devToken := ""
	if devFlag != nil && *devFlag {
		devToken = "dev"
	}
	hub := nodehub.New(nodehub.Options{
		Logger:      logger,
		Token:       nodehub.LoadOrCreateToken(dataDir, logger),
		DevToken:    devToken,
		SampleEvery: prof.SampleEvery,
		RingPoints:  prof.RingPoints,
	})
	if err := hub.RegisterTools(reg); err != nil {
		return err
	}
	go hub.SweepLoop(ctx)

	db, err := store.Open(ctx, filepath.Join(dataDir, "saopanel.db"))
	if err != nil {
		return fmt.Errorf("open store: %w", err)
	}
	defer db.Close()

	authSvc := auth.New(db.SQL())
	if n, err := authSvc.Sweep(ctx); err != nil {
		logger.Warn("session sweep failed", "err", err)
	} else if n > 0 {
		logger.Info("expired sessions removed", "count", n)
	}
	go func() {
		t := time.NewTicker(time.Hour)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				if _, err := authSvc.Sweep(ctx); err != nil {
					logger.Warn("session sweep failed", "err", err)
				}
			}
		}
	}()

	assets, err := webui.New()
	if err != nil {
		return err
	}

	if prof.Tiny {
		// One-shot handback of the boot garbage (migrations, SQLite arenas,
		// embedded SPA parse) before the first request, so a `ps` taken right
		// after startup sees the steady state, not the init peak. Not a timer
		// and not per-heartbeat: 01 §1.2 explicitly forbids periodic forced
		// collections.
		debug.FreeOSMemory()
	}

	srv := &http.Server{
		Handler: api.New(api.Options{
			Logger:   logger,
			Version:  Version,
			Commit:   Commit,
			DataDir:  dataDir,
			DB:       db,
			Invoker:  invoke.NewDispatcher(reg, logger),
			Nodes:    hub,
			Modules:  reg,
			Auth:     authSvc,
			Limiter:  auth.NewLimiter(),
			DevMode:  devFlag != nil && *devFlag,
			Agent:    http.HandlerFunc(hub.HandleWS),
			SPA:      assets.Handler(),
			Activity: &lastActivity,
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
	logger.Info("saopanel started",
		"version", Version, "listen", listen, "data", dataDir,
		"modules", reg.EnabledLen(), "disabled", len(cfg.DisabledModules),
		"tools", len(reg.ToolNames()),
		"heartbeat", hub.Heartbeat(), "offline_after", hub.OfflineAfter(),
		"profile", prof.Name, "sample_every", prof.SampleEvery, "ring_points", prof.RingPoints)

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

// buildRegistry assembles the module registry. Shared by serve and module list
// so the CLI can never drift from what the server actually registers.
func buildRegistry(started time.Time) (*registry.Registry, error) {
	reg := registry.New()
	reg.SetBuildInfo(registry.BuildInfo{
		Version:   Version,
		Commit:    Commit,
		GoVersion: runtime.Version(),
		Started:   started,
	})
	if err := modules.Register(reg); err != nil {
		return nil, err
	}
	return reg, nil
}

func runModuleCmd(args []string) error {
	if len(args) == 0 || args[0] != "list" {
		return fmt.Errorf("usage: saopanel module list")
	}
	if len(args) > 1 {
		return fmt.Errorf("usage: saopanel module list")
	}

	reg, err := buildRegistry(time.Now())
	if err != nil {
		return err
	}
	// One line per module, no header: the output is consumed by scripts and by
	// the module-count regression check.
	for _, m := range reg.Menus() {
		fmt.Printf("%s\t%s\n", m.Name, m.Title)
	}
	return nil
}

func usage() {
	fmt.Print(`saopanel — lightweight AI server panel

usage:
  saopanel [flags]
  saopanel module list     list registered modules (one per line)

flags:
  -version            print version and exit
  -data <dir>         data directory (default /var/lib/saopanel)
  -config <file>      config file, wins over -data/-listen
  -listen <addr>      listen address (default 127.0.0.1:8080)
  -tiny               low-memory profile: GOGC=25, GOMEMLIMIT=48MiB, 60s samples
`)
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

// idleRelease hands the heap back after ten minutes without a real request
// (01 §1.2 row 9, Tiny only). It is deliberately not a periodic forced GC:
// the check runs once a minute, but a collection only happens when the panel
// has actually been idle for the full window, at most once per window.
func idleRelease(ctx context.Context, last *atomic.Int64, log *slog.Logger) {
	const idleAfter = 10 * time.Minute
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	var lastRelease time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-t.C:
			idle := now.Sub(time.Unix(0, last.Load()))
			if idle < idleAfter || now.Sub(lastRelease) < idleAfter {
				continue
			}
			debug.FreeOSMemory()
			lastRelease = now
			log.Info("idle heap released", "idle", idle.Round(time.Second))
		}
	}
}
