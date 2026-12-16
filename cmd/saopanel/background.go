package main

// Background services that depend on the core. Split from newApp so the
// assembly function stays inside the 60-line budget.

import (
	"context"

	"saopanel/internal/core/rt"
)

func (a *app) startBackground(ctx context.Context, b *boot, c *core) {
	rt.Go("approval.sweep", func(context.Context) { sweepApprovals(ctx, c.appr, b.logger) })
	rt.Go("snapshot.purge", func(context.Context) {
		purgeSnapshots(ctx, c.snaps, c.db.SQL(), b.cfg.Panel.ID, b.logger)
	})
	if a.leases != nil {
		// P8-4: renew every 30s against a 90s TTL. The loop stops with the
		// serve context; app.close releases what is still held.
		rt.Go("nodehub.lease_renew", func(context.Context) { a.leases.Run(ctx) })
	}

	handOverNode(a.reg, a.hub)
}
