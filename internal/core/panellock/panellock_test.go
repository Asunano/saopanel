package panellock

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

func testDB(t *testing.T) *sql.DB {
	t.Helper()
	path := filepath.Join(t.TempDir(), "panel.db")
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path)+
		"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := db.Exec(`CREATE TABLE panel_locks (
		name TEXT PRIMARY KEY, holder TEXT NOT NULL, expires_at INTEGER NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	return db
}

func TestTryAcquireIsExclusiveAndReleaseAllowsNext(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	a, ok, err := TryAcquire(ctx, db, "audit_archive", "panel-a", time.Minute)
	if err != nil || !ok {
		t.Fatalf("A acquire = %v, %v", ok, err)
	}
	b, ok, err := TryAcquire(ctx, db, "audit_archive", "panel-b", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if ok || b != nil {
		t.Fatal("B acquired a lock A holds")
	}
	if err := a.Release(ctx); err != nil {
		t.Fatal(err)
	}
	if err := a.Release(ctx); err != nil {
		t.Fatalf("second release: %v", err)
	}
	b, ok, err = TryAcquire(ctx, db, "audit_archive", "panel-b", time.Minute)
	if err != nil || !ok {
		t.Fatalf("B acquire after release = %v, %v", ok, err)
	}
	if err := b.Release(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestExpiredLockIsTakenOver(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	a, ok, err := TryAcquire(ctx, db, "snapshot_purge", "panel-a", time.Hour)
	if err != nil || !ok {
		t.Fatalf("A acquire = %v, %v", ok, err)
	}
	defer a.Release(ctx)
	if _, err := db.Exec(`UPDATE panel_locks SET expires_at = ? WHERE name = ?`,
		time.Now().Add(-time.Minute).Unix(), "snapshot_purge"); err != nil {
		t.Fatal(err)
	}
	b, ok, err := TryAcquire(ctx, db, "snapshot_purge", "panel-b", time.Hour)
	if err != nil || !ok {
		t.Fatalf("B takeover = %v, %v", ok, err)
	}
	if err := b.Release(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestReleaseAfterTakeoverKeepsTheNewHolder(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	a, ok, err := TryAcquire(ctx, db, "audit_archive", "panel-a", time.Hour)
	if err != nil || !ok {
		t.Fatalf("A acquire = %v, %v", ok, err)
	}
	if _, err := db.Exec(`UPDATE panel_locks SET holder = 'panel-b', expires_at = ?
		WHERE name = 'audit_archive'`, time.Now().Add(time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}
	if err := a.Release(ctx); err != nil {
		t.Fatal(err)
	}
	var holder string
	if err := db.QueryRow(`SELECT holder FROM panel_locks WHERE name = 'audit_archive'`).Scan(&holder); err != nil {
		t.Fatal(err)
	}
	if holder != "panel-b" {
		t.Fatalf("holder = %q after stale release, want panel-b", holder)
	}
}

func TestHolderIsUniquePerCall(t *testing.T) {
	a, b := Holder("panel-a"), Holder("panel-a")
	if a == b {
		t.Fatalf("holder names collide: %q", a)
	}
}
