package store

import (
	"context"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"saopanel/migrations"
)

// TestOpenSerializesConcurrentFirstBoot is the P8-6 bootstrap regression: two
// panels on one empty DB must both open, and the schema must contain exactly
// one row per migration. Without <db>.migrate.lock the loser exits on
// "UNIQUE constraint failed: schema_migrations.version", "database is locked"
// or DDL against a half-visible schema.
//
// The goroutines use separate sql.DB handles (Open opens its own), and flock
// is per open file description, so this excludes the same way two processes
// do. Four racers make the window wider than two.
func TestOpenSerializesConcurrentFirstBoot(t *testing.T) {
	path := filepath.Join(t.TempDir(), "saopanel.db")

	const racers = 4
	start := make(chan struct{})
	errs := make(chan error, racers)
	var wg sync.WaitGroup
	for i := 0; i < racers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			errs <- openRacer(i, path)
		}(i)
	}
	close(start)
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}

	db, err := Open(context.Background(), path)
	if err != nil {
		t.Fatalf("reopen after race: %v", err)
	}
	defer db.Close()
	names, err := migrations.List()
	if err != nil {
		t.Fatal(err)
	}
	var applied int
	if err := db.SQL().QueryRow(`SELECT COUNT(1) FROM schema_migrations`).Scan(&applied); err != nil {
		t.Fatalf("count schema_migrations: %v", err)
	}
	if applied != len(names) {
		t.Fatalf("schema_migrations rows = %d, want %d (duplicate or missing migration)", applied, len(names))
	}
	var dupes int
	if err := db.SQL().QueryRow(
		`SELECT COUNT(1) FROM (SELECT version FROM schema_migrations GROUP BY version HAVING COUNT(1) > 1)`).
		Scan(&dupes); err != nil {
		t.Fatalf("count duplicate versions: %v", err)
	}
	if dupes != 0 {
		t.Fatalf("duplicate schema_migrations rows: %d", dupes)
	}
}

// openRacer is one full Open on the shared empty DB. It also checks the pragma
// that the loser used to trip over while the winner was still creating the
// schema.
func openRacer(i int, path string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	db, err := Open(ctx, path)
	if err != nil {
		return fmt.Errorf("racer %d: open: %w", i, err)
	}
	defer db.Close()
	var mode string
	if err := db.SQL().QueryRow(`PRAGMA journal_mode`).Scan(&mode); err != nil {
		return fmt.Errorf("racer %d: journal_mode: %w", i, err)
	}
	if mode != "wal" {
		return fmt.Errorf("racer %d: journal_mode = %q, want wal", i, mode)
	}
	return nil
}

func TestMigrateLockFileIsReusable(t *testing.T) {
	path := filepath.Join(t.TempDir(), "saopanel.db")
	db, err := Open(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	db.Close()
	// flock leaves the lock file behind; the O_EXCL fallback removes it. Both
	// are fine as long as a second open is not blocked by a stale file.
	db2, err := Open(context.Background(), path)
	if err != nil {
		t.Fatalf("reopen with an existing lock file: %v", err)
	}
	db2.Close()
}
