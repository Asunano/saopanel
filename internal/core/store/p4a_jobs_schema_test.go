package store

// P4a tests for migrations/node/0006_jobs.sql: the agent-side queue, its
// attempts and its logs. P4a starts an empty node database (no panel rows are
// imported), so the fresh-install schema is the only schema that matters.
//
// The assertions pin what the repository and the queue query depend on: the
// column shapes, the primary keys (children are WITHOUT ROWID), the four
// indexes, the absence of foreign keys, and the defaults a raw INSERT gets.

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

func TestNodeP4aJobsTables(t *testing.T) {
	db := openNodeForTest(t)
	ctx := context.Background()
	for _, name := range []string{"jobs", "job_attempts", "job_logs"} {
		assertNodeTable(t, ctx, db, name)
		assertNoNodeForeignKeys(t, ctx, db, name)
	}
	p3AssertMigrationApplied(t, ctx, db, "0006_jobs.sql")
}

func TestNodeP4aJobsPrimaryKeys(t *testing.T) {
	db := openNodeForTest(t)
	ctx := context.Background()

	jobs := p3Columns(t, ctx, db, "jobs")
	if jobs["id"].pk != 1 || jobs["id"].typ != "TEXT" {
		t.Errorf("jobs.id = %+v, want TEXT PRIMARY KEY", jobs["id"])
	}
	attempts := p3Columns(t, ctx, db, "job_attempts")
	if attempts["job_id"].pk != 1 || attempts["attempt"].pk != 2 {
		t.Errorf("job_attempts PK = %d/%d, want job_id=1 attempt=2",
			attempts["job_id"].pk, attempts["attempt"].pk)
	}
	logs := p3Columns(t, ctx, db, "job_logs")
	if logs["job_id"].pk != 1 || logs["seq"].pk != 2 {
		t.Errorf("job_logs PK = %d/%d, want job_id=1 seq=2",
			logs["job_id"].pk, logs["seq"].pk)
	}
	for _, name := range []string{"job_attempts", "job_logs"} {
		assertP4aWithoutRowID(t, ctx, db, name)
	}
}

func assertP4aWithoutRowID(t *testing.T, ctx context.Context, db *DB, table string) {
	t.Helper()
	var sqlText string
	if err := db.SQL().QueryRowContext(ctx,
		`SELECT COALESCE(sql, '') FROM sqlite_master WHERE type = 'table' AND name = ?`,
		table).Scan(&sqlText); err != nil {
		t.Fatalf("read schema of %s: %v", table, err)
	}
	if !strings.Contains(strings.ToUpper(sqlText), "WITHOUT ROWID") {
		t.Errorf("%s is not WITHOUT ROWID: %q", table, sqlText)
	}
}

func TestNodeP4aJobsColumns(t *testing.T) {
	db := openNodeForTest(t)
	ctx := context.Background()
	jobs := p3Columns(t, ctx, db, "jobs")

	required := map[string]string{
		"id": "TEXT", "node_id": "TEXT", "kind": "TEXT", "target": "TEXT",
		"dest": "TEXT", "status": "TEXT", "priority": "INTEGER",
		"idempotency_key": "TEXT", "attempt": "INTEGER", "progress": "INTEGER",
		"message": "TEXT", "cancel_requested": "INTEGER", "spec_json": "TEXT",
		"result_json": "TEXT", "runtime_max": "INTEGER", "log_bytes": "INTEGER",
		"log_truncated": "INTEGER", "first_seq": "INTEGER", "created_at": "INTEGER",
		"started_at": "INTEGER", "finished_at": "INTEGER",
	}
	for name, typ := range required {
		col, ok := jobs[name]
		if !ok {
			t.Errorf("jobs.%s missing", name)
			continue
		}
		if col.typ != typ {
			t.Errorf("jobs.%s type = %q, want %q", name, col.typ, typ)
		}
		if !col.notNull {
			t.Errorf("jobs.%s is nullable, want NOT NULL", name)
		}
	}
	if jobs["exit_code"].notNull {
		t.Errorf("jobs.exit_code is NOT NULL, want nullable (never exited)")
	}
	if jobs["spec_json"].dflt != "{}" {
		t.Errorf("jobs.spec_json default = %q, want {}", jobs["spec_json"].dflt)
	}
	if jobs["started_at"].dflt != "0" || jobs["finished_at"].dflt != "0" {
		t.Errorf("started_at/finished_at defaults = %q/%q, want 0",
			jobs["started_at"].dflt, jobs["finished_at"].dflt)
	}
}

func TestNodeP4aJobChildColumns(t *testing.T) {
	db := openNodeForTest(t)
	ctx := context.Background()
	attempts := p3Columns(t, ctx, db, "job_attempts")
	for _, name := range []string{
		"job_id", "attempt", "status", "message", "started_at", "finished_at",
	} {
		if !attempts[name].notNull {
			t.Errorf("job_attempts.%s is nullable, want NOT NULL", name)
		}
	}
	if attempts["exit_code"].notNull {
		t.Errorf("job_attempts.exit_code is NOT NULL, want nullable")
	}

	logs := p3Columns(t, ctx, db, "job_logs")
	for _, name := range []string{"job_id", "seq", "ts", "level", "stream", "line"} {
		if !logs[name].notNull {
			t.Errorf("job_logs.%s is nullable, want NOT NULL", name)
		}
	}
	if logs["level"].dflt != "info" || logs["stream"].dflt != "stdout" {
		t.Errorf("job_logs defaults = %q/%q, want info/stdout",
			logs["level"].dflt, logs["stream"].dflt)
	}
}

func TestNodeP4aJobsIndexes(t *testing.T) {
	db := openNodeForTest(t)
	ctx := context.Background()
	want := map[string]string{
		"idx_jobs_queue":  "[status priority created_at]",
		"idx_jobs_recent": "[created_at]",
		"idx_jobs_idem":   "[idempotency_key created_at]",
		"idx_jobs_node":   "[node_id created_at]",
	}
	for index, cols := range want {
		got := p3IndexColumns(t, ctx, db, index)
		if fmt.Sprint(got) != cols {
			t.Errorf("%s = %v, want %s", index, got, cols)
		}
	}
}

func TestNodeP4aJobsDefaults(t *testing.T) {
	db := openNodeForTest(t)
	ctx := context.Background()
	if _, err := db.SQL().ExecContext(ctx,
		`INSERT INTO jobs (id, node_id, kind, status, created_at)
		 VALUES ('raw', 'n_test', 'probe', 'queued', 1000)`); err != nil {
		t.Fatalf("insert minimal job: %v", err)
	}
	var (
		spec, result              string
		attempt, priority         int
		progress, logBytes        int64
		firstSeq, truncated       int64
		cancel, started, finished int64
	)
	if err := db.SQL().QueryRowContext(ctx, `SELECT spec_json, result_json, attempt,
			priority, progress, log_bytes, first_seq, log_truncated, cancel_requested,
			started_at, finished_at
		FROM jobs WHERE id = 'raw'`).Scan(&spec, &result, &attempt, &priority, &progress,
		&logBytes, &firstSeq, &truncated, &cancel, &started, &finished); err != nil {
		t.Fatalf("read minimal job defaults: %v", err)
	}
	if spec != "{}" || result != "" || attempt != 0 || priority != 1 {
		t.Errorf("defaults spec=%q result=%q attempt=%d priority=%d, want {}/''/0/1",
			spec, result, attempt, priority)
	}
	if progress != 0 || logBytes != 0 || firstSeq != 0 || truncated != 0 || cancel != 0 {
		t.Errorf("counters progress=%d bytes=%d first=%d truncated=%d cancel=%d, want zeros",
			progress, logBytes, firstSeq, truncated, cancel)
	}
	if started != 0 || finished != 0 {
		t.Errorf("timestamps started=%d finished=%d, want 0", started, finished)
	}
}

func TestNodeP4aJobsMigrationIsIdempotent(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "node.db")

	first, err := OpenNode(ctx, path)
	if err != nil {
		t.Fatalf("open node: %v", err)
	}
	if _, err := first.SQL().ExecContext(ctx,
		`INSERT INTO jobs (id, node_id, kind, status, created_at)
		 VALUES ('j1', 'n_test', 'probe', 'queued', 1000)`); err != nil {
		t.Fatalf("insert job: %v", err)
	}
	if err := first.Close(); err != nil {
		t.Fatalf("close node: %v", err)
	}

	second, err := OpenNode(ctx, path)
	if err != nil {
		t.Fatalf("reopen node: %v", err)
	}
	defer second.Close()
	p3AssertMigrationApplied(t, ctx, second, "0006_jobs.sql")
	var kind string
	if err := second.SQL().QueryRowContext(ctx,
		`SELECT kind FROM jobs WHERE id = 'j1'`).Scan(&kind); err != nil {
		t.Fatalf("read job after reopen: %v", err)
	}
	if kind != "probe" {
		t.Errorf("kind after reopen = %q, want probe", kind)
	}
}
