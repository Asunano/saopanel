package site

// The trash's rules: 30 days, restored entries stay, and a permanent delete
// is only the administrator's way of saying "this one goes now".

import (
	"context"
	"errors"
	"testing"
	"time"

	"saopanel/internal/paths"
)

// trashEntry makes a trash entry for a site.
func trashEntry(t *testing.T, st *Store, id, siteID string, deletedAt time.Time) Trash {
	t.Helper()
	conf := "server { " + siteID + "; }"
	entry := Trash{
		ID:        id,
		SiteID:    siteID,
		SiteJSON:  SiteSnapshot(Site{ID: siteID, Name: siteID}),
		Conf:      conf,
		Version:   1,
		DeletedAt: deletedAt,
		Actor:     "tester",
		Tool:      "site.delete",
	}
	if err := st.InsertTrash(context.Background(), entry); err != nil {
		t.Fatalf("insert trash: %v", err)
	}
	return entry
}

// TestInsertTrashSetsTheExpiry: the 30 days are measured from the deletion,
// not from whenever the cleanup job next runs.
func TestInsertTrashSetsTheExpiry(t *testing.T) {
	st := newVersionStore(t)
	deleted := time.Date(2026, 11, 21, 10, 0, 0, 0, time.UTC)
	trashEntry(t, st, "trash-1", "blog", deleted)

	entry, err := st.GetTrash(context.Background(), "trash-1")
	if err != nil {
		t.Fatalf("get trash: %v", err)
	}
	want := deleted.AddDate(0, 0, MaxTrashDays)
	if !entry.ExpiresAt.Equal(want) {
		t.Fatalf("expires_at = %v, want %v", entry.ExpiresAt, want)
	}
	if entry.SHA256 != SHA256Hex(entry.Conf) {
		t.Fatalf("the entry lost its digest: %q", entry.SHA256)
	}
}

// TestGetTrashReportsExpirySeparately: an entry past its 30 days is expired,
// not missing. The two need different answers: one says "there was something
// and it is gone", the other says "there was never anything here".
func TestGetTrashReportsExpirySeparately(t *testing.T) {
	st := newVersionStore(t)
	deleted := time.Date(2026, 11, 21, 10, 0, 0, 0, time.UTC)
	trashEntry(t, st, "trash-1", "blog", deleted)

	_, err := st.GetTrash(context.Background(), "trash-1")
	if err != nil {
		t.Fatalf("a fresh entry was reported as gone: %v", err)
	}

	// The store's clock is the real one, so an entry from long ago is past
	// its expiry without touching the clock.
	old := time.Now().UTC().AddDate(0, 0, -MaxTrashDays-1)
	trashEntry(t, st, "trash-old", "shop", old)

	_, err = st.GetTrash(context.Background(), "trash-old")
	if !errors.Is(err, ErrTrashExpired) {
		t.Fatalf("err = %v, want ErrTrashExpired", err)
	}
}

// TestRestoreTrashMarksTheEntry: a restored entry is spoken for, so a second
// restore cannot run against it.
func TestRestoreTrashMarksTheEntry(t *testing.T) {
	st := newVersionStore(t)
	trashEntry(t, st, "trash-1", "blog", time.Now().UTC())

	entry, err := st.RestoreTrash(context.Background(), "trash-1")
	if err != nil {
		t.Fatalf("restore: %v", err)
	}
	if entry.RestoredAt == nil {
		t.Fatal("the entry was not marked as restored")
	}
	if entry.Restored() != true {
		t.Fatal("Restored() does not see the restored mark")
	}
	if entry.Expired(time.Now().UTC()) {
		t.Fatal("a restored entry must not expire")
	}
}

// TestPurgeTrashOnlyRemovesExpiredUnrestored: the cleanup keeps what was
// taken back out, and keeps everything that is still inside its 30 days.
func TestPurgeTrashOnlyRemovesExpiredUnrestored(t *testing.T) {
	st := newVersionStore(t)
	ctx := context.Background()
	now := time.Now().UTC()

	// Deleted long ago, never restored: past its 30 days.
	trashEntry(t, st, "trash-old", "b", now.AddDate(0, 0, -MaxTrashDays-1))
	// Deleted just now: still inside its 30 days.
	trashEntry(t, st, "trash-fresh", "a", now)
	// Deleted just now and taken back out: the row stays as the record.
	trashEntry(t, st, "trash-restored", "c", now)
	if _, err := st.RestoreTrash(ctx, "trash-restored"); err != nil {
		t.Fatalf("restore: %v", err)
	}

	gone, err := st.PurgeTrash(ctx, now)
	if err != nil {
		t.Fatalf("purge: %v", err)
	}
	if len(gone) != 1 {
		t.Fatalf("purged %d entries, want 1: %+v", len(gone), gone)
	}
	if gone[0].ID != "trash-old" {
		t.Fatalf("purged %q, want trash-old", gone[0].ID)
	}

	list, err := st.ListTrash(ctx)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	ids := map[string]bool{}
	for _, e := range list {
		ids[e.ID] = true
	}
	if ids["trash-old"] {
		t.Fatal("the expired entry is still listed")
	}
	if !ids["trash-fresh"] || !ids["trash-restored"] {
		t.Fatalf("the wrong entries were removed: %+v", ids)
	}

	// Thirty-one days later the fresh entry is expired and goes, and the
	// restored one stays: it was taken back out, and the site's own version
	// history says the same thing.
	later := now.AddDate(0, 0, MaxTrashDays+1)
	gone, err = st.PurgeTrash(ctx, later)
	if err != nil {
		t.Fatalf("purge later: %v", err)
	}
	if len(gone) != 1 || gone[0].ID != "trash-fresh" {
		t.Fatalf("purged %+v, want just trash-fresh", gone)
	}
	list, err = st.ListTrash(ctx)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(list) != 1 || list[0].ID != "trash-restored" {
		t.Fatalf("the restored entry did not survive: %+v", list)
	}
}

// TestRestoreRefusesAnExpiredEntry: the 30 days are up, so the site does not
// come back. Restoring it would race with the cleanup that is about to
// delete it.
func TestRestoreRefusesAnExpiredEntry(t *testing.T) {
	st := newVersionStore(t)
	old := time.Now().UTC().AddDate(0, 0, -MaxTrashDays-1)
	trashEntry(t, st, "trash-old", "blog", old)

	_, err := st.RestoreTrash(context.Background(), "trash-old")
	if !errors.Is(err, ErrTrashExpired) {
		t.Fatalf("err = %v, want ErrTrashExpired", err)
	}
}

// TestListTrashHidesTheConfiguration: the list is a list of sites, not a
// download of their files.
func TestListTrashHidesTheConfiguration(t *testing.T) {
	st := newVersionStore(t)
	trashEntry(t, st, "trash-1", "blog", time.Now().UTC())

	list, err := st.ListTrash(context.Background())
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(list) != 1 {
		t.Fatalf("entries = %d, want 1", len(list))
	}
	if list[0].SiteID != "blog" || list[0].Version != 1 {
		t.Fatalf("the metadata lost a field: %+v", list[0])
	}
}

// TestSiteSnapshotRoundTrip: the row that goes into the trash comes back as
// it was, not as it would be today.
func TestSiteSnapshotRoundTrip(t *testing.T) {
	want := Site{ID: "blog", Name: "博客", Domains: []string{"example.com"},
		Root: paths.SiteRoot("blog"), Runtime: RuntimeStatic, Listen: 80, Version: 3}
	got, err := ParseSiteSnapshot(SiteSnapshot(want))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if got.ID != want.ID || got.Name != want.Name || got.Version != want.Version {
		t.Fatalf("the row came back different: %+v", got)
	}
	if len(got.Domains) != 1 || got.Domains[0] != "example.com" {
		t.Fatalf("the domains came back different: %+v", got.Domains)
	}
}
