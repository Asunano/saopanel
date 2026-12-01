package main

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"os/signal"
	"sync/atomic"
	"syscall"
	"time"

	"saopanel/internal/api"
	"saopanel/internal/auth"
	"saopanel/internal/core/approval"
	"saopanel/internal/core/audit"
	"saopanel/internal/core/invoke"
	"saopanel/internal/core/nodehub"
	"saopanel/internal/core/policy"
	"saopanel/internal/core/registry"
	"saopanel/internal/core/rt"
	"saopanel/internal/core/sse"
	"saopanel/internal/core/store"
	"saopanel/internal/core/supervisor"
	"saopanel/internal/jobs"
	aipkg "saopanel/internal/modules/ai"
	appstorepkg "saopanel/internal/modules/appstore"
	cronpkg "saopanel/internal/modules/cron"
	databasepkg "saopanel/internal/modules/database"
	sitepkg "saopanel/internal/modules/site"
	terminalpkg "saopanel/internal/modules/terminal"
	"saopanel/internal/paths"
	"saopanel/internal/selfbackup"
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
	// invoker is the single execution door, shared by /api/invoke and the AI
	// loop: one dispatcher means one approval gate and one root check.
	invoker invoke.Dispatcher
	ui      *webui.Assets
	// pol is the live allowlist: invoke enforces module root declarations
	// against it, so it must be the same instance the file module uses.
	pol *policy.Policy
	// audit is closed before the writer and the database it reads.
	audit *audit.SQLSink
}

// close releases services in reverse dependency order: jobs first (they write),
// then the writer, then the database they both use.
func (a *app) close() {
	if a.jobs != nil {
		a.jobs.Shutdown()
	}
	if a.audit != nil {
		a.audit.Close()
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
	// A restore must be able to tell that this process owns the database. The
	// heartbeat is portable; the PID file adds a hard check on Unix.
	if stopHeartbeat, err := selfbackup.MarkRunning(paths.State()); err != nil {
		b.logger.Warn("panel liveness marker unavailable", "err", err)
	} else {
		defer stopHeartbeat()
	}

	a, err := newApp(ctx, b)
	if err != nil {
		return err
	}
	defer a.close()
	return b.serveHTTP(ctx, a, &lastActivity)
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

// newApp wires the long-lived services in dependency order.
func newApp(ctx context.Context, b *boot) (*app, error) {
	c, err := openCore(ctx, b)
	if err != nil {
		return nil, err
	}
	backfillSiteState(ctx, b, c)
	reg, aiDeps, streams, err := buildSecurityAwareModules(b, c)
	if err != nil {
		c.close()
		return nil, err
	}

	hub, err := newHub(b, reg)
	if err != nil {
		c.close()
		return nil, err
	}
	rt.Go("nodehub.sweep", func(context.Context) { hub.SweepLoop(ctx) })

	a := &app{reg: reg, hub: hub, db: c.db, writer: c.w, streams: streams, appr: c.appr, pol: c.pol, audit: c.audit}
	a.invoker = *invoke.NewDispatcher(reg, b.logger, c.appr, c.pol)
	wireAI(b, c, reg, a, aiDeps)
	a.sup = supervisor.New(supervisor.Options{Logger: b.logger, Registry: reg})
	if err := a.startModules(ctx, b); err != nil {
		a.close()
		return nil, err
	}
	if err := a.startMaintenance(ctx, b, c); err != nil {
		a.close()
		return nil, err
	}
	if err := a.startBackground(ctx, b, c); err != nil {
		a.close()
		return nil, err
	}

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

func newHub(b *boot, reg *registry.Registry) (*nodehub.Hub, error) {
	devToken := ""
	if b.devMode {
		devToken = "dev"
	}
	hub := nodehub.New(nodehub.Options{
		Logger:      b.logger,
		Token:       nodehub.LoadOrCreateToken(paths.NodeToken(), b.logger),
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
	svc, err := auth.NewWithKey(db.SQL(), paths.AuthKey())
	if err != nil {
		return fmt.Errorf("auth: %w", err)
	}
	a.auth = svc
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
			Logger:             b.logger,
			Version:            Version,
			Commit:             Commit,
			DataDir:            b.dataDir,
			DB:                 a.db,
			Invoker:            &a.invoker,
			Approvals:          a.appr,
			Nodes:              a.hub,
			Modules:            a.reg,
			Auth:               a.auth,
			Limiter:            auth.NewLimiter(auth.WithLockout(b.cfg.LoginLockDuration())),
			Require2FAOnPublic: b.require2FAOnPublic(),
			AllowedIPs:         b.cfg.Security.AllowedIPs,
			TrustedProxies:     b.cfg.Security.TrustedProxies,
			DevMode:            b.devMode,
			Agent:              http.HandlerFunc(a.hub.HandleWS),
			Gate:               b.entrance,
			Jobs:               a.jobs,
			Streams:            a.streams,
			SPA:                a.ui.Handler(),
			Activity:           activity,
			PanelTLS:           b.panelTLSStatus,
		}),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		IdleTimeout:       120 * time.Second,
		BaseContext:       func(net.Listener) context.Context { return ctx },
	}
}

// handOverQueue gives the modules that need the queue a reference to it. The
// modules are built before the queue is, so this is the second half of their
// wiring: the app store installs through it, the cron scheduler runs through it.
func handOverQueue(ctx context.Context, reg *registry.Registry, svc *jobs.Service) {
	if mod, ok := reg.Get(appstorepkg.Name); ok {
		if am, ok := mod.(*appstorepkg.Module); ok {
			am.SetJobs(svc)
			am.StartBoot(ctx)
		}
	}
	if mod, ok := reg.Get(cronpkg.Name); ok {
		if cm, ok := mod.(*cronpkg.Module); ok {
			cm.SetJobs(svc)
		}
	}
	if mod, ok := reg.Get(sitepkg.Name); ok {
		if sm, ok := mod.(*sitepkg.Module); ok {
			sm.SetJobs(svc)
		}
	}
	if mod, ok := reg.Get(databasepkg.Name); ok {
		if dm, ok := mod.(*databasepkg.Module); ok {
			dm.SetJobs(svc)
		}
	}
	if smod, ok := reg.Get(sitepkg.Name); ok {
		if sm, ok := smod.(*sitepkg.Module); ok {
			if dmod, ok := reg.Get(databasepkg.Name); ok {
				if dm, ok := dmod.(*databasepkg.Module); ok {
					sm.SetDatabaseBackups(dm)
				}
			}
		}
	}
}

// handOverNode gives the modules that speak to the node its link. The node hub
// registers tool providers and is created after the modules, so this is the
// same second-half wiring the queue gets.
func handOverNode(reg *registry.Registry, hub *nodehub.Hub) {
	if mod, ok := reg.Get(aipkg.Name); ok {
		if am, ok := mod.(*aipkg.Module); ok {
			am.SetNodes(hub)
		}
	}
	wireSecurityNode(reg, hub)
	wireRedisNode(reg, hub)
	wireDockerNode(reg, hub)
	wireTakeoverNode(reg, hub)
	if mod, ok := reg.Get(sitepkg.Name); ok {
		if sm, ok := mod.(*sitepkg.Module); ok {
			sm.SetAgent(hub)
		}
	}
	if mod, ok := reg.Get(terminalpkg.Name); ok {
		if tm, ok := mod.(*terminalpkg.Module); ok {
			tm.SetDialer(terminalDialer{hub: hub})
		}
	}
}
