package databaserepo_test

// Shared fixtures for the databaserepo tests. Every test runs against a real
// empty node database created by store.OpenNode — P4d imports no panel rows, so
// the fresh-install schema is the only schema these tests should see. The clock
// is injected so timestamps are exact instead of "roughly now".

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"saopanel/internal/core/databaserepo"
	"saopanel/internal/core/store"
)

// testNodeID is the agent id the fixture repositories stamp on every row.
const testNodeID = "n_7f3a"

// clockStart is the injected "now" of a fresh fixture.
var clockStart = time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

// fakeClock is the Repo's time source. Tests advance it when two writes must be
// distinguishable by created_at/updated_at.
type fakeClock struct{ t time.Time }

func (c *fakeClock) Now() time.Time          { return c.t }
func (c *fakeClock) Advance(d time.Duration) { c.t = c.t.Add(d) }

// newRepo opens a fresh node database and builds a repository stamped with
// testNodeID.
func newRepo(t *testing.T) (*databaserepo.Repo, *store.DB, *fakeClock) {
	t.Helper()
	db, err := store.OpenNode(context.Background(), filepath.Join(t.TempDir(), "node.db"))
	if err != nil {
		t.Fatalf("open node db: %v", err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Errorf("close node db: %v", err)
		}
	})
	clk := &fakeClock{t: clockStart}
	return databaserepo.New(db.SQL(), testNodeID, clk.Now), db, clk
}

// sampleServer is a valid managed MariaDB server with a file reference, not a
// DSN: the fixtures must never put a credential in a row.
func sampleServer(id string) databaserepo.Server {
	return databaserepo.Server{
		ID:             id,
		Engine:         databaserepo.EngineMariaDB,
		Name:           "MariaDB " + id,
		Listen:         "127.0.0.1:3306",
		ManagementMode: databaserepo.ManagementManaged,
		Version:        "11.4.2",
		SecretRef:      "state/secrets/databases/" + id + ".dsn",
	}
}

// sampleDatabase is a valid schema row on serverID.
func sampleDatabase(id, serverID, name string) databaserepo.Database {
	return databaserepo.Database{
		ID:       id,
		ServerID: serverID,
		Name:     name,
		Charset:  "utf8mb4",
		Purpose:  "site",
	}
}

// sampleBackup is a valid ready dump row.
func sampleBackup(id, databaseID, name string) databaserepo.Backup {
	return databaserepo.Backup{
		ID:         id,
		DatabaseID: databaseID,
		Name:       name,
		Path:       "state/backups/databases/" + databaseID + "/" + name,
		SizeBytes:  1024,
		SHA256:     "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
		State:      databaserepo.BackupReady,
	}
}

// mustCreateServer inserts one server and fails the test on error.
func mustCreateServer(t *testing.T, r *databaserepo.Repo, id string) databaserepo.Server {
	t.Helper()
	srv, err := r.CreateServer(context.Background(), sampleServer(id))
	if err != nil {
		t.Fatalf("create server %s: %v", id, err)
	}
	return srv
}

// mustCreateDatabase inserts one schema and fails the test on error.
func mustCreateDatabase(t *testing.T, r *databaserepo.Repo, serverID, name string) databaserepo.Database {
	t.Helper()
	db, err := r.CreateDatabase(context.Background(),
		sampleDatabase(serverID+":"+name, serverID, name))
	if err != nil {
		t.Fatalf("create database %s on %s: %v", name, serverID, err)
	}
	return db
}

// mustCreateBackup inserts one catalogue row and fails the test on error.
func mustCreateBackup(t *testing.T, r *databaserepo.Repo, databaseID, name string) databaserepo.Backup {
	t.Helper()
	b, err := r.CreateBackup(context.Background(),
		sampleBackup(databaseID+":"+name, databaseID, name))
	if err != nil {
		t.Fatalf("create backup %s of %s: %v", name, databaseID, err)
	}
	return b
}

// wantErr asserts that a returned error wraps the typed sentinel the caller is
// expected to branch on. A raw SQL error must never be the only thing.
func wantErr(t *testing.T, err, want error) {
	t.Helper()
	if !errors.Is(err, want) {
		t.Fatalf("error = %v, want errors.Is(..., %v)", err, want)
	}
}

// countRows reads a row count straight from the table, so an assertion about
// "rejected, not silently inserted" does not trust the repository's own reader.
func countRows(t *testing.T, db *store.DB, table string) int {
	t.Helper()
	var n int
	if err := db.SQL().QueryRow(`SELECT COUNT(1) FROM ` + table).Scan(&n); err != nil {
		t.Fatalf("count %s: %v", table, err)
	}
	return n
}

// assertNodeID reads one row's node_id straight from the table, so the
// assertion does not depend on a struct field the API deliberately omits.
func assertNodeID(t *testing.T, db *store.DB, table, id string) {
	t.Helper()
	var got string
	if err := db.SQL().QueryRow(`SELECT node_id FROM `+table+` WHERE id = ?`, id).Scan(&got); err != nil {
		t.Fatalf("read %s.node_id of %s: %v", table, id, err)
	}
	if got != testNodeID {
		t.Errorf("%s.node_id of %s = %q, want %q", table, id, got, testNodeID)
	}
}

// TestRepoUsesFreshNodeSchema is the "empty node DB" acceptance: one OpenNode
// call creates the three tables and the repository can write immediately.
func TestRepoUsesFreshNodeSchema(t *testing.T) {
	r, db, _ := newRepo(t)
	ctx := context.Background()

	for _, table := range []string{"sp_database_servers", "sp_databases", "sp_database_backups"} {
		var typ string
		if err := db.SQL().QueryRowContext(ctx,
			`SELECT type FROM sqlite_master WHERE name = ?`, table).Scan(&typ); err != nil {
			t.Fatalf("table %s missing after OpenNode: %v", table, err)
		}
		if typ != "table" {
			t.Errorf("%s type = %q, want table", table, typ)
		}
	}
	if got := r.NodeID(); got != testNodeID {
		t.Errorf("Repo.NodeID() = %q, want %q", got, testNodeID)
	}

	servers, err := r.ListServers(ctx)
	if err != nil {
		t.Fatalf("list servers: %v", err)
	}
	if servers == nil || len(servers) != 0 {
		t.Errorf("fresh ListServers = %#v, want a non-nil empty slice", servers)
	}
	databases, err := r.ListDatabases(ctx, "srv")
	if err != nil {
		t.Fatalf("list databases: %v", err)
	}
	if databases == nil || len(databases) != 0 {
		t.Errorf("fresh ListDatabases = %#v, want a non-nil empty slice", databases)
	}
	backups, err := r.ListBackups(ctx, "db")
	if err != nil {
		t.Fatalf("list backups: %v", err)
	}
	if backups == nil || len(backups) != 0 {
		t.Errorf("fresh ListBackups = %#v, want a non-nil empty slice", backups)
	}
}

// TestNodeIDStampedOnEveryWrite proves owner injection: the caller cannot name
// a node, so the id in the row is the repository's by construction.
func TestNodeIDStampedOnEveryWrite(t *testing.T) {
	r, db, _ := newRepo(t)
	ctx := context.Background()

	srv := mustCreateServer(t, r, "mariadb")
	mustCreateDatabase(t, r, srv.ID, "appdb")
	dbRow, err := r.GetDatabase(ctx, srv.ID+":appdb")
	if err != nil {
		t.Fatalf("get database: %v", err)
	}
	mustCreateBackup(t, r, dbRow.ID, "nightly.sql")

	assertNodeID(t, db, "sp_database_servers", srv.ID)
	assertNodeID(t, db, "sp_databases", dbRow.ID)
	assertNodeID(t, db, "sp_database_backups", dbRow.ID+":nightly.sql")
}

// TestDeletesDoNotCascade proves the node schema's no-cascade rule: deleting a
// server leaves its schemas and their dumps, and deleting a schema leaves the
// retained dump. The service layer sequences the deletes; storage must not
// destroy a row the API can still name.
func TestDeletesDoNotCascade(t *testing.T) {
	r, _, _ := newRepo(t)
	ctx := context.Background()

	srv := mustCreateServer(t, r, "mariadb")
	dbRow := mustCreateDatabase(t, r, srv.ID, "appdb")
	backup := mustCreateBackup(t, r, dbRow.ID, "nightly.sql")

	if err := r.DeleteServer(ctx, srv.ID); err != nil {
		t.Fatalf("delete server: %v", err)
	}
	if _, err := r.GetDatabase(ctx, dbRow.ID); err != nil {
		t.Errorf("database gone after its server was deleted: %v", err)
	}
	if _, err := r.GetBackup(ctx, backup.ID); err != nil {
		t.Errorf("backup gone after its server was deleted: %v", err)
	}

	if err := r.DeleteDatabase(ctx, dbRow.ID); err != nil {
		t.Fatalf("delete database: %v", err)
	}
	if _, err := r.GetBackup(ctx, backup.ID); err != nil {
		t.Errorf("backup gone after its database was deleted: %v", err)
	}
}

// TestListRequiresParentID rejects a list with no parent instead of silently
// returning every child row of the node.
func TestListRequiresParentID(t *testing.T) {
	r, _, _ := newRepo(t)
	ctx := context.Background()

	if _, err := r.ListDatabases(ctx, "  "); err == nil {
		t.Error("ListDatabases with an empty server id succeeded, want an error")
	}
	if _, err := r.ListBackups(ctx, ""); err == nil {
		t.Error("ListBackups with an empty database id succeeded, want an error")
	}
}
