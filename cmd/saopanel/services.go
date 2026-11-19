package main

// Long-lived services: the job runner, the background sweepers and the AI
// module's wiring. Split out of serve.go to keep both files inside the 400-line
// budget and newApp inside the 60-line function limit; serve.go keeps lifecycle
// and this file keeps construction.

import (
	"context"
	"log/slog"
	"path/filepath"
	"time"

	ailp "saopanel/internal/ai/loop"
	"saopanel/internal/ai/provider"
	"saopanel/internal/core/approval"
	"saopanel/internal/core/audit"
	"saopanel/internal/core/registry"
	"saopanel/internal/core/safety/snapshot"
	"saopanel/internal/core/sse"
	"saopanel/internal/jobs"
	"saopanel/internal/jobs/process"
	aipkg "saopanel/internal/modules/ai"
)

// startJobs builds the job service and starts its runner.
func (a *app) startJobs(ctx context.Context, b *boot, c *core) error {
	svc, err := jobs.New(jobs.Options{
		DB: c.db.SQL(), Writer: c.w, Runner: process.New(process.Options{Logger: b.logger}),
		Logger: b.logger, DataDir: b.dataDir, DBPath: filepath.Join(b.dataDir, "saopanel.db"),
	})
	if err != nil {
		a.close()
		return err
	}
	a.jobs = svc
	svc.Start(ctx)
	return nil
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
		DB: c.db.SQL(), Writer: c.w, DataDir: b.dataDir, Logger: b.logger,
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
