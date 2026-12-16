package siterepo_test

// Shared fixtures for the siterepo tests. Every test runs against a real empty
// node database created by store.OpenNode — the P3 rule is "no panel rows
// imported", so the fresh-install schema is the only schema these tests should
// ever see. The clock is injected so timestamps are exact instead of "roughly
// now".

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"saopanel/internal/core/siterepo"
	"saopanel/internal/core/store"
)

// fakeClock is the Repo's time source.
type fakeClock struct{ t time.Time }

func (c *fakeClock) Now() time.Time { return c.t }

func (c *fakeClock) Advance(d time.Duration) { c.t = c.t.Add(d) }

// newRepo opens a fresh node database and builds a repository stamped with
// nodeID.
func newRepo(t *testing.T, nodeID string) (*siterepo.Repo, *store.DB, *fakeClock) {
	t.Helper()
	db, err := store.OpenNode(context.Background(),
		filepath.Join(t.TempDir(), "node.db"))
	if err != nil {
		t.Fatalf("open node db: %v", err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Errorf("close node db: %v", err)
		}
	})
	clk := &fakeClock{t: time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)}
	return siterepo.New(db.SQL(), nodeID, clk.Now), db, clk
}

// sampleSite is a valid create input with only the required fields set, so a
// test can assert which defaults the repository applied.
func sampleSite(id string) siterepo.Site {
	return siterepo.Site{
		ID:      id,
		Name:    "Site " + id,
		Domains: []string{id + ".example.com"},
		Root:    "/www/" + id,
	}
}

// mustCreate inserts one site and fails the test on error.
func mustCreate(t *testing.T, r *siterepo.Repo, id string) siterepo.Site {
	t.Helper()
	s, err := r.CreateSite(context.Background(), sampleSite(id))
	if err != nil {
		t.Fatalf("create site %s: %v", id, err)
	}
	return s
}

// wantErr asserts that a returned error wraps the typed sentinel the caller is
// expected to branch on. A raw SQL error must never be the only thing.
func wantErr(t *testing.T, err, want error) {
	t.Helper()
	if !errors.Is(err, want) {
		t.Fatalf("error = %v, want errors.Is(..., %v)", err, want)
	}
}

// assertDBNodeID reads one row's node_id straight from the table, so the
// assertion does not depend on the repository mapping it correctly.
func assertDBNodeID(t *testing.T, db *store.DB, table, id, want string) {
	t.Helper()
	var got string
	q := `SELECT node_id FROM ` + table + ` WHERE id = ?`
	if table == "sp_site_certificates" {
		q = `SELECT node_id FROM sp_site_certificates WHERE site_id = ?`
	}
	if err := db.SQL().QueryRow(q, id).Scan(&got); err != nil {
		t.Fatalf("read %s.node_id: %v", table, err)
	}
	if got != want {
		t.Errorf("%s.node_id = %q, want %q", table, got, want)
	}
}

// TestRepoUsesFreshNodeSchema is the "empty node DB" acceptance: one OpenNode
// call creates all five site tables and the repository can write immediately.
func TestRepoUsesFreshNodeSchema(t *testing.T) {
	r, db, _ := newRepo(t, "n_test")
	ctx := context.Background()

	for _, table := range []string{
		"sp_sites", "sp_site_versions", "sp_site_trash",
		"sp_site_certificates", "sp_site_backups",
	} {
		var typ string
		if err := db.SQL().QueryRowContext(ctx,
			`SELECT type FROM sqlite_master WHERE name = ?`, table).Scan(&typ); err != nil {
			t.Fatalf("table %s missing after OpenNode: %v", table, err)
		}
		if typ != "table" {
			t.Errorf("%s type = %q, want table", table, typ)
		}
	}

	if got := r.NodeID(); got != "n_test" {
		t.Errorf("Repo.NodeID() = %q, want n_test", got)
	}
	mustCreate(t, r, "blog")
}
