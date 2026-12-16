package appstorerepo_test

// Shared fixtures for the appstorerepo tests. Every test runs against a real
// empty node database created by store.OpenNode — P4b imports no panel rows, so
// the fresh-install schema is the only schema these tests should ever see. The
// clock is injected so timestamps are exact instead of "roughly now".

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"saopanel/internal/core/appstorerepo"
	"saopanel/internal/core/store"
)

// testNodeID is the agent id the fixture repositories stamp on every row.
const testNodeID = "n_7f3a"

// fakeClock is the Repo's time source.
type fakeClock struct{ t time.Time }

func (c *fakeClock) Now() time.Time { return c.t }

func (c *fakeClock) Advance(d time.Duration) { c.t = c.t.Add(d) }

// newRepo opens a fresh node database and builds a repository stamped with
// nodeID. The returned clock lets a test move time between two writes that must
// be distinguishable by updated_at.
func newRepo(t *testing.T, nodeID string) (*appstorerepo.Repo, *store.DB, *fakeClock) {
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
	return appstorerepo.New(db.SQL(), nodeID, clk.Now), db, clk
}

// sampleApp is a valid install record. The version directory is a fake host
// path: these tests exercise the ledger, not the installer.
func sampleApp(id string) appstorerepo.Record {
	return appstorerepo.Record{
		ID:           id,
		Version:      "1.27.0",
		Build:        "1",
		VersionDir:   "/opt/apps/" + id + "/1.27.0",
		State:        appstorerepo.Installing,
		Unit:         id + ".service",
		Capabilities: []string{"config", "reload", "service"},
		Message:      "installing",
	}
}

// mustPut inserts one app and fails the test on error.
func mustPut(t *testing.T, r *appstorerepo.Repo, rec appstorerepo.Record) appstorerepo.Record {
	t.Helper()
	out, err := r.Put(context.Background(), rec)
	if err != nil {
		t.Fatalf("put app %s: %v", rec.ID, err)
	}
	return out
}

// wantErr asserts that a returned error wraps the typed sentinel the caller is
// expected to branch on. A raw SQL error must never be the only thing.
func wantErr(t *testing.T, err, want error) {
	t.Helper()
	if !errors.Is(err, want) {
		t.Fatalf("error = %v, want errors.Is(..., %v)", err, want)
	}
}

// countApps reads the row count straight from the table, so an assertion about
// "upsert, not insert" does not trust the repository's own reader.
func countApps(t *testing.T, db *store.DB) int {
	t.Helper()
	var n int
	if err := db.SQL().QueryRowContext(context.Background(),
		`SELECT COUNT(1) FROM sp_appstore_installed`).Scan(&n); err != nil {
		t.Fatalf("count app rows: %v", err)
	}
	return n
}

// assertDBNodeID reads one row's node_id straight from the table: the ownership
// column is written by the repository and is not part of Record, so the only
// way to see it is to ask the database.
func assertDBNodeID(t *testing.T, db *store.DB, id, want string) {
	t.Helper()
	var got string
	if err := db.SQL().QueryRowContext(context.Background(),
		`SELECT node_id FROM sp_appstore_installed WHERE id = ?`, id).Scan(&got); err != nil {
		t.Fatalf("read node_id of %s: %v", id, err)
	}
	if got != want {
		t.Errorf("node_id of %s = %q, want %q", id, got, want)
	}
}

// assertSameRow compares the fields a Put is supposed to store, so a failure
// names the field instead of dumping two structs.
func assertSameRow(t *testing.T, want, got appstorerepo.Record) {
	t.Helper()
	if got.ID != want.ID || got.Version != want.Version || got.Build != want.Build ||
		got.VersionDir != want.VersionDir || got.State != want.State ||
		got.Unit != want.Unit || got.Message != want.Message ||
		got.ResourceVersion != want.ResourceVersion ||
		!got.UpdatedAt.Equal(want.UpdatedAt) {
		t.Errorf("stored row = %+v, want %+v", got, want)
	}
	if len(got.Capabilities) != len(want.Capabilities) {
		t.Fatalf("capabilities = %v, want %v", got.Capabilities, want.Capabilities)
	}
	for i := range want.Capabilities {
		if got.Capabilities[i] != want.Capabilities[i] {
			t.Errorf("capabilities[%d] = %q, want %q",
				i, got.Capabilities[i], want.Capabilities[i])
		}
	}
}
