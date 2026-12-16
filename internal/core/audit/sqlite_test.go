package audit

import (
	"compress/gzip"
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

func openAuditDB(t *testing.T) *sql.DB {
	t.Helper()
	return openAuditDBFile(t, filepath.Join(t.TempDir(), "audit.db"))
}

// openAuditDBFile opens one handle on path and creates the minimum schema the
// sink needs. Calling it twice gives two independent handles (two panels) on
// the same file, with the busy timeout and WAL the real store uses.
func openAuditDBFile(t *testing.T, path string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path)+
		"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	for _, stmt := range []string{
		`CREATE TABLE IF NOT EXISTS audit_logs (
			id INTEGER PRIMARY KEY AUTOINCREMENT, ts TEXT NOT NULL,
			actor TEXT NOT NULL DEFAULT '', event TEXT NOT NULL,
			target TEXT NOT NULL DEFAULT '', detail_json TEXT NOT NULL DEFAULT '{}',
			prev_hash TEXT NOT NULL DEFAULT '', hash TEXT NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS audit_head (
			id INTEGER PRIMARY KEY CHECK (id = 1),
			hash TEXT NOT NULL, updated_at TEXT NOT NULL)`,
		`INSERT INTO audit_head (id, hash, updated_at)
			SELECT 1, '', '' WHERE NOT EXISTS (SELECT 1 FROM audit_head WHERE id = 1)`,
		`CREATE TABLE IF NOT EXISTS panel_locks (
			name TEXT PRIMARY KEY, holder TEXT NOT NULL, expires_at INTEGER NOT NULL)`,
	} {
		if _, err := db.Exec(stmt); err != nil {
			db.Close()
			t.Fatal(err)
		}
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func TestSinkWritesHashChainAndRedacts(t *testing.T) {
	db := openAuditDB(t)
	defer db.Close()
	sink, err := NewSQLSink(SQLOptions{DB: db})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sink.Start(ctx)
	sink.Emit(ctx, Event{Event: "test.one", Actor: "admin", Extra: map[string]any{"password": "secret"}})
	sink.Emit(ctx, Event{Event: "test.two", Actor: "admin"})
	sink.Close()

	page, err := sink.QueryPage(context.Background(), Query{Page: 1, Size: 10})
	if err != nil {
		t.Fatal(err)
	}
	if page.Total != 2 || len(page.Items) != 2 {
		t.Fatalf("page = %+v", page)
	}
	first, second := page.Items[0], page.Items[1]
	if second.PrevHash != "" || first.PrevHash != second.Hash {
		t.Fatalf("chain link mismatch: %+v %+v", first, second)
	}
	if chainHash(first.PrevHash, Event{
		TS: mustParse(first.TS), Event: "test.two", Actor: "admin",
	}, "{}") != first.Hash {
		t.Fatal("recomputed hash does not match")
	}
	var detail map[string]any
	if err := json.Unmarshal(second.Detail, &detail); err != nil {
		t.Fatal(err)
	}
	if detail["password"] != "***" {
		t.Fatalf("secret was not redacted: %v", detail)
	}
}

func mustParse(v string) time.Time {
	t, _ := time.Parse(tsLayout, v)
	return t
}

func TestArchiveWritesBeforeDelete(t *testing.T) {
	db := openAuditDB(t)
	defer db.Close()
	dir := t.TempDir()
	sink, err := NewSQLSink(SQLOptions{DB: db, ArchiveDir: dir, RetentionDays: 90})
	if err != nil {
		t.Fatal(err)
	}
	old := time.Now().UTC().AddDate(0, 0, -120)
	for i := 0; i < 3; i++ {
		sink.Emit(context.Background(), Event{TS: old.Add(time.Duration(i) * time.Second), Event: "old.event"})
	}
	// The writer is not started; Emit buffered the events. Flush through a
	// short-lived start/close cycle.
	ctx, cancel := context.WithCancel(context.Background())
	sink.Start(ctx)
	sink.Close()
	cancel()
	var before int
	if err := db.QueryRow(`SELECT COUNT(1) FROM audit_logs`).Scan(&before); err != nil {
		t.Fatal(err)
	}
	t.Logf("rows before archive = %d", before)

	report, err := sink.Archive(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("archive report = %+v", report)
	if report.Rows != 3 {
		t.Fatalf("report = %+v", report)
	}
	var n int
	if err := db.QueryRow(`SELECT COUNT(1) FROM audit_logs`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("rows left = %d", n)
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*.jsonl.gz"))
	if len(files) != 1 {
		t.Fatalf("archives = %v", files)
	}
	if n := archiveLines(t, files[0]); n != 3 {
		t.Fatalf("archive lines = %d", n)
	}
}

func archiveLines(t *testing.T, path string) int {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()
	lines := 0
	dec := json.NewDecoder(zr)
	for dec.More() {
		var row Row
		if err := dec.Decode(&row); err != nil {
			t.Fatal(err)
		}
		lines++
	}
	return lines
}
