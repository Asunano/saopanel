package site

// A site delete cascades sp_site_databases; the recycle bin therefore carries
// a binding snapshot. Restoring the site writes the bindings back one by one.
// A database or server that no longer exists is skipped with a warning; the
// site itself is still restored.

import (
	"context"
	"fmt"
	"strings"

	sitemodel "saopanel/internal/site"
)

// snapshotSiteDatabases is called before the site row is deleted. A failure to
// read the bindings refuses the delete rather than silently losing them.
func (m *Module) snapshotSiteDatabases(ctx context.Context, siteID string) (string, error) {
	if m.deps.Bindings == nil {
		return "[]", nil
	}
	rows, err := m.deps.Bindings.ListSiteDatabases(ctx, siteID)
	if err != nil {
		return "", err
	}
	return sitemodel.SnapshotSiteDatabases(rows), nil
}

// restoreSiteDatabases rebuilds the bindings after the site row and config
// have been restored. Missing targets and transient binding failures become
// warnings: the site restore has already succeeded and must not be rolled
// back for a relationship that an operator can add again.
func (m *Module) restoreSiteDatabases(ctx context.Context, siteID, raw string) (int, []string) {
	snaps, err := sitemodel.ParseSiteDatabaseSnapshots(raw)
	if err != nil {
		return 0, []string{fmt.Sprintf("database binding snapshot is invalid: %v", err)}
	}
	if len(snaps) == 0 {
		return 0, nil
	}
	bs, err := m.bindingStore()
	if err != nil {
		return 0, []string{err.Error()}
	}
	restored := 0
	var warnings []string
	for _, snap := range snaps {
		if strings.TrimSpace(snap.ServerID) == "" || strings.TrimSpace(snap.DatabaseID) == "" {
			warnings = append(warnings, "database binding snapshot has an empty server_id or database_id")
			continue
		}
		if _, err := bs.BindSiteDatabase(ctx, siteID, snap.ServerID, snap.DatabaseID, snap.Purpose); err != nil {
			label := snap.DatabaseName
			if label == "" {
				label = snap.DatabaseID
			}
			msg := fmt.Sprintf("database %s (%s): %v", label, snap.DatabaseID, err)
			warnings = append(warnings, msg)
			m.log().Warn("site.trash.binding_skipped", "site", siteID,
				"database", snap.DatabaseID, "err", err)
			continue
		}
		restored++
	}
	return restored, warnings
}
