package site

import (
	"context"
	"testing"
	"time"

	sitemodel "saopanel/internal/site"
)

func insertTrashForCleanup(t *testing.T, trash *fakeTrash, id string, expires time.Time) {
	t.Helper()
	if err := trash.InsertTrash(context.Background(), sitemodel.Trash{
		ID:        id,
		SiteID:    id,
		Conf:      "server { listen 80; }",
		DeletedAt: expires.AddDate(0, 0, -sitemodel.MaxTrashDays),
		ExpiresAt: expires,
	}); err != nil {
		t.Fatalf("insert trash %s: %v", id, err)
	}
}

func TestCleanupExpiredTrashPurgesOnlyExpiredUnrestoredEntries(t *testing.T) {
	m, _, _, trash, _, node := newChangeModule(t)
	now := time.Now().UTC()
	insertTrashForCleanup(t, trash, "old", now.Add(-time.Hour))
	insertTrashForCleanup(t, trash, "live", now.AddDate(0, 0, 29))
	restored := now.Add(-time.Hour)
	if err := trash.InsertTrash(context.Background(), sitemodel.Trash{
		ID: "restored", SiteID: "restored", Conf: "server {}",
		DeletedAt: now.AddDate(0, 0, -31), ExpiresAt: now.Add(-time.Hour),
		RestoredAt: &restored,
	}); err != nil {
		t.Fatalf("insert restored trash: %v", err)
	}

	results := m.cleanupExpiredTrash(context.Background())
	if len(results) != 1 || results[0].ID != "old" || results[0].Outcome != TrashCleanupPurged {
		t.Fatalf("cleanup results = %+v, want only old purged", results)
	}
	if _, ok := trash.rows["old"]; ok {
		t.Fatal("expired entry is still present")
	}
	if _, ok := trash.rows["live"]; !ok {
		t.Fatal("unexpired entry was removed")
	}
	if _, ok := trash.rows["restored"]; !ok {
		t.Fatal("restored entry was removed")
	}
	if got := node.count("site.purgeTrash"); got != 1 {
		t.Fatalf("site.purgeTrash calls = %d, want 1", got)
	}
}

func TestCleanupExpiredTrashKeepsTheEntryWhenTheNodeIsOffline(t *testing.T) {
	m, _, _, trash, _, node := newChangeModule(t)
	insertTrashForCleanup(t, trash, "old", time.Now().UTC().Add(-time.Hour))
	m.SetAgent(nil)

	results := m.cleanupExpiredTrash(context.Background())
	if len(results) != 1 || results[0].ID != "old" || results[0].Outcome != TrashCleanupFailed {
		t.Fatalf("cleanup results = %+v, want one failed entry", results)
	}
	if _, ok := trash.rows["old"]; !ok {
		t.Fatal("expired entry was removed while the node was offline")
	}
	if got := node.count("site.purgeTrash"); got != 0 {
		t.Fatalf("site.purgeTrash calls = %d, want 0", got)
	}
}

func TestCleanupExpiredTrashDoesNothingWithoutExpiredEntries(t *testing.T) {
	m, _, _, trash, _, node := newChangeModule(t)
	insertTrashForCleanup(t, trash, "live", time.Now().UTC().AddDate(0, 0, 29))

	results := m.cleanupExpiredTrash(context.Background())
	if len(results) != 0 {
		t.Fatalf("cleanup results = %+v, want none", results)
	}
	if got := node.count("site.purgeTrash"); got != 0 {
		t.Fatalf("site.purgeTrash calls = %d, want 0", got)
	}
}
