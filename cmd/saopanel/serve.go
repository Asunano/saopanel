package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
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
	"saopanel/internal/api/sse"
	"saopanel/internal/auth"
	"saopanel/internal/core/approval"
	"saopanel/internal/core/invoke"
	"saopanel/internal/core/nodehub"
	"saopanel/internal/core/policy"
	"saopanel/internal/core/registry"
	"saopanel/internal/core/rt"
	"saopanel/internal/core/safety/pipeline"
	"saopanel/internal/core/safety/snapshot"
	"saopanel/internal/core/store"
	"saopanel/internal/core/supervisor"
	"saopanel/internal/jobs"
	"saopanel/internal/jobs/process"
	"saopanel/internal/modules"
	filepkg "saopanel/internal/modules/file"
	logspkg "saopanel/internal/modules/logs"
	"saopanel/internal/store/writer"
	"saopanel/internal/webui"
)

// app is everything serve() needs that outlives a single request.
type app struct {
	reg     *registry.Registry
	hub     *nodehub.Hub
	db      *store.DB
	writer  *writer.Writer
	auth    *auth.Service
	jobs    *jobs.Service
	sup     *supervisor.Supervisor
	streams *sse.Hub
	appr    *approval.Service
	ui      *webui.Assets
	// pol is the live allowlist: invoke enforces module root declarations
	// against it, so it must be the same instance the file module uses.
	pol *policy.Policy
}

// close releases services in reverse dependency order: jobs first (they write),
// then the writer, then the database they both use.
func (a *app) close() {
	if a.jobs != nil {
		a.jobs.Shutdown()
	}
	if a.writer != nil {
		a.writer.Close()
	}
	if a.sup != nil {
		a.sup.Close()
	}
	if a.db != nil {
		a.db.Close()
	}
}

// serve starts the process and blocks until a signal or a listen error. The
// assembly lives in newApp; this function is only lifecycle.
func serve(b *boot) error {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	// Last real request, used by the Tiny idle release. Health probes do not
	// count (see api.trackActivity).
	var lastActivity atomic.Int64
	lastActivity.Store(time.Now().UnixNano())
	if b.prof.Tiny {
		rt.Go("panel.idle", func(context.Context) { idleRelease(ctx, &lastActivity, b.logger) })
	}

	a, err := newApp(ctx, b)
	if err != nil {
		return err
	}
	defer a.close()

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

	srv := b.newServer(ctx, a, &lastActivity)
	ln, err := net.Listen("tcp", b.listen)
	if err != nil {
		return fmt.Errorf("listen %s: %w", b.listen, err)
	}
	b.logStarted(a)

	serveErr := make(chan error, 1)
	rt.Go("panel.http", func(context.Context) {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serveErr <- err
		}
	})

	select {
	case <-ctx.Done():
		b.logger.Info("shutdown signal received")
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
func (b *boot) logStarted(a *app) {
	b.logger.Info("saopanel started",
		"version", Version, "listen", b.listen, "data", b.dataDir,
		"modules", a.reg.EnabledLen(), "disabled", len(b.cfg.DisabledModuleList()),
		"tools", len(a.reg.ToolNames()),
		"heartbeat", a.hub.Heartbeat(), "offline_after", a.hub.OfflineAfter(),
		"profile", b.prof.Name, "sample_every", b.prof.SampleEvery, "ring_points", b.prof.RingPoints,
		"gate", b.gateState(),
		"jobs_isolation", a.jobs.Isolation())
}

// core is the storage + safety half of the panel, built before the modules so
// a module can never hold a nil pipeline.
type core struct {
	db    *store.DB
	w     *writer.Writer
	pol   *policy.Policy
	snaps *snapshot.Store
	appr  *approval.Service
	pipe  *pipeline.Pipeline
}

func (c *core) close() {
	if c.w != nil {
		c.w.Close()
	}
	if c.db != nil {
		c.db.Close()
	}
}

func openCore(ctx context.Context, b *boot) (*core, error) {
	if err := os.MkdirAll(b.dataDir, 0o700); err != nil {
		return nil, fmt.Errorf("create data dir %s: %w", b.dataDir, err)
	}
	db, err := store.Open(ctx, filepath.Join(b.dataDir, "saopanel.db"))
	if err != nil {
		return nil, fmt.Errorf("open store: %w", err)
	}
	c := &core{db: db}
	w, err := writer.Open(db.SQL(), writer.Options{Logger: b.logger})
	if err != nil {
		c.close()
		return nil, err
	}
	c.w = w
	w.Start(ctx)

	c.pol = policy.New(policy.Options{DataDir: b.dataDir})
	c.snaps = snapshot.New(filepath.Join(b.dataDir, "snapshots"), snapshot.Options{})
	appr, err := approval.New(approval.Options{DB: db.SQL(), Writer: w, Logger: b.logger})
	if err != nil {
		c.close()
		return nil, err
	}
	c.appr = appr
	pipe, err := pipeline.New(pipeline.Options{Policy: c.pol, Snapshots: c.snaps, Logger: b.logger})
	if err != nil {
		c.close()
		return nil, err
	}
	c.pipe = pipe
	return c, nil
}

// newApp wires the long-lived services in dependency order.
func newApp(ctx context.Context, b *boot) (*app, error) {
	c, err := openCore(ctx, b)
	if err != nil {
		return nil, err
	}
	reg, err := buildRegistry(time.Now(), modules.Deps{
		File: filepkg.Deps{Policy: c.pol, Pipeline: c.pipe, Approvals: c.appr, DataDir: b.dataDir, Logger: b.logger},
		Logs: logspkg.Deps{Sources: logspkg.DefaultSources(b.dataDir), Logger: b.logger},
	})
	if err != nil {
		c.close()
		return nil, err
	}
	// Deployment-level module set: `disabled_modules` plus the dedicated
	// switches (today `ai.enabled`). Unknown names fail startup: a typo must
	// not leave a module running that the operator believes is off.
	if err := reg.Disable(b.cfg.DisabledModuleList()...); err != nil {
		c.close()
		return nil, err
	}

	hub, err := newHub(b, reg)
	if err != nil {
		c.close()
		return nil, err
	}
	rt.Go("nodehub.sweep", func(context.Context) { hub.SweepLoop(ctx) })

	a := &app{reg: reg, hub: hub, db: c.db, writer: c.w, streams: sse.NewHub(), appr: c.appr, pol: c.pol}
	a.sup = supervisor.New(supervisor.Options{Logger: b.logger, Registry: reg})
	if err := a.startModules(ctx, b); err != nil {
		a.close()
		return nil, err
	}
	rt.Go("approval.sweep", func(context.Context) { sweepApprovals(ctx, c.appr, b.logger) })
	rt.Go("snapshot.purge", func(context.Context) { purgeSnapshots(ctx, c.snaps, b.logger) })

	svc, err := jobs.New(jobs.Options{
		DB: c.db.SQL(), Writer: c.w, Runner: process.New(process.Options{Logger: b.logger}),
		Logger: b.logger, DataDir: b.dataDir, DBPath: filepath.Join(b.dataDir, "saopanel.db"),
	})
	if err != nil {
		a.close()
		return nil, err
	}
	a.jobs = svc
	svc.Start(ctx)

	if err := a.wireAuth(ctx, b, c.db); err != nil {
		a.close()
		return nil, err
	}
	a.ui, err = webui.New()
	if err != nil {
		a.close()
		return nil, err
	}
	return a, nil
}

// sweepApprovals expires pending rows every minute. The five-minute window is
// enforced by Consume too; the sweep keeps the table honest for the UI.
func sweepApprovals(ctx context.Context, appr *approval.Service, log *slog.Logger) {
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			if n, err := appr.Sweep(ctx); err != nil {
				log.Warn("approval sweep", "err", err)
			} else if n > 0 {
				log.Info("approvals expired", "count", n)
			}
		}
	}
}

// purgeSnapshots drops snapshot directories older than seven days.
func purgeSnapshots(ctx context.Context, snaps *snapshot.Store, log *slog.Logger) {
	tick := time.NewTicker(6 * time.Hour)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			if n, err := snaps.Purge(); err != nil {
				log.Warn("snapshot purge", "removed", n, "err", err)
			} else if n > 0 {
				log.Info("snapshots purged", "removed", n)
			}
		}
	}
}

func newHub(b *boot, reg *registry.Registry) (*nodehub.Hub, error) {
	devToken := ""
	if b.devMode {
		devToken = "dev"
	}
	hub := nodehub.New(nodehub.Options{
		Logger:      b.logger,
		Token:       nodehub.LoadOrCreateToken(b.dataDir, b.logger),
		DevToken:    devToken,
		SampleEvery: b.prof.SampleEvery,
		RingPoints:  b.prof.RingPoints,
	})
	if err := hub.RegisterTools(reg); err != nil {
		return nil, err
	}
	return hub, nil
}

func (a *app) wireAuth(ctx context.Context, b *boot, db *store.DB) error {
	a.auth = auth.New(db.SQL())
	if n, err := a.auth.Sweep(ctx); err != nil {
		b.logger.Warn("session sweep failed", "err", err)
	} else if n > 0 {
		b.logger.Info("expired sessions removed", "count", n)
	}
	rt.Go("auth.sweep", func(context.Context) { a.auth.SweepLoop(ctx, b.logger) })
	return nil
}

// startModules calls Start once per enabled module. One module that cannot
// start is logged and left unhealthy; the rest of the panel still serves.
func (a *app) startModules(ctx context.Context, b *boot) error {
	for _, name := range a.reg.Names() {
		if a.reg.IsDisabled(name) {
			continue
		}
		if err := a.sup.Start(ctx, name); err != nil {
			b.logger.Warn("module did not start", "module", name, "err", err)
		}
	}
	return nil
}

// newServer builds the HTTP server. Timeouts are deliberate: a panel on a slow
// uplink must still answer /healthz, and an idle keep-alive must not pin memory.
func (b *boot) newServer(ctx context.Context, a *app, activity *atomic.Int64) *http.Server {
	return &http.Server{
		Handler: api.New(api.Options{
			Logger:    b.logger,
			Version:   Version,
			Commit:    Commit,
			DataDir:   b.dataDir,
			DB:        a.db,
			Invoker:   invoke.NewDispatcher(a.reg, b.logger, a.appr, a.pol),
			Approvals: a.appr,
			Nodes:     a.hub,
			Modules:   a.reg,
			Auth:      a.auth,
			Limiter:   auth.NewLimiter(),
			DevMode:   b.devMode,
			Agent:     http.HandlerFunc(a.hub.HandleWS),
			Gate:      b.entrance,
			Jobs:      a.jobs,
			Streams:   a.streams,
			SPA:       a.ui.Handler(),
			Activity:  activity,
		}),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		IdleTimeout:       120 * time.Second,
		BaseContext:       func(net.Listener) context.Context { return ctx },
	}
}
