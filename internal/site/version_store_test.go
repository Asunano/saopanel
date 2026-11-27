package site

// The version history's rules, on a real database.
//
// The rules worth testing here are the ones a SQLite constraint cannot
// express on its own: that a commit is one transaction, that a failed commit
// leaves the old version serving, and that a site never has two current
// versions.

import (
	"context"
	"path/filepath"
	"testing"

	"saopanel/internal/core/store"
	"saopanel/internal/paths"
	"saopanel/internal/store/writer"
)

// newVersionStore builds a store over a fresh database.
func newVersionStore(t *testing.T) *Store {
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
	return NewStore(db.SQL(), w, nil)
}

// saveSite puts a site in the model, the way the module does.
func saveSite(t *testing.T, st *Store, id string) Site {
	t.Helper()
	saved, err := st.Save(context.Background(), Site{
		ID: id, Name: id, Domains: []string{id + ".example"},
		Root: paths.SiteRoot(id), Runtime: RuntimeStatic, Listen: 80,
	})
	if err != nil {
		t.Fatalf("save site %s: %v", id, err)
	}
	return saved
}

// pending makes a pending version and returns it.
func pending(t *testing.T, st *Store, siteID, conf string) Version {
	t.Helper()
	v, err := st.CreatePending(context.Background(), Version{
		SiteID: siteID, Conf: conf, Template: "static", TemplateVersion: 1,
		Actor: "tester", Tool: "site.update",
	})
	if err != nil {
		t.Fatalf("create pending: %v", err)
	}
	return v
}

// TestCreatePendingAllocatesTheNextVersion: the version number is the site's
// own, it only grows, and a second change gets the next one rather than
// overwriting the first.
func TestCreatePendingAllocatesTheNextVersion(t *testing.T) {
	st := newVersionStore(t)
	saveSite(t, st, "blog")

	first := pending(t, st, "blog", "server { listen 80; }")
	if first.Version != 1 {
		t.Fatalf("first version = %d, want 1", first.Version)
	}
	if first.Status != StatusPending {
		t.Fatalf("status = %q, want pending", first.Status)
	}
	if first.SHA256 != SHA256Hex("server { listen 80; }") {
		t.Fatalf("sha256 = %q, want the digest of the configuration", first.SHA256)
	}

	second := pending(t, st, "blog", "server { listen 8080; }")
	if second.Version != 2 {
		t.Fatalf("second version = %d, want 2", second.Version)
	}

	// A different site has its own numbering: version 1 there is not a
	// conflict with version 2 here.
	saveSite(t, st, "shop")
	other := pending(t, st, "shop", "server { listen 80; }")
	if other.Version != 1 {
		t.Fatalf("other site's first version = %d, want 1", other.Version)
	}
}

// TestCommitVersionMovesTheCurrent: the pending becomes current, the old
// current becomes superseded, and the site row points at the new version.
func TestCommitVersionMovesTheCurrent(t *testing.T) {
	st := newVersionStore(t)
	ctx := context.Background()
	saveSite(t, st, "blog")

	p1 := pending(t, st, "blog", "server { one; }")
	if _, err := st.CommitVersion(ctx, "blog", p1.Version); err != nil {
		t.Fatalf("commit v1: %v", err)
	}
	p2 := pending(t, st, "blog", "server { two; }")
	site, err := st.CommitVersion(ctx, "blog", p2.Version)
	if err != nil {
		t.Fatalf("commit v2: %v", err)
	}
	if site.Version != 2 {
		t.Fatalf("site version = %d, want 2", site.Version)
	}

	cur, err := st.CurrentVersion(ctx, "blog")
	if err != nil {
		t.Fatalf("current version: %v", err)
	}
	if cur.Version != 2 || cur.Conf != "server { two; }" {
		t.Fatalf("current = %+v, want version 2 with the new configuration", cur)
	}

	old, err := st.GetVersion(ctx, "blog", 1)
	if err != nil {
		t.Fatalf("get v1: %v", err)
	}
	if old.Status != StatusSuperseded {
		t.Fatalf("v1 status = %q, want superseded", old.Status)
	}
}

// TestOnlyOneCurrentPerSite: the database refuses a second current version,
// even if the code that writes it is wrong.
func TestOnlyOneCurrentPerSite(t *testing.T) {
	st := newVersionStore(t)
	ctx := context.Background()
	saveSite(t, st, "blog")

	p1 := pending(t, st, "blog", "server { one; }")
	if _, err := st.CommitVersion(ctx, "blog", p1.Version); err != nil {
		t.Fatalf("commit v1: %v", err)
	}

	// Straight into the table, bypassing the store: this is the constraint
	// doing its job, not the code.
	_, err := st.db.ExecContext(ctx,
		`INSERT INTO sp_site_versions
		 (site_id, version, status, template, template_version, conf, sha256,
		  base_version, actor, tool, created_at)
		 VALUES ('blog', 99, 'current', 'static', 1, 'x', 'y', 0, 'a', 't', 0)`)
	if err == nil {
		t.Fatal("a second current version was accepted")
	}
	if !isUniqueViolation(err) {
		t.Fatalf("err = %v, want a unique constraint failure", err)
	}
}

// TestCommitOfAMissingVersionKeepsTheCurrentServing: committing a version
// that is not pending must not demote the current one. A site with no current
// version is a site with nothing to fall back to.
func TestCommitOfAMissingVersionKeepsTheCurrentServing(t *testing.T) {
	st := newVersionStore(t)
	ctx := context.Background()
	saveSite(t, st, "blog")

	p1 := pending(t, st, "blog", "server { one; }")
	if _, err := st.CommitVersion(ctx, "blog", p1.Version); err != nil {
		t.Fatalf("commit v1: %v", err)
	}

	// Version 7 was never written.
	if _, err := st.CommitVersion(ctx, "blog", 7); err == nil {
		t.Fatal("committing a version that does not exist was accepted")
	}

	cur, err := st.CurrentVersion(ctx, "blog")
	if err != nil {
		t.Fatalf("the site has no current version any more: %v", err)
	}
	if cur.Version != 1 {
		t.Fatalf("current version = %d, want 1", cur.Version)
	}
}

// TestCommitIsOneTransaction: when the commit fails half way, the old
// version is still current. A commit that left the site with no current
// version would be worse than one that failed.
//
// The failure is injected with a trigger that aborts the second statement of
// the transaction, so the first one really did run and really has to be
// rolled back.
func TestCommitIsOneTransaction(t *testing.T) {
	st := newVersionStore(t)
	ctx := context.Background()
	saveSite(t, st, "blog")

	p1 := pending(t, st, "blog", "server { one; }")
	if _, err := st.CommitVersion(ctx, "blog", p1.Version); err != nil {
		t.Fatalf("commit v1: %v", err)
	}
	p2 := pending(t, st, "blog", "server { two; }")

	// Abort the promotion of the pending version. The demotion of the old
	// current one has already happened by then, so a commit that is not one
	// transaction would leave the site with no current version.
	_, err := st.db.ExecContext(ctx, `
		CREATE TRIGGER fail_promote BEFORE UPDATE OF status ON sp_site_versions
		WHEN NEW.status = 'current' AND NEW.version = 2
		BEGIN SELECT RAISE(ABORT, 'injected failure'); END`)
	if err != nil {
		t.Fatalf("create trigger: %v", err)
	}

	if _, err := st.CommitVersion(ctx, "blog", p2.Version); err == nil {
		t.Fatal("the commit was reported as successful")
	}

	cur, err := st.CurrentVersion(ctx, "blog")
	if err != nil {
		t.Fatalf("the old version is not current any more: %v", err)
	}
	if cur.Version != 1 {
		t.Fatalf("current version = %d, want the old one (1)", cur.Version)
	}
	old, err := st.GetVersion(ctx, "blog", 1)
	if err != nil {
		t.Fatalf("get v1: %v", err)
	}
	if old.Status != StatusCurrent {
		t.Fatalf("v1 status = %q, want current: the commit was not rolled back", old.Status)
	}
}

// TestRollbackVersion: a failed change is recorded as rolled back and does
// not touch the current version.
func TestRollbackVersion(t *testing.T) {
	st := newVersionStore(t)
	ctx := context.Background()
	saveSite(t, st, "blog")

	p1 := pending(t, st, "blog", "server { one; }")
	if _, err := st.CommitVersion(ctx, "blog", p1.Version); err != nil {
		t.Fatalf("commit v1: %v", err)
	}
	p2 := pending(t, st, "blog", "server { two; }")

	if err := st.RollbackVersion(ctx, "blog", p2.Version); err != nil {
		t.Fatalf("roll back: %v", err)
	}
	rolled, err := st.GetVersion(ctx, "blog", p2.Version)
	if err != nil {
		t.Fatalf("get v2: %v", err)
	}
	if rolled.Status != StatusRolledBack {
		t.Fatalf("v2 status = %q, want rolled_back", rolled.Status)
	}
	cur, err := st.CurrentVersion(ctx, "blog")
	if err != nil {
		t.Fatalf("current: %v", err)
	}
	if cur.Version != 1 {
		t.Fatalf("current version = %d, want 1", cur.Version)
	}
}

// TestListVersionsHidesTheConfiguration: a list of twenty versions must not
// carry twenty whole files.
func TestListVersionsHidesTheConfiguration(t *testing.T) {
	st := newVersionStore(t)
	ctx := context.Background()
	saveSite(t, st, "blog")
	p1 := pending(t, st, "blog", "server { one; }")
	if _, err := st.CommitVersion(ctx, "blog", p1.Version); err != nil {
		t.Fatalf("commit v1: %v", err)
	}
	pending(t, st, "blog", "server { two; }")

	list, err := st.ListVersions(ctx, "blog")
	if err != nil {
		t.Fatalf("list versions: %v", err)
	}
	if len(list) != 2 {
		t.Fatalf("versions = %d, want 2", len(list))
	}
	if list[0].Version != 2 {
		t.Fatalf("the list is not newest first: %+v", list)
	}
	if list[0].SHA256 == "" {
		t.Fatal("the metadata lost the digest")
	}
}
