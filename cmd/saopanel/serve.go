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
	"saopanel/internal/bff"
	"saopanel/internal/core/approval"
	"saopanel/internal/core/audit"
	"saopanel/internal/core/dbpassword"
	"saopanel/internal/core/dockerregistry"
	"saopanel/internal/core/invoke"
	"saopanel/internal/core/nodehub"
	"saopanel/internal/core/policy"
	"saopanel/internal/core/registry"
	"saopanel/internal/core/rt"
	"saopanel/internal/core/sse"
	"saopanel/internal/core/sshtargets"
	"saopanel/internal/core/store"
	"saopanel/internal/core/supervisor"
	aipkg "saopanel/internal/modules/ai"
	terminalpkg "saopanel/internal/modules/terminal"
	"saopanel/internal/paths"
	"saopanel/internal/selfbackup"
	"saopanel/internal/store/writer"
	"saopanel/internal/webui"
)

// app is everything serve() needs that outlives a single request.
type app struct {
	reg     *registry.Registry
	nodeReg *nodehub.Registry
	hub     *nodehub.Hub
	// tunnel is the P8-3 data-plane endpoint. The BFF routes a node to it when
	// the node has a live tunnel and falls back to loopback otherwise.
	tunnel *nodehub.TunnelHub
	// bff is the one outbound agent client every node-scoped handler uses. It
	// carries the P8-4 writer-lease guard; leases is its in-memory state.
	bff     *bff.Client
	leases  *bff.LeaseKeeper
	db      *store.DB
	writer  *writer.Writer
	auth    *auth.Service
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
	// ssh owns the external SSH targets and their live terminal sessions.
	ssh *sshtargets.Service
	// audit is closed before the writer and the database it reads.
	audit *audit.SQLSink
}

// close releases services in reverse dependency order: held writer leases
// first (they need the database), then the audit sink (it reads), then the
// writer, then the database they both use.
func (a *app) close() {
	if a.ssh != nil {
		a.ssh.CloseAll("panel_shutdown")
	}
	if a.leases != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		a.leases.ReleaseAll(ctx)
		cancel()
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
	if stopHeartbeat, err := selfbackup.MarkRunning(paths.State(), b.cfg.Panel.ID); err != nil {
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
		"gate", b.gateState())
}

// newApp wires the long-lived services in dependency order.
func newApp(ctx context.Context, b *boot) (*app, error) {
	c, err := openCore(ctx, b)
	if err != nil {
		return nil, err
	}
	reg, aiDeps, streams, err := buildSecurityAwareModules(b, c)
	if err != nil {
		c.close()
		return nil, err
	}

	nodeReg, err := newNodeRegistry(ctx, b, c.db)
	if err != nil {
		c.close()
		return nil, err
	}
	tunnelHub := newNodeTunnelHub(b, nodeReg)
	hub, err := newHub(b, reg, nodeReg, tunnelHub)
	if err != nil {
		c.close()
		return nil, err
	}
	rt.Go("nodehub.sweep", func(context.Context) { hub.SweepLoop(ctx) })

	bffClient, leaseKeeper, err := newBFF(b, tunnelHub, nodeReg)
	if err != nil {
		c.close()
		return nil, err
	}
	// SIGHUP is always consumed; without an mTLS client it is a logged no-op,
	// so `systemctl reload` cannot become a restart-by-signal.
	watchMTLSReload(ctx, bffClient, b.logger)

	a := &app{reg: reg, hub: hub, tunnel: tunnelHub, bff: bffClient, leases: leaseKeeper,
		db: c.db, writer: c.w, streams: streams, appr: c.appr, pol: c.pol, audit: c.audit,
		ssh: c.ssh}
	a.invoker = *invoke.NewDispatcher(reg, b.logger, c.appr, c.pol)
	wireAI(b, c, reg, a, aiDeps)
	wireAIAgentLink(reg, hub, bffClient)
	a.sup = supervisor.New(supervisor.Options{Logger: b.logger, Registry: reg})
	if err := a.startModules(ctx, b); err != nil {
		a.close()
		return nil, err
	}
	a.startBackground(ctx, b, c)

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

func newHub(b *boot, reg *registry.Registry, nodes *nodehub.Registry, tunnels *nodehub.TunnelHub) (*nodehub.Hub, error) {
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
		Tiny:        b.prof.Tiny,
		MirrorMode:  b.cfg.ResolvedMirrorMode(),
		Registry:    nodes,
		Tunnels:     tunnels,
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
	layout := paths.Under(b.dataDir)
	dbPasswords, err := dbpassword.Open(layout.DatabasePasswordKey(), layout.DatabasePasswordStore())
	if err != nil {
		// A panel whose key/store cannot be opened still serves: reveals answer
		// 503 and new passwords are simply not retained, which is better than
		// refusing to start the whole console.
		b.logger.Error("database password store unavailable", "err", err)
		dbPasswords = nil
	}
	return &http.Server{
		Handler: api.New(api.Options{
			Logger:      b.logger,
			Version:     Version,
			Commit:      Commit,
			DataDir:     b.dataDir,
			DB:          a.db,
			DBPasswords: dbPasswords,
			ClientKeys:  a.nodeReg,
			Invoker:     &a.invoker,
			Approvals:   a.appr,
			Nodes:       a.hub,
			BFF:         a.bff,
			Docker: &api.DockerPolicy{
				Enabled:           b.cfg.DockerEnabled() && !a.reg.IsDisabled("docker"), // disabled_modules closes v1 too
				AllowAll:          b.cfg.Docker.AllowAllContainers,
				AllowedContainers: append([]string{}, b.cfg.Docker.AllowedContainers...),
			},
			Registries:         dockerregistry.New(a.db.SQL(), paths.DockerRegistryKey()),
			SSH:                a.ssh,
			Modules:            a.reg,
			Auth:               a.auth,
			Limiter:            auth.NewLimiter(auth.WithLockout(b.cfg.LoginLockDuration())),
			Require2FAOnPublic: b.require2FAOnPublic(),
			AllowedIPs:         b.cfg.Security.AllowedIPs,
			TrustedProxies:     b.cfg.Security.TrustedProxies,
			DevMode:            b.devMode,
			Agent:              http.HandlerFunc(a.hub.HandleWS),
			Tunnel:             http.HandlerFunc(a.tunnel.HandleTunnel),
			Gate:               b.entrance,
			Streams:            a.streams,
			SPA:                a.ui.Handler(),
			Activity:           activity,
			PanelTLS:           b.panelTLSStatus,
			PanelListen:        b.listen,
			PanelID:            b.cfg.Panel.ID,
		}),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		IdleTimeout:       120 * time.Second,
		BaseContext:       func(net.Listener) context.Context { return ctx },
	}
}

// handOverNode gives the modules that speak to the node its link. The node hub
// registers tool providers and is created after the modules, so this is
// second-half wiring.
func handOverNode(reg *registry.Registry, hub *nodehub.Hub) {
	if mod, ok := reg.Get(aipkg.Name); ok {
		if am, ok := mod.(*aipkg.Module); ok {
			am.SetNodes(hub)
		}
	}
	wireSecurityNode(reg, hub)
	wireDockerNode(reg, hub)
	if mod, ok := reg.Get(terminalpkg.Name); ok {
		if tm, ok := mod.(*terminalpkg.Module); ok {
			tm.SetDialer(terminalDialer{hub: hub})
		}
	}
}
