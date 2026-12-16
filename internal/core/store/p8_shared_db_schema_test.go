package store

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
)

// TestSharedDBCoordinationSchema pins the 0046/0047 tables the shared-DB fix
// depends on: audit_head (one row) and panel_locks.
func TestSharedDBCoordinationSchema(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "saopanel.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	for _, name := range []string{"audit_head", "panel_locks"} {
		var typ string
		if err := db.SQL().QueryRowContext(ctx,
			`SELECT type FROM sqlite_master WHERE type='table' AND name=?`, name).Scan(&typ); err != nil {
			t.Fatalf("table %s: %v", name, err)
		}
		if typ != "table" {
			t.Fatalf("%s type = %q, want table", name, typ)
		}
	}
	var heads int
	if err := db.SQL().QueryRowContext(ctx,
		`SELECT COUNT(1) FROM audit_head WHERE id = 1`).Scan(&heads); err != nil {
		t.Fatal(err)
	}
	if heads != 1 {
		t.Fatalf("audit_head rows = %d, want 1", heads)
	}
	var hash string
	if err := db.SQL().QueryRowContext(ctx,
		`SELECT hash FROM audit_head WHERE id = 1`).Scan(&hash); err != nil {
		t.Fatal(err)
	}
	if hash != "" {
		t.Fatalf("fresh audit_head hash = %q, want empty", hash)
	}
}

// TestAuditHeadBackfilledFromExistingChain is the upgrade path: a database
// stopped before 0046 already has audit rows. The migration must seed the head
// from the last committed row, or the first new event would start a second
// chain instead of continuing the old one.
func TestAuditHeadBackfilledFromExistingChain(t *testing.T) {
	path := filepath.Join(t.TempDir(), "saopanel.db")
	seedLegacyProviderDB(t, path)
	raw, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`INSERT INTO audit_logs
		(ts, actor, event, detail_json, prev_hash, hash)
		VALUES ('2026-12-07T00:00:00.000000000Z', 'admin', 'legacy.event', '{}', '', 'deadbeef')`); err != nil {
		raw.Close()
		t.Fatal(err)
	}
	raw.Close()

	db, err := Open(context.Background(), path)
	if err != nil {
		t.Fatalf("open after seeding: %v", err)
	}
	defer db.Close()
	var hash string
	if err := db.SQL().QueryRow(`SELECT hash FROM audit_head WHERE id = 1`).Scan(&hash); err != nil {
		t.Fatal(err)
	}
	if hash != "deadbeef" {
		t.Fatalf("audit_head = %q, want the last audit row hash", hash)
	}
}
