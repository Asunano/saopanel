package database

// The database recycle bin.
//
// Unregistering a source used to delete its row and its DSN secret in one
// step. That made a wrong click cost a DSN the operator may not have anywhere
// else. The delete is now a soft delete: the row and the secret stay for
// thirty days, and the panel offers two ways out - restore, or permanent
// deletion after a typed confirmation.
//
// The target database is never involved in either direction. The trash only
// keeps the panel's own registration and credential file.

import (
	"context"
	"strings"
	"time"
)

const (
	// TrashRetentionDays is the recovery window. It is the same thirty days
	// the site recycle bin uses, so "deleted" means the same thing on both
	// pages, and it is measured from the deletion rather than from the last
	// time somebody opened the page.
	TrashRetentionDays = 30

	// trashRetention is TrashRetentionDays in the form the store compares
	// against the deleted_at timestamp.
	trashRetention = TrashRetentionDays * 24 * time.Hour
)

// TrashEntry is one deleted source, without its secret material.
type TrashEntry struct {
	ID          string    `json:"id"`
	Engine      string    `json:"engine"`
	DisplayName string    `json:"display_name"`
	DeletedAt   time.Time `json:"deleted_at"`
	PurgeAt     time.Time `json:"purge_at"`
}

// TrashList is the recycle-bin response.
type TrashList struct {
	Items []TrashEntry `json:"items"`
}

// expired reports whether the retention window has run out.
func (e TrashEntry) expired(now time.Time) bool { return !e.PurgeAt.After(now) }

// Trash lists the recycle bin. Reading it is also one of the two sweep points:
// a long-running panel with the page open does not have a background loop, so
// the read removes what has expired before returning it. The other point is
// Start.
func (m *Module) Trash(ctx context.Context) (TrashList, error) {
	if _, err := m.sweepExpiredTrash(ctx); err != nil {
		m.deps.Logger.Warn("database.trash.sweep", "err", err)
	}
	entries, err := m.st.Trash(ctx)
	if err != nil {
		return TrashList{}, err
	}
	return TrashList{Items: entries}, nil
}

// RestoreTrash puts a deleted source back into the live list.
func (m *Module) RestoreTrash(ctx context.Context, id string) (Source, error) {
	id = strings.TrimSpace(id)
	mu := m.lock(id)
	mu.Lock()
	defer mu.Unlock()

	entry, err := m.st.TrashEntry(ctx, id)
	if err != nil {
		m.audit(ctx, "database.trash.restore", id, "", map[string]any{"error": codeOf(err)})
		return Source{}, err
	}
	if entry.expired(m.deps.Now().UTC()) {
		err := coded(CodeTrashExpired, "database trash entry has expired: "+id)
		m.audit(ctx, "database.trash.restore", id, entry.Engine, map[string]any{"error": codeOf(err)})
		return Source{}, err
	}
	src, err := m.st.Restore(ctx, id)
	extra := map[string]any{}
	if err != nil {
		extra["error"] = codeOf(err)
	}
	m.audit(ctx, "database.trash.restore", id, entry.Engine, extra)
	return src, err
}

// PurgeTrash removes one entry for good: the secret files first, the row
// second, so a secret the panel cannot remove leaves the row for a retry
// instead of orphaning the file.
func (m *Module) PurgeTrash(ctx context.Context, id, confirm string) error {
	id = strings.TrimSpace(id)
	if strings.TrimSpace(confirm) != id {
		err := coded(CodeConfirmInvalid, "confirm must equal the database id")
		m.audit(ctx, "database.trash.purge", id, "", map[string]any{"error": codeOf(err)})
		return err
	}
	mu := m.lock(id)
	mu.Lock()
	defer mu.Unlock()

	entry, err := m.st.TrashEntry(ctx, id)
	if err != nil {
		m.audit(ctx, "database.trash.purge", id, "", map[string]any{"error": codeOf(err)})
		return err
	}
	if err := m.purgeTrashEntry(ctx, entry); err != nil {
		m.audit(ctx, "database.trash.purge", id, entry.Engine, map[string]any{"error": codeOf(err)})
		return err
	}
	m.audit(ctx, "database.trash.purge", id, entry.Engine, nil)
	return nil
}

// sweepExpiredTrash removes entries whose thirty days are up.
//
// Start runs it, and so does every read of the trash. That keeps the promise
// without a background goroutine: an entry cannot be shown as restorable after
// its window, and an expired secret does not wait for the next restart.
func (m *Module) sweepExpiredTrash(ctx context.Context) (int, error) {
	entries, err := m.st.Trash(ctx)
	if err != nil {
		return 0, err
	}
	now := m.deps.Now().UTC()
	purged := 0
	for _, entry := range entries {
		if entry.expired(now) && m.sweepTrashEntry(ctx, entry.ID, now) {
			purged++
		}
	}
	return purged, nil
}

// sweepTrashEntry re-reads the entry under the source lock. The list above is
// only a hint: a restore may have won the race between the list and this call,
// and a restored row must never be purged.
func (m *Module) sweepTrashEntry(ctx context.Context, id string, now time.Time) bool {
	mu := m.lock(id)
	mu.Lock()
	defer mu.Unlock()

	entry, err := m.st.TrashEntry(ctx, id)
	if err != nil || !entry.expired(now) {
		return false
	}
	if err := m.purgeTrashEntry(ctx, entry); err != nil {
		m.deps.Logger.Warn("database.trash.sweep_failed", "id", id, "err", err)
		return false
	}
	m.audit(ctx, "database.trash.purge", id, entry.Engine, map[string]any{"reason": "expired"})
	return true
}

// purgeTrashEntry removes what a permanent delete owns. The caller holds the
// source lock, so no restore can put the row back between these steps.
func (m *Module) purgeTrashEntry(ctx context.Context, entry TrashEntry) error {
	if m.secretDir() != "" {
		if err := m.removeSecret(entry.ID); err != nil {
			return err
		}
		if err := m.removeAdminSecret(entry.ID); err != nil {
			return err
		}
	}
	return m.st.Purge(ctx, entry.ID)
}

// sweepTrashOnStart is the boot-time sweep. A zero-dependency module has no
// registry to sweep, and it should not log a warning about it.
func (m *Module) sweepTrashOnStart(ctx context.Context) {
	if _, err := m.sweepExpiredTrash(ctx); err != nil && codeOf(err) != CodeNoStore {
		m.deps.Logger.Warn("database.trash.sweep", "err", err)
	}
}
