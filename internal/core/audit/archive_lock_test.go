package audit

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"saopanel/internal/core/panellock"
)

// TestArchiveLockedSkipsWhileAnotherPanelHolds is the P8-6 background-loop
// regression: two panels on one DB each own an archive loop, but only the
// panel_locks holder may archive/delete. A loser must not touch the rows or
// the archive directory.
func TestArchiveLockedSkipsWhileAnotherPanelHolds(t *testing.T) {
	db := openAuditDB(t)
	dir := t.TempDir()
	sink, err := NewSQLSink(SQLOptions{
		DB: db, ArchiveDir: dir, RetentionDays: 90, PanelID: "panel-a",
	})
	if err != nil {
		t.Fatal(err)
	}
	old := time.Now().UTC().AddDate(0, 0, -120).Format(tsLayout)
	if _, err := db.Exec(`INSERT INTO audit_logs (ts, actor, event, detail_json, prev_hash, hash)
		VALUES (?, 'admin', 'old.event', '{}', '', 'oldhash')`, old); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE audit_head SET hash = 'oldhash' WHERE id = 1`); err != nil {
		t.Fatal(err)
	}

	other, ok, err := panellock.TryAcquire(context.Background(), db,
		"audit_archive", "panel-b", time.Hour)
	if err != nil || !ok {
		t.Fatalf("other panel acquire = %v, %v", ok, err)
	}
	if sink.archiveLocked(context.Background()) {
		t.Fatal("loser reports it ran the archive")
	}
	if n := auditRows(t, db); n != 1 {
		t.Fatalf("loser archived/deleted the old row: rows = %d", n)
	}
	if files, _ := filepath.Glob(filepath.Join(dir, "*.jsonl.gz")); len(files) != 0 {
		t.Fatalf("loser wrote %v", files)
	}

	if err := other.Release(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !sink.archiveLocked(context.Background()) {
		t.Fatal("holder did not run the archive")
	}
	if n := auditRows(t, db); n != 0 {
		t.Fatalf("holder did not archive the old row: rows = %d", n)
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*.jsonl.gz"))
	if len(files) != 1 {
		t.Fatalf("archives = %v", files)
	}
}

func auditRows(t *testing.T, db *sql.DB) int {
	t.Helper()
	var n int
	if err := db.QueryRow(`SELECT COUNT(1) FROM audit_logs`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}
