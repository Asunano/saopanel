package main

// Startup ordering: openCore runs migrations, then this file backfills the two
// legacy indexes, then module Start begins the reconciler. The backfill never
// blocks a boot: a read failure becomes a missing version or a skipped site,
// and the panel still starts so the operator can see the state.

import (
	"context"

	sitemodel "saopanel/internal/site"
)

func backfillSiteState(ctx context.Context, b *boot, c *core) {
	st := sitemodel.NewStore(c.db.SQL(), c.w, nil)
	report, err := st.BackfillLocal(ctx, siteConfDir(b))
	if err != nil {
		b.logger.Warn("site.backfill.error", "err", err)
		return
	}
	if !report.LocalFiles {
		b.logger.Info("site.backfill.skip_versions",
			"conf_dir", siteConfDir(b),
			"reason", "no local site-conf directory (remote/agent-backed node)")
	} else if report.Versions > 0 {
		b.logger.Info("site.backfill.versions", "count", report.Versions)
	}
	if report.Upstreams > 0 {
		b.logger.Info("site.backfill.upstreams", "count", report.Upstreams)
	}
}
