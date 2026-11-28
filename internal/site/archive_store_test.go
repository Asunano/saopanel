package site

// The delete's rules, on a real database.
//
// These are the rules a fake cannot check. The trash table's id is a primary
// key, so writing the same entry twice is a unique violation - and a fake
// that keeps its entries in a map would happily let it happen, or hide it.
// The second delete of the same site is the other one: the first delete's
// entry is still there after a restore, so the second delete has to produce
// a different id or it collides with the first.

import (
	"context"
	"errors"
	"testing"
	"time"

	"saopanel/internal/paths"
)

// countTrash returns how many entries the recycle bin holds.
func countTrash(t *testing.T, st *Store) int {
	t.Helper()
	var n int
	err := st.db.QueryRowContext(context.Background(),
		`SELECT COUNT(*) FROM sp_site_trash`).Scan(&n)
	if err != nil {
		t.Fatalf("count trash: %v", err)
	}
	return n
}

// currentVersion returns the version the site is serving.
func currentVersion(t *testing.T, st *Store, siteID string) Version {
	t.Helper()
	v, err := st.CurrentVersion(context.Background(), siteID)
	if err != nil {
		t.Fatalf("current version of %s: %v", siteID, err)
	}
	return v
}

// TestArchiveSiteAfterTheEntryIsWritten: the caller writes the trash entry
// and then asks the store to commit the delete. The entry must not be
// written twice - sp_site_trash.id is a primary key, and a second insert of
// the same id is a unique violation on a real database.
//
// This is the test the fake could not do: the fake's map would have taken
// the second write without a word.
func TestArchiveSiteAfterTheEntryIsWritten(t *testing.T) {
	st := newVersionStore(t)
	ctx := context.Background()
	siteID := "blog"
	saveSite(t, st, siteID)
	pending(t, st, siteID, "server { listen 80; }")
	if _, err := st.CommitVersion(ctx, siteID, 1); err != nil {
		t.Fatalf("commit: %v", err)
	}

	entry := Trash{
		ID:        "trash-blog-1",
		SiteID:    siteID,
		SiteJSON:  SiteSnapshot(Site{ID: siteID, Name: siteID}),
		Conf:      "server { listen 80; }",
		Version:   1,
		DeletedAt: time.Now().UTC(),
		Actor:     "tester",
		Tool:      "site.delete",
	}
	if err := st.InsertTrash(ctx, entry); err != nil {
		t.Fatalf("insert trash: %v", err)
	}

	if err := st.ArchiveSite(ctx, siteID, entry.ID); err != nil {
		t.Fatalf("archive site: %v", err)
	}

	// Exactly one entry. Two would mean the store wrote it again.
	if n := countTrash(t, st); n != 1 {
		t.Fatalf("the recycle bin holds %d entries, want 1", n)
	}
	// The row is gone and the version is marked trashed.
	if _, err := st.Get(ctx, siteID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("the site row is still there: %v", err)
	}
	ver, err := st.GetVersion(ctx, siteID, 1)
	if err != nil {
		t.Fatalf("read version: %v", err)
	}
	if ver.Status != StatusTrashed {
		t.Fatalf("version 1 is %s, want trashed", ver.Status)
	}
}

// TestArchiveSiteWithoutTheEntryRefuses: the entry is what a restore would
// read, so a delete that removes the row without it leaves a deleted site
// nobody can bring back. The store refuses.
func TestArchiveSiteWithoutTheEntryRefuses(t *testing.T) {
	st := newVersionStore(t)
	ctx := context.Background()
	siteID := "blog"
	saveSite(t, st, siteID)

	err := st.ArchiveSite(ctx, siteID, "trash-that-was-never-written")
	if !errors.Is(err, ErrTrashEntryMissing) {
		t.Fatalf("err = %v, want ErrTrashEntryMissing", err)
	}
	// The row is still there: nothing was removed.
	if _, err := st.Get(ctx, siteID); err != nil {
		t.Fatalf("the site row was removed anyway: %v", err)
	}
}

// TestDeleteRestoreDeleteAgain: a site that is deleted, restored and deleted
// again leaves two entries in the recycle bin, and the second delete must
// not collide with the first.
//
// A restore marks the entry as restored and leaves it where it is, so the id
// of the first entry is still taken. The second delete has to produce a
// different one.
func TestDeleteRestoreDeleteAgain(t *testing.T) {
	st := newVersionStore(t)
	ctx := context.Background()
	siteID := "blog"
	saveSite(t, st, siteID)
	pending(t, st, siteID, "server { listen 80; }")
	if _, err := st.CommitVersion(ctx, siteID, 1); err != nil {
		t.Fatalf("commit: %v", err)
	}

	first := deleteOnce(t, st, siteID, "trash-blog-1", 1)

	// The site comes back: the row is written again and the first entry is
	// marked restored. The entry itself stays - it is the record that the
	// site was deleted and taken back out.
	if _, err := st.Save(ctx, Site{
		ID: siteID, Name: siteID, Domains: []string{siteID + ".example"},
		Root: paths.SiteRoot(siteID), Runtime: RuntimeStatic, Listen: 80,
	}); err != nil {
		t.Fatalf("save the restored site: %v", err)
	}
	if _, err := st.RestoreTrash(ctx, first.ID); err != nil {
		t.Fatalf("restore: %v", err)
	}

	// The second delete. It must succeed: the first entry's id is taken.
	second := deleteOnce(t, st, siteID, "trash-blog-2", 2)

	// Both entries are there, and the ids differ.
	if n := countTrash(t, st); n != 2 {
		t.Fatalf("the recycle bin holds %d entries, want 2", n)
	}
	entry, err := st.GetTrash(ctx, second.ID)
	if err != nil {
		t.Fatalf("read the second entry: %v", err)
	}
	if entry.ID == first.ID {
		t.Fatalf("the second entry reused the first entry's id %q", entry.ID)
	}
}

// deleteOnce writes one recycle bin entry and archives the site against it.
// It is the whole of one delete, so the test that calls it twice does not
// have to spell out the steps twice.
func deleteOnce(t *testing.T, st *Store, siteID, trashID string, version int) Trash {
	t.Helper()
	ctx := context.Background()
	entry := Trash{
		ID:        trashID,
		SiteID:    siteID,
		SiteJSON:  SiteSnapshot(Site{ID: siteID, Name: siteID}),
		Conf:      "server { listen 80; }",
		Version:   version,
		DeletedAt: time.Now().UTC(),
		Actor:     "tester",
		Tool:      "site.delete",
	}
	if err := st.InsertTrash(ctx, entry); err != nil {
		t.Fatalf("insert the entry %s: %v", trashID, err)
	}
	if err := st.ArchiveSite(ctx, siteID, entry.ID); err != nil {
		t.Fatalf("the delete with %s: %v", trashID, err)
	}
	return entry
}

// TestTheSameEntryCannotBeWrittenTwice: the constraint is the database's,
// and the database is the one that enforces it. This is the proof that the
// bug the fake hid is a bug.
func TestTheSameEntryCannotBeWrittenTwice(t *testing.T) {
	st := newVersionStore(t)
	ctx := context.Background()
	entry := Trash{
		ID:        "trash-blog-1",
		SiteID:    "blog",
		SiteJSON:  SiteSnapshot(Site{ID: "blog"}),
		Conf:      "server { listen 80; }",
		Version:   1,
		DeletedAt: time.Now().UTC(),
		Actor:     "tester",
		Tool:      "site.delete",
	}
	if err := st.InsertTrash(ctx, entry); err != nil {
		t.Fatalf("insert trash: %v", err)
	}
	err := st.InsertTrash(ctx, entry)
	if err == nil {
		t.Fatal("the same entry was written twice and the database allowed it")
	}
}

// TestListUnrestoredTrashSkipsTheRestoredOnes: the crash-recovery routine
// asks for the entries that were never taken back out, and a restored entry
// is not one of them - it describes a deletion that was taken back.
func TestListUnrestoredTrashSkipsTheRestoredOnes(t *testing.T) {
	st := newVersionStore(t)
	ctx := context.Background()
	trashEntry(t, st, "trash-1", "blog", time.Now().UTC())
	trashEntry(t, st, "trash-2", "shop", time.Now().UTC())
	if _, err := st.RestoreTrash(ctx, "trash-2"); err != nil {
		t.Fatalf("restore: %v", err)
	}

	list, err := st.ListUnrestoredTrash(ctx)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(list) != 1 {
		t.Fatalf("%d unrestored entries, want 1: %+v", len(list), list)
	}
	if list[0].ID != "trash-1" {
		t.Fatalf("the wrong entry was listed: %+v", list[0])
	}
}

// TestMarkTrashFailedKeepsTheEntry: a person has to look at the entries
// that could not be settled, so marking one keeps it and writes down why.
func TestMarkTrashFailedKeepsTheEntry(t *testing.T) {
	st := newVersionStore(t)
	ctx := context.Background()
	trashEntry(t, st, "trash-1", "blog", time.Now().UTC())

	if err := st.MarkTrashFailed(ctx, "trash-1", "the file on the node is neither the one that was archived nor absent"); err != nil {
		t.Fatalf("mark: %v", err)
	}
	entry, err := st.GetTrash(ctx, "trash-1")
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if entry.Note == "" {
		t.Fatal("the entry has no note")
	}
	if n := countTrash(t, st); n != 1 {
		t.Fatalf("the entry was removed: %d entries left", n)
	}
}
