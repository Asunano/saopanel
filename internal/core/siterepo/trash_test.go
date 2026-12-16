package siterepo_test

// sp_site_trash behaviour: the snapshot a delete leaves behind, its expiry
// window, restore, and the two removal paths.

import (
	"context"
	"testing"
	"time"

	"saopanel/internal/core/siterepo"
)

func sampleTrash(id, siteID string) siterepo.Trash {
	return siterepo.Trash{
		ID:       id,
		SiteID:   siteID,
		SiteJSON: `{"id":"` + siteID + `","resource_version":2}`,
		Conf:     "server { listen 80; }",
		Version:  1,
		Actor:    "local-admin",
		Tool:     "site.delete",
	}
}

// TestInsertTrashDefaultsAndGet pins the expiry computed at insert time, the
// digest of the configuration and that Get returns the row snapshot unchanged.
func TestInsertTrashDefaultsAndGet(t *testing.T) {
	r, _, clk := newRepo(t, "n_test")
	ctx := context.Background()

	in := sampleTrash("t1", "blog")
	in.Note = "wrong button"
	if err := r.InsertTrash(ctx, in); err != nil {
		t.Fatalf("insert trash: %v", err)
	}
	got, err := r.GetTrash(ctx, "t1")
	if err != nil {
		t.Fatalf("get trash: %v", err)
	}
	if !got.DeletedAt.Equal(clk.Now()) {
		t.Errorf("deleted_at = %v, want %v", got.DeletedAt, clk.Now())
	}
	wantExpiry := clk.Now().AddDate(0, 0, siterepo.MaxTrashDays)
	if !got.ExpiresAt.Equal(wantExpiry) {
		t.Errorf("expires_at = %v, want %v", got.ExpiresAt, wantExpiry)
	}
	if got.SHA256 != siterepo.ContentSHA256(in.Conf) {
		t.Errorf("sha = %q, want digest of conf", got.SHA256)
	}
	if got.SiteJSON != in.SiteJSON || got.Conf != in.Conf || got.Version != 1 {
		t.Errorf("stored payload = %+v", got)
	}
	if got.Note != "wrong button" || got.Restored() {
		t.Errorf("note/restored = %q/%v", got.Note, got.Restored())
	}
}

// TestInsertTrashRequiresSnapshot keeps an unrestorable row out of the table.
func TestInsertTrashRequiresSnapshot(t *testing.T) {
	r, _, _ := newRepo(t, "n_test")
	ctx := context.Background()

	bad := sampleTrash("t1", "blog")
	bad.SiteJSON = ""
	if err := r.InsertTrash(ctx, bad); err == nil {
		t.Fatal("insert without site_json succeeded")
	}
	if err := r.InsertTrash(ctx, sampleTrash("t1", "blog")); err != nil {
		t.Fatalf("insert trash: %v", err)
	}
	wantErr(t, r.InsertTrash(ctx, sampleTrash("t1", "shop")), siterepo.ErrExists)
}

// TestListTrashAndUnrestored covers both lists: the newest-first metadata list
// and the recovery list with payloads.
func TestListTrashAndUnrestored(t *testing.T) {
	r, _, clk := newRepo(t, "n_test")
	ctx := context.Background()
	if err := r.InsertTrash(ctx, sampleTrash("old", "blog")); err != nil {
		t.Fatalf("insert old: %v", err)
	}
	clk.Advance(time.Hour)
	if err := r.InsertTrash(ctx, sampleTrash("new", "shop")); err != nil {
		t.Fatalf("insert new: %v", err)
	}

	list, err := r.ListTrash(ctx)
	if err != nil {
		t.Fatalf("list trash: %v", err)
	}
	if len(list) != 2 || list[0].ID != "new" || list[1].ID != "old" {
		t.Fatalf("list = %+v, want new then old", list)
	}
	if list[0].SHA256 == "" || list[0].SiteID != "shop" {
		t.Errorf("meta = %+v", list[0])
	}

	unrestored, err := r.ListUnrestored(ctx)
	if err != nil {
		t.Fatalf("list unrestored: %v", err)
	}
	if len(unrestored) != 2 || unrestored[0].ID != "old" {
		t.Fatalf("unrestored = %+v, want old first", unrestored)
	}
	if unrestored[0].Conf == "" || unrestored[0].SiteJSON == "" {
		t.Errorf("recovery list lost the payload: %+v", unrestored[0])
	}
}

// TestMarkRestored stamps once and refuses a second restore.
func TestMarkRestored(t *testing.T) {
	r, _, clk := newRepo(t, "n_test")
	ctx := context.Background()
	if err := r.InsertTrash(ctx, sampleTrash("t1", "blog")); err != nil {
		t.Fatalf("insert: %v", err)
	}
	clk.Advance(2 * time.Minute)

	if err := r.MarkRestored(ctx, "t1"); err != nil {
		t.Fatalf("mark restored: %v", err)
	}
	got, err := r.GetTrash(ctx, "t1")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.RestoredAt == nil || !got.RestoredAt.Equal(clk.Now()) {
		t.Errorf("restored_at = %v, want %v", got.RestoredAt, clk.Now())
	}
	if got.Expired(clk.Now()) {
		t.Error("a restored entry reports expired")
	}

	unrestored, err := r.ListUnrestored(ctx)
	if err != nil {
		t.Fatalf("list unrestored: %v", err)
	}
	if len(unrestored) != 0 {
		t.Errorf("unrestored after restore = %+v", unrestored)
	}

	wantErr(t, r.MarkRestored(ctx, "t1"), siterepo.ErrConflict)
	wantErr(t, r.MarkRestored(ctx, "missing"), siterepo.ErrNotFound)
}

// TestPurgeReturnsEntryAndRemoves proves the purge hands back the payload the
// caller needs for the files it is about to delete.
func TestPurgeReturnsEntryAndRemoves(t *testing.T) {
	r, _, _ := newRepo(t, "n_test")
	ctx := context.Background()
	if err := r.InsertTrash(ctx, sampleTrash("t1", "blog")); err != nil {
		t.Fatalf("insert: %v", err)
	}

	purged, err := r.Purge(ctx, "t1")
	if err != nil {
		t.Fatalf("purge: %v", err)
	}
	if purged.ID != "t1" || purged.Conf == "" || purged.SiteJSON == "" {
		t.Errorf("purged = %+v, want the payload", purged)
	}
	_, err = r.GetTrash(ctx, "t1")
	wantErr(t, err, siterepo.ErrNotFound)
	_, err = r.Purge(ctx, "t1")
	wantErr(t, err, siterepo.ErrNotFound)
}

// TestDeleteTrash drops only the row.
func TestDeleteTrash(t *testing.T) {
	r, _, _ := newRepo(t, "n_test")
	ctx := context.Background()
	if err := r.InsertTrash(ctx, sampleTrash("t1", "blog")); err != nil {
		t.Fatalf("insert: %v", err)
	}
	if err := r.DeleteTrash(ctx, "t1"); err != nil {
		t.Fatalf("delete trash: %v", err)
	}
	_, err := r.GetTrash(ctx, "t1")
	wantErr(t, err, siterepo.ErrNotFound)
	wantErr(t, r.DeleteTrash(ctx, "t1"), siterepo.ErrNotFound)
}
