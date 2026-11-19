package main

// Long-lived services: the job runner, the background sweepers and the AI
// module's wiring. Split out of serve.go to keep both files inside the 400-line
// budget and newApp inside the 60-line function limit; serve.go keeps lifecycle
// and this file keeps construction.

import (
	"context"
	"fmt"
	"log/slog"
	"path/filepath"
	"time"

	"saopanel/internal/ai/provider"
	"saopanel/internal/core/approval"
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

// aiDepsFor wires the AI module. The provider service is built only when the
// layer is switched on: an off switch that still loads a key and allocates a
// service is not off (R19). When it is on, a provider that cannot open its
// master key fails startup instead of serving a broken assistant.
func aiDepsFor(b *boot, c *core, streams *sse.Hub) (aipkg.Deps, error) {
	d := aipkg.Deps{Policy: c.pol, Streams: streams, Logger: b.logger}
	if !b.cfg.AIEnabled() {
		return d, nil
	}
	prov, err := provider.New(provider.Options{
		DB: c.db.SQL(), Writer: c.w, DataDir: b.dataDir, Logger: b.logger,
	})
	if err != nil {
		return d, fmt.Errorf("ai provider: %w", err)
	}
	d.Providers = prov
	return d, nil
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
