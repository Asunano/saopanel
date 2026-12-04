package main

// Long-lived services: the job runner, the background sweepers and the AI
// module's wiring. Split out of serve.go to keep both files inside the 400-line
// budget and newApp inside the 60-line function limit; serve.go keeps lifecycle
// and this file keeps construction.

import (
	"context"
	"log/slog"
	"runtime"
	"strings"
	"time"

	aihist "saopanel/internal/ai/history"
	ailp "saopanel/internal/ai/loop"
	"saopanel/internal/ai/provider"
	appstate "saopanel/internal/appstore/state"
	backuppkg "saopanel/internal/backup"
	"saopanel/internal/config"
	"saopanel/internal/core/approval"
	"saopanel/internal/core/audit"
	"saopanel/internal/core/registry"
	"saopanel/internal/core/safety/snapshot"
	"saopanel/internal/core/sse"
	cronstore "saopanel/internal/cron/store"
	"saopanel/internal/cron/system"
	"saopanel/internal/jobs"
	"saopanel/internal/jobs/appinstall"
	"saopanel/internal/jobs/process"
	"saopanel/internal/modules"
	aipkg "saopanel/internal/modules/ai"
	appstorepkg "saopanel/internal/modules/appstore"
	cronpkg "saopanel/internal/modules/cron"
	databasepkg "saopanel/internal/modules/database"
	dockerpkg "saopanel/internal/modules/docker"
	filepkg "saopanel/internal/modules/file"
	logspkg "saopanel/internal/modules/logs"
	monitorpkg "saopanel/internal/modules/monitor"
	redispkg "saopanel/internal/modules/redis"
	settingspkg "saopanel/internal/modules/settings"
	sitepkg "saopanel/internal/modules/site"
	"saopanel/internal/paths"
	sitemodel "saopanel/internal/site"
	"saopanel/internal/update"
)

// startJobs builds the job service and starts its runner.
func (a *app) startJobs(ctx context.Context, b *boot, c *core) error {
	svc, err := jobs.New(jobs.Options{
		DB: c.db.SQL(), Writer: c.w, Runner: process.New(process.Options{Logger: b.logger}),
		Logger: b.logger, DataDir: b.dataDir, DBPath: paths.DB(),
	})
	if err != nil {
		a.close()
		return err
	}
	a.jobs = svc
	svc.Start(ctx)
	return nil
}

// moduleDeps is the wiring table: every module's dependencies in one place, so
// newApp stays lifecycle and someone adding a module touches one function.
func moduleDeps(b *boot, c *core, aiDeps aipkg.Deps) (modules.Deps, error) {
	appDeps, err := appstoreDeps(b, c)
	if err != nil {
		return modules.Deps{}, err
	}
	remote, err := remoteBackupFor(b)
	if err != nil {
		return modules.Deps{}, err
	}
	network, err := config.NewNetworkPolicy(b.cfg.Security.AllowedIPs, b.cfg.Security.TrustedProxies)
	if err != nil {
		return modules.Deps{}, err
	}
	cronDeps := cronDepsFor(b, c)
	updateSvc := updateServiceFor(b)
	return modules.Deps{
		Cron:     cronDeps,
		Site:     siteDepsFor(b, c, remote),
		Database: databaseDepsFor(b, c, remote),
		// Redis v1 is co-located only: this is the same installation root the
		// agent uses for state/backups/redis, while the secret lives in
		// <root>/data/redis/redis.pass.
		Redis: redispkg.Deps{DataDir: b.dataDir},
		Docker: dockerpkg.Deps{
			Root:              b.dataDir,
			Enabled:           b.cfg.DockerEnabled(),
			Socket:            b.cfg.DockerSocket(),
			AllowedContainers: append([]string{}, b.cfg.Docker.AllowedContainers...),
			AllowAll:          b.cfg.Docker.AllowAllContainers,
		},
		File:     filepkg.Deps{Policy: c.pol, Pipeline: c.pipe, Approvals: c.appr, DataDir: b.dataDir, Logger: b.logger},
		Logs:     logsDepsFor(b),
		AI:       aiDeps,
		Appstore: appDeps,
		Monitor: monitorpkg.Deps{DB: c.db.SQL(), Writer: c.w, Logger: b.logger,
			SampleInterval: 60 * time.Second, EvalInterval: 60 * time.Second},
		Settings: settingspkg.Deps{
			ConfigPath: b.opts.configPath,
			Network:    network,
			Logger:     b.logger,
			Update:     updateSvc,
		},
	}, nil
}

func updateServiceFor(b *boot) *update.Service {
	return update.New(update.Options{
		CurrentVersion: Version,
		Arch:           runtime.GOARCH,
		DataDir:        b.dataDir,
		Settings:       updateSettings(b.cfg),
		LoadSettings: func() (update.Settings, error) {
			if b.opts.configPath == "" {
				return updateSettings(b.cfg), nil
			}
			cfg, err := config.Load(b.opts.configPath)
			if err != nil {
				return update.Settings{}, err
			}
			return updateSettings(cfg), nil
		},
		Logger: b.logger,
	})
}

func updateSettings(cfg config.Config) update.Settings {
	s := cfg.ResolvedUpdate()
	return update.Settings{
		Enabled:       s.Enabled,
		AutoInstall:   s.AutoInstall,
		Channel:       s.Channel,
		URL:           s.URL,
		PubKey:        s.PubKey,
		IntervalHours: s.IntervalHours,
	}
}

func databaseDepsFor(b *boot, c *core, remote *backuppkg.Remote) databasepkg.Deps {
	return databasepkg.Deps{
		DB:        c.db.SQL(),
		Writer:    c.w,
		DataDir:   b.dataDir,
		AppsRoot:  paths.Apps(),
		AllowDirs: b.cfg.Database.SQLiteAllowDirs,
		Logger:    b.logger,
		Approvals: c.appr,
		LocalApps: localAppsFor(appstate.New(c.db.SQL(), c.w, nil)),
		Remote:    remote,
	}
}

// logsDepsFor keeps the site-log directory in the module wiring, not only in
// the startup source list: a site created after boot must be discovered on the
// next /api/logs/sources call.
func logsDepsFor(b *boot) logspkg.Deps {
	dir := siteLogDir(b)
	return logspkg.Deps{
		Sources:    logspkg.DefaultSourcesWithSiteLogs(paths.Log(), dir),
		SiteLogDir: dir,
		Logger:     b.logger,
	}
}

func siteLogDir(b *boot) string {
	if dir := strings.TrimSpace(b.cfg.Site.LogDir); dir != "" {
		return dir
	}
	return sitemodel.DefaultLogDir()
}

// siteDepsFor wires the site table and the paths the agent was told to use.
//
// The panel and the agent read the same config keys but different files, so the
// panel's default follows its data directory (dataDir/site-conf) while the
// agent's is the documented absolute path. They agree on a default install; a
// non-default one sets both, which is what the keys are for.
func siteDepsFor(b *boot, c *core, remote *backuppkg.Remote) sitepkg.Deps {
	confDir := siteConfDir(b)
	// One store serves all three interfaces. The interfaces are split so that
	// a test of the site's own rules does not have to implement a version
	// table; in production there is one database and one writer.
	st := sitemodel.NewStore(c.db.SQL(), c.w, nil)
	certs := sitemodel.NewCertificateStore(c.db.SQL(), c.w, nil)
	return sitepkg.Deps{
		Store:         st,
		Versions:      st,
		Trash:         st,
		Archiver:      st,
		Certificates:  certs,
		DB:            c.db.SQL(),
		Backups:       st,
		Bindings:      st,
		BackupDir:     paths.Backups(),
		BackupKeep:    7,
		Remote:        remote,
		Node:          "local",
		ConfDir:       confDir,
		WebRoot:       b.cfg.Site.WebRoot,
		LogDir:        b.cfg.Site.LogDir,
		HTTPPort:      b.cfg.Site.HTTPPort,
		TLSPort:       b.cfg.Site.TLSPort,
		AcmeRoot:      b.cfg.Site.AcmeRoot,
		CertDir:       b.cfg.Site.CertDir,
		AcmeEmail:     b.cfg.Security.ACME.Email,
		AcmeDirectory: b.cfg.Security.ACME.Directory,
		Logger:        b.logger,
	}
}

// siteConfDir is the directory the panel reads and renders site files under.
// It is also the signal the startup backfill uses: no local directory means the
// node's files are not on this host, so the file-reading backfill must skip.
func siteConfDir(b *boot) string {
	if dir := strings.TrimSpace(b.cfg.Site.ConfDir); dir != "" {
		return dir
	}
	return paths.SiteConf()
}

// buildModules creates the SSE hub, wires every module and applies the
// deployment-level off switches.
func buildModules(b *boot, c *core) (*registry.Registry, aipkg.Deps, *sse.Hub, error) {
	streams := sse.NewHub()
	aiDeps := aiDepsFor(b, c, streams)
	deps, err := moduleDeps(b, c, aiDeps)
	if err != nil {
		return nil, aiDeps, streams, err
	}
	reg, err := buildRegistry(time.Now(), deps)
	if err != nil {
		return nil, aiDeps, streams, err
	}
	if err := reg.Disable(b.cfg.DisabledModuleList()...); err != nil {
		return nil, aiDeps, streams, err
	}
	markAIHealth(reg, aiDeps)
	return reg, aiDeps, streams, nil
}

// appstoreDeps wires the installer: local manifests, the panel's own apps
// directory and the unit directory. A missing manifest directory is not fatal —
// the store simply lists nothing.
func appstoreDeps(b *boot, c *core) (appstorepkg.Deps, error) {
	inst, err := appinstall.New(appinstall.Options{
		AppsRoot: appsRoot(b),
		UnitDir:  unitDir(),
		Env:      appinstall.NewHost(),
		Logger:   b.logger,
	})
	if err != nil {
		return appstorepkg.Deps{}, err
	}
	return appstorepkg.Deps{
		Installer: inst,
		// The store installs on this host, so its own nginx/PHP/MySQL satisfy an
		// app's requirements just as a store install would.
		HostCapabilities: appstorepkg.HostCapabilities,
		State:            appstate.New(c.db.SQL(), c.w, nil),
		ManifestDir:      manifestDir(b),
		AppsRoot:         appsRoot(b),
		UnitDir:          unitDir(),
		Logger:           b.logger,
	}, nil
}

// wireAI attaches the orchestrator to the module once the registry exists. A
// failure leaves the module unhealthy rather than blocking startup: the panel
// keeps working without its assistant (08 §6 ⑥).
func wireAI(b *boot, c *core, reg *registry.Registry, a *app, d aipkg.Deps) {
	if d.Providers == nil {
		return
	}
	lp, err := ailp.New(ailp.Options{
		Providers: d.Providers, Registry: reg, Policy: c.pol,
		Invoker: &a.invoker, Approvals: c.appr, Logger: b.logger,
	})
	if err != nil {
		b.logger.Error("ai orchestrator unavailable", "err", err)
		reg.SetHealth(aipkg.Name, "unhealthy")
		return
	}
	if mod, ok := reg.Get(aipkg.Name); ok {
		if m, ok := mod.(*aipkg.Module); ok {
			m.UseLoop(lp)
		}
	}
}

// markAIHealth keeps an enabled-but-broken assistant visible in the roster: the
// menu entry stays (the operator needs to see what is broken) and the health
// column says unhealthy, which /api/modules already reports.
func markAIHealth(reg *registry.Registry, d aipkg.Deps) {
	if d.Unavailable != nil {
		reg.SetHealth(aipkg.Name, "unhealthy")
	}
}

// aiDepsFor wires the AI module. The provider service is built only when the
// layer is switched on: an off switch that still loads a key and allocates a
// service is not off (R19). When it is on, a provider that cannot open its
// master key fails startup instead of serving a broken assistant.
func aiDepsFor(b *boot, c *core, streams *sse.Hub) aipkg.Deps {
	d := aipkg.Deps{Policy: c.pol, Streams: streams, Logger: b.logger}
	if !b.cfg.AIEnabled() {
		return d
	}
	prov, err := provider.New(provider.Options{
		DB: c.db.SQL(), Writer: c.w, KeyPath: paths.AIKey(), Logger: b.logger,
	})
	if err != nil {
		// A broken assistant must not take the panel down: the operator can
		// still fix files, logs and services. The module reports the failure
		// instead of pretending to work.
		d.Unavailable = err
		audit.Emit(context.Background(), audit.Event{
			Event: "ai.provider_unavailable", Module: aipkg.Name,
			Extra: map[string]any{"err": err.Error()},
		})
		b.logger.Error("ai unavailable", "err", err)
		return d
	}
	d.Providers = prov
	if hist, err := aihist.New(aihist.Options{
		DB: c.db.SQL(), Writer: c.w, Logger: b.logger,
	}); err != nil {
		// The transcript is an enhancement; a broken history table must not
		// stop chat from working. The routes report history_unavailable.
		b.logger.Warn("ai history unavailable", "err", err)
	} else {
		d.History = hist
	}
	return d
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

// cronDepsFor wires the task store, the scheduler and the crond backend.
//
// The scheduler runs inside the panel: no crond required, which is the point of
// the internal backend. The system backend is constructed either way and answers
// cron_unavailable when the host cannot run it.
func cronDepsFor(b *boot, c *core) cronpkg.Deps {
	return cronpkg.Deps{
		Store:     cronstore.New(c.db.SQL(), c.w, nil),
		System:    system.New(),
		Approvals: c.appr,
		Logger:    b.logger,
	}
}
