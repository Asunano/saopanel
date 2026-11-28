package site

// The delete path, and the crash window it leaves behind.
//
// The delete is three steps - the trash entry is written, the configuration
// is archived on the node, the row is removed - and the interesting cases are
// the ones where a step did not happen.
//
// These tests use the real store over a real SQLite database wherever the
// database's own rules matter, because that is where the bug lived: the
// trash table's id is a primary key, and a fake that keeps its entries in a
// map cannot tell a unique violation from a success.

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"saopanel/internal/core/store"
	"saopanel/internal/paths"
	sitemodel "saopanel/internal/site"
	"saopanel/internal/store/writer"
)

// newRealStore builds the real store over a fresh database.
func newRealStore(t *testing.T) *sitemodel.Store {
	t.Helper()
	dir := t.TempDir()
	db, err := store.Open(context.Background(), filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	w, err := writer.Open(db.SQL(), writer.Options{})
	if err != nil {
		t.Fatalf("open writer: %v", err)
	}
	w.Start(context.Background())
	t.Cleanup(func() {
		w.Close()
		db.Close()
	})
	return sitemodel.NewStore(db.SQL(), w, nil)
}

// newRealDeleteModule builds a module whose store is a real SQLite database.
//
// The node link is still a fake - the node's own behaviour is tested in the
// agent's package - but the database is the real one, so the trash table's
// primary key is enforced.
func newRealDeleteModule(t *testing.T) (*Module, *sitemodel.Store, *fakeNode) {
	t.Helper()
	st := newRealStore(t)
	node := &fakeNode{}
	m := New(Deps{
		Store:    st,
		Versions: st,
		Trash:    st,
		Archiver: st,
		ConfDir:  paths.SiteConf(),
		WebRoot:  paths.WWW(),
		Logger:   testLogger(),
	})
	m.SetAgent(node)
	return m, st, node
}

// saveRealSite puts a site in the real store, with a committed version.
func saveRealSite(t *testing.T, st *sitemodel.Store, id string) {
	t.Helper()
	ctx := context.Background()
	if _, err := st.Save(ctx, sitemodel.Site{
		ID: id, Name: id, Domains: []string{id + ".example"},
		Root: paths.SiteRoot(id), Runtime: sitemodel.RuntimeStatic, Listen: 80,
	}); err != nil {
		t.Fatalf("save site: %v", err)
	}
	conf := "server {\n    listen 80;\n    server_name " + id + ".example;\n}\n"
	pending, err := st.CreatePending(ctx, sitemodel.Version{
		SiteID: id, Conf: conf, Template: "static", TemplateVersion: 1,
		Actor: "tester", Tool: "site.save",
	})
	if err != nil {
		t.Fatalf("create pending: %v", err)
	}
	if _, err := st.CommitVersion(ctx, id, pending.Version); err != nil {
		t.Fatalf("commit: %v", err)
	}
}

// trashCount returns how many entries the recycle bin holds.
func trashCount(t *testing.T, st *sitemodel.Store) int {
	t.Helper()
	list, err := st.ListTrash(context.Background())
	if err != nil {
		t.Fatalf("list trash: %v", err)
	}
	return len(list)
}

// TestDeleteOnARealDatabaseWritesOneTrashEntry: the delete must not write
// the trash entry twice.
//
// This is the case the fake could not catch. sp_site_trash.id is a primary
// key, so the second write is a unique violation and the whole delete fails
// on a real database - the site is left in a state where the configuration
// is in the trash and the row is still there.
func TestDeleteOnARealDatabaseWritesOneTrashEntry(t *testing.T) {
	m, st, _ := newRealDeleteModule(t)
	saveRealSite(t, st, "blog")

	if err := m.Delete(context.Background(), "blog"); err != nil {
		t.Fatalf("delete: %v", err)
	}

	if n := trashCount(t, st); n != 1 {
		t.Fatalf("the recycle bin holds %d entries, want 1", n)
	}
	// The row is gone.
	if _, err := st.Get(context.Background(), "blog"); !errors.Is(err, sitemodel.ErrNotFound) {
		t.Fatalf("the site row is still there: %v", err)
	}
	// The version that was serving is marked trashed.
	ver, err := st.GetVersion(context.Background(), "blog", 1)
	if err != nil {
		t.Fatalf("read version: %v", err)
	}
	if ver.Status != sitemodel.StatusTrashed {
		t.Fatalf("version 1 is %s, want trashed", ver.Status)
	}
}

// TestDeleteRestoreDeleteAgainOnARealDatabase: a site that is deleted,
// restored and deleted again must not collide with itself.
//
// The first entry stays in the recycle bin after the restore - it is the
// record that the site was deleted and taken back out - so the second
// delete's entry has to be a different one.
func TestDeleteRestoreDeleteAgainOnARealDatabase(t *testing.T) {
	m, st, _ := newRealDeleteModule(t)
	ctx := context.Background()
	saveRealSite(t, st, "blog")

	if err := m.Delete(ctx, "blog"); err != nil {
		t.Fatalf("the first delete: %v", err)
	}
	list, err := st.ListTrash(ctx)
	if err != nil {
		t.Fatalf("list trash: %v", err)
	}
	if len(list) != 1 {
		t.Fatalf("%d entries after the first delete, want 1", len(list))
	}
	first := list[0].ID

	// The site comes back: the row is written again and the entry is marked
	// restored.
	saveRealSite(t, st, "blog")
	if _, err := st.RestoreTrash(ctx, first); err != nil {
		t.Fatalf("restore: %v", err)
	}

	// The second delete must succeed.
	if err := m.Delete(ctx, "blog"); err != nil {
		t.Fatalf("the second delete: %v", err)
	}
	list, err = st.ListTrash(ctx)
	if err != nil {
		t.Fatalf("list trash: %v", err)
	}
	if len(list) != 2 {
		t.Fatalf("%d entries after the second delete, want 2", len(list))
	}
	ids := map[string]bool{}
	for _, e := range list {
		if ids[e.ID] {
			t.Fatalf("the entry %q is in the bin twice", e.ID)
		}
		ids[e.ID] = true
	}
	if !ids[first] {
		t.Fatalf("the first entry %q is gone", first)
	}
}

// TestTwoTrashEntriesForOneSiteHaveDifferentIds: the id of an entry has to
// be unique, not merely derived from the site.
//
// The site id alone is not enough: a site that is deleted, restored and
// deleted again would produce the same id twice, and the second one would be
// refused by the primary key.
func TestTwoTrashEntriesForOneSiteHaveDifferentIds(t *testing.T) {
	m, _, _ := newRealDeleteModule(t)
	first := m.trashID("blog")
	second := m.trashID("blog")
	if first == second {
		t.Fatalf("two deletions of the same site produced the same id %q", first)
	}
	if first == m.trashID("shop") {
		t.Fatalf("two different sites produced the same id %q", first)
	}
}
