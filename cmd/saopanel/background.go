package main

// Background services that depend on both the core and the job queue. Split
// from newApp so the assembly function stays inside the 60-line budget.

import (
	"context"

	"saopanel/internal/core/rt"
)

func (a *app) startBackground(ctx context.Context, b *boot, c *core) error {
	rt.Go("approval.sweep", func(context.Context) { sweepApprovals(ctx, c.appr, b.logger) })
	rt.Go("snapshot.purge", func(context.Context) { purgeSnapshots(ctx, c.snaps, b.logger) })

	if err := a.startJobs(ctx, b, c); err != nil {
		return err
	}
	// The queue now knows where privileged work goes: the local agent when one
	// is online, and a hard failure when one is expected but absent.
	a.jobs.SetAgent(a.hub, !b.noAgent)
	a.jobs.StartLogs(ctx)
	rt.Go("jobs.purge", func(ctx context.Context) { a.jobs.PurgeLoop(ctx) })
	warnNoJobs(b)
	handOverQueue(ctx, a.reg, a.jobs)
	handOverNode(a.reg, a.hub)
	return nil
}

func warnNoJobs(b *boot) {
	if !b.noAgent {
		return
	}
	b.logger.Warn("jobs are disabled: every job runs in a scope on a node (M2-C)",
		"kinds", "cron_run, backup, scan, app_install", "profile", b.prof.Name,
		"hint", "this is only correct in a container or a test")
	if b.prof.Tiny {
		b.logger.Warn("tiny + --no-agent: jobs are disabled, not inherited by the panel's 48MiB high-water mark")
	}
}
