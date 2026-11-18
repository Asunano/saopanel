package store

import (
	"context"
	"path/filepath"
	"testing"

	"saopanel/migrations"
)

func TestOpenAppliesMigrationsIdempotently(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "saopanel.db")

	db, err := Open(ctx, path)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	assertSchemaVersion(t, db, "0001")
	if err := db.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	// Reopening must not re-apply 0001 or fail.
	db2, err := Open(ctx, path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer db2.Close()
	assertSchemaVersion(t, db2, "0001")

	var n int
	if err := db2.SQL().QueryRow(`SELECT COUNT(1) FROM schema_migrations`).Scan(&n); err != nil {
		t.Fatalf("count migrations: %v", err)
	}
	names, err := migrations.List()
	if err != nil {
		t.Fatal(err)
	}
	if n != len(names) {
		t.Fatalf("applied migrations = %d, want %d", n, len(names))
	}
}

func TestOpenSetsWAL(t *testing.T) {
	db, err := Open(context.Background(), filepath.Join(t.TempDir(), "saopanel.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer db.Close()

	var mode string
	if err := db.SQL().QueryRow(`PRAGMA journal_mode`).Scan(&mode); err != nil {
		t.Fatalf("journal_mode: %v", err)
	}
	if mode != "wal" {
		t.Fatalf("journal_mode = %q, want wal", mode)
	}
}

func assertSchemaVersion(t *testing.T, db *DB, want string) {
	t.Helper()
	var got string
	if err := db.SQL().QueryRow(
		`SELECT value FROM schema_meta WHERE key = 'schema_version'`).Scan(&got); err != nil {
		t.Fatalf("schema_version: %v", err)
	}
	if got != want {
		t.Fatalf("schema_version = %q, want %q", got, want)
	}
}
