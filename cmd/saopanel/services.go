package main

// Long-lived services: the background sweepers and the AI module's wiring.
// Split out of serve.go to keep both files inside the 400-line budget and
// newApp inside the 60-line function limit; serve.go keeps lifecycle and this
// file keeps construction.

import (
	"context"
	"database/sql"
	"log/slog"
	"runtime"
	"time"

	aihist "saopanel/internal/ai/history"
	ailp "saopanel/internal/ai/loop"
	"saopanel/internal/ai/provider"
	"saopanel/internal/config"
	"saopanel/internal/core/approval"
	"saopanel/internal/core/audit"
	"saopanel/internal/core/panellock"
	"saopanel/internal/core/registry"
	"saopanel/internal/core/safety/snapshot"
	"saopanel/internal/core/sse"
	"saopanel/internal/modules"
	aipkg "saopanel/internal/modules/ai"
	dockerpkg "saopanel/internal/modules/docker"
	monitorpkg "saopanel/internal/modules/monitor"
	settingspkg "saopanel/internal/modules/settings"
	"saopanel/internal/paths"
	"saopanel/internal/update"
)

// moduleDeps is the wiring table: every module's dependencies in one place, so
// newApp stays lifecycle and someone adding a module touches one function.
func moduleDeps(b *boot, c *core, aiDeps aipkg.Deps) (modules.Deps, error) {
	network, err := config.NewNetworkPolicy(b.cfg.Security.AllowedIPs, b.cfg.Security.TrustedProxies)
	if err != nil {
		return modules.Deps{}, err
	}
	updateSvc := updateServiceFor(b)
	return modules.Deps{
		Docker: dockerpkg.Deps{
			Root:              b.dataDir,
			Enabled:           b.cfg.DockerEnabled(),
			Socket:            b.cfg.DockerSocket(),
			AllowedContainers: append([]string{}, b.cfg.Docker.AllowedContainers...),
			AllowAll:          b.cfg.Docker.AllowAllContainers,
		},
		AI: aiDeps,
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
		MirrorMode:    cfg.ResolvedMirrorMode(),
	}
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
	d := aipkg.Deps{Policy: c.pol, Streams: streams, Logger: b.logger,
		ExecAllow: append([]string{}, b.cfg.AI.Exec.Allow...)}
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

// The snapshot purge deletes shared directories, so two panels on one DB must
// not run it at the same time. panel_locks makes this pass single-runner.
const (
	snapshotPurgeLockName = "snapshot_purge"
	snapshotPurgeLockTTL  = time.Hour
)

// purgeSnapshots drops snapshot directories older than seven days.
func purgeSnapshots(ctx context.Context, snaps *snapshot.Store, db *sql.DB, panelID string, log *slog.Logger) {
	tick := time.NewTicker(6 * time.Hour)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			purgeSnapshotsLocked(ctx, snaps, db, panelID, log)
		}
	}
}

func purgeSnapshotsLocked(ctx context.Context, snaps *snapshot.Store, db *sql.DB, panelID string, log *slog.Logger) {
	lock, ok, err := panellock.TryAcquire(ctx, db, snapshotPurgeLockName,
		panellock.Holder(panelID), snapshotPurgeLockTTL)
	if err != nil {
		log.Warn("snapshot purge lock", "err", err)
		return
	}
	if !ok {
		log.Debug("snapshot purge skipped: another panel holds the lock")
		return
	}
	defer func() {
		if err := lock.Release(ctx); err != nil {
			log.Warn("snapshot purge unlock", "err", err)
		}
	}()
	if n, err := snaps.Purge(); err != nil {
		log.Warn("snapshot purge", "removed", n, "err", err)
	} else if n > 0 {
		log.Info("snapshots purged", "removed", n)
	}
}
