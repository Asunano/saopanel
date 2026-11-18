package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"sync/atomic"
	"syscall"
	"time"

	"saopanel/internal/api"
	"saopanel/internal/auth"
	"saopanel/internal/core/invoke"
	"saopanel/internal/core/nodehub"
	"saopanel/internal/core/registry"
	"saopanel/internal/core/store"
	"saopanel/internal/webui"
)

// app is everything serve() needs that outlives a single request.
type app struct {
	reg  *registry.Registry
	hub  *nodehub.Hub
	db   *store.DB
	auth *auth.Service
	ui   *webui.Assets
}

// serve starts the process and blocks until a signal or a listen error. The
// assembly lives in newApp; this function is only lifecycle.
func serve(rt *boot) error {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	// Last real request, used by the Tiny idle release. Health probes do not
	// count (see api.trackActivity).
	var lastActivity atomic.Int64
	lastActivity.Store(time.Now().UnixNano())
	if rt.prof.Tiny {
		go idleRelease(ctx, &lastActivity, rt.logger)
	}

	a, err := newApp(ctx, rt)
	if err != nil {
		return err
	}
	defer a.db.Close()

	// One-shot handback of the boot garbage (migrations, SQLite arenas, the
	// embedded SPA) before the first request, so a `ps` taken right after
	// startup sees the steady state, not the init peak.
	//
	// This is NOT tiny-only. Measured on this machine: the boot burst allocates
	// ~40MB of garbage in either profile; with GOGC=25 the second GC happens to
	// run at 39MB and reclaims it, with GOGC=50 the heap goal is 48MB so 43MB of
	// garbage just sits there (heap_alloc 43MB / RSS 53MB). The profile should
	// choose the steady-state budget, not whether boot garbage gets collected.
	// Still one-shot: 01 §1.2 row 9 forbids periodic forced collections.
	debug.FreeOSMemory()

	srv := rt.newServer(ctx, a, &lastActivity)
	ln, err := net.Listen("tcp", rt.listen)
	if err != nil {
		return fmt.Errorf("listen %s: %w", rt.listen, err)
	}
	rt.logStarted(a)

	serveErr := make(chan error, 1)
	go func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serveErr <- err
		}
	}()

	select {
	case <-ctx.Done():
		rt.logger.Info("shutdown signal received")
	case err := <-serveErr:
		return fmt.Errorf("serve: %w", err)
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return srv.Shutdown(shutdownCtx)
}

// logStarted keeps the entrance path out of the journal: the log would become
// the list of doors the gate exists to hide (06 §3.2.1). `saopanel url` prints
// it on demand.
func (rt *boot) logStarted(a *app) {
	rt.logger.Info("saopanel started",
		"version", Version, "listen", rt.listen, "data", rt.dataDir,
		"modules", a.reg.EnabledLen(), "disabled", len(rt.cfg.DisabledModules),
		"tools", len(a.reg.ToolNames()),
		"heartbeat", a.hub.Heartbeat(), "offline_after", a.hub.OfflineAfter(),
		"profile", rt.prof.Name, "sample_every", rt.prof.SampleEvery, "ring_points", rt.prof.RingPoints,
		"gate", rt.entrance.Enabled(), "gate_ttl", rt.entrance.TTL())
}

// newApp wires the long-lived services in dependency order.
func newApp(ctx context.Context, rt *boot) (*app, error) {
	reg, err := buildRegistry(time.Now())
	if err != nil {
		return nil, err
	}
	// Deployment-level module set. Unknown names fail startup: a typo must not
	// leave a module running that the operator believes is off.
	if err := reg.Disable(rt.cfg.DisabledModules...); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(rt.dataDir, 0o700); err != nil {
		return nil, fmt.Errorf("create data dir %s: %w", rt.dataDir, err)
	}

	// Node link (01 §4.9). Tools published under the "host" namespace are
	// executed by the agent on the node, not in the panel process.
	devToken := ""
	if rt.devMode {
		devToken = "dev"
	}
	hub := nodehub.New(nodehub.Options{
		Logger:      rt.logger,
		Token:       nodehub.LoadOrCreateToken(rt.dataDir, rt.logger),
		DevToken:    devToken,
		SampleEvery: rt.prof.SampleEvery,
		RingPoints:  rt.prof.RingPoints,
	})
	if err := hub.RegisterTools(reg); err != nil {
		return nil, err
	}
	go hub.SweepLoop(ctx)

	db, err := store.Open(ctx, filepath.Join(rt.dataDir, "saopanel.db"))
	if err != nil {
		return nil, fmt.Errorf("open store: %w", err)
	}
	authSvc := auth.New(db.SQL())
	if n, err := authSvc.Sweep(ctx); err != nil {
		rt.logger.Warn("session sweep failed", "err", err)
	} else if n > 0 {
		rt.logger.Info("expired sessions removed", "count", n)
	}
	go authSvc.SweepLoop(ctx, rt.logger)

	assets, err := webui.New()
	if err != nil {
		db.Close()
		return nil, err
	}
	return &app{reg: reg, hub: hub, db: db, auth: authSvc, ui: assets}, nil
}

// newServer builds the HTTP server. Timeouts are deliberate: a panel on a slow
// uplink must still answer /healthz, and an idle keep-alive must not pin memory.
func (rt *boot) newServer(ctx context.Context, a *app, activity *atomic.Int64) *http.Server {
	return &http.Server{
		Handler: api.New(api.Options{
			Logger:   rt.logger,
			Version:  Version,
			Commit:   Commit,
			DataDir:  rt.dataDir,
			DB:       a.db,
			Invoker:  invoke.NewDispatcher(a.reg, rt.logger),
			Nodes:    a.hub,
			Modules:  a.reg,
			Auth:     a.auth,
			Limiter:  auth.NewLimiter(),
			DevMode:  rt.devMode,
			Agent:    http.HandlerFunc(a.hub.HandleWS),
			Gate:     rt.entrance,
			SPA:      a.ui.Handler(),
			Activity: activity,
		}),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		IdleTimeout:       120 * time.Second,
		BaseContext:       func(net.Listener) context.Context { return ctx },
	}
}
