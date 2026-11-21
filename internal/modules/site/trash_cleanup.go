package site

// The 30-day recycle-bin sweep.
//
// A trash entry is a promise: the configuration is kept for thirty days,
// whether or not anybody opens the page. The cleanup runs once when the
// module starts and then once an hour. It uses the same per-site lock and
// the same agent call as the manual purge, so a restore and a sweep cannot
// race each other.

import (
	"context"
	"fmt"
	"time"

	sitemodel "saopanel/internal/site"
)

// TrashCleanupResult is one entry the sweep looked at.
type TrashCleanupResult struct {
	ID      string
	SiteID  string
	Outcome string
	Msg     string
}

const (
	// TrashCleanupPurged: the entry and its archived file are gone.
	TrashCleanupPurged = "purged"
	// TrashCleanupFailed: the entry stays for a later sweep.
	TrashCleanupFailed = "failed"
)

// cleanupEvery is deliberately an hour: the expiry is measured in days, and
// a panel with nothing expired costs one metadata query an hour.
const trashCleanupEvery = time.Hour

func (m *Module) trashCleanupLoop(ctx context.Context) {
	m.cleanupExpiredTrash(ctx)
	ticker := time.NewTicker(trashCleanupEvery)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			m.cleanupExpiredTrash(ctx)
		}
	}
}

// cleanupExpiredTrash removes entries whose thirty days are up. A failure is
// kept in the table and retried by the next sweep; the agent being offline is
// not a reason to forget the configuration.
func (m *Module) cleanupExpiredTrash(ctx context.Context) []TrashCleanupResult {
	trash, err := m.trashStore()
	if err != nil {
		m.log().Warn("site.trash.cleanup_error", "err", err)
		return nil
	}
	list, err := trash.ListTrash(ctx)
	if err != nil {
		m.log().Warn("site.trash.cleanup_list", "err", err)
		return nil
	}
	now := time.Now().UTC()
	var out []TrashCleanupResult
	for _, entry := range list {
		if entry.RestoredAt != nil || !entry.ExpiresAt.Before(now) {
			continue
		}
		result := TrashCleanupResult{ID: entry.ID, SiteID: entry.SiteID}
		if err := m.purgeExpiredEntry(ctx, entry); err != nil {
			result.Outcome = TrashCleanupFailed
			result.Msg = err.Error()
			m.log().Warn("site.trash.cleanup_failed", "id", entry.ID, "site", entry.SiteID, "err", err)
		} else {
			result.Outcome = TrashCleanupPurged
			m.log().Info("site.trash.cleanup_purged", "id", entry.ID, "site", entry.SiteID)
		}
		out = append(out, result)
	}
	return out
}

// purgeExpiredEntry re-reads the entry under the site lock. The metadata list
// is only a hint: a restore may have won the race between the list and this
// call, and a restored entry must never be purged.
func (m *Module) purgeExpiredEntry(ctx context.Context, entry sitemodel.TrashMeta) error {
	trash, err := m.trashStore()
	if err != nil {
		return err
	}
	lock := m.lockFor(entry.SiteID)
	if !lock.tryLock() {
		return coded(CodeSiteBusy, fmt.Sprintf("another change to site %s is in progress", entry.SiteID))
	}
	defer lock.unlock()

	pending, err := trash.ListUnrestoredTrash(ctx)
	if err != nil {
		return err
	}
	found := false
	for _, candidate := range pending {
		if candidate.ID != entry.ID {
			continue
		}
		found = true
		if !candidate.Expired(time.Now().UTC()) {
			return nil
		}
		break
	}
	if !found {
		return nil
	}
	if err := m.purgeTrashOnNode(ctx, entry.SiteID); err != nil {
		return err
	}
	return trash.DeleteTrash(ctx, entry.ID)
}
