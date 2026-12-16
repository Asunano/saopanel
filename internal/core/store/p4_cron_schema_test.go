package store

// P4c tests for migrations/node/0008_cron.sql: the agent-side scheduled tasks.
// P4c starts an empty node database (no panel rows are imported), so the
// fresh-install schema is the only schema that matters.
//
// The assertions pin what cronrepo and the scheduler depend on: the merged
// column set (P4 plan §3.5), resource_version as the only version counter, the
// two indexes (the due sweep and definition recency), the absence of foreign
// keys, and the defaults a raw INSERT gets.

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

// TestNodeP4CronTable checks the one table this migration creates, that a fresh
// node has no task rows, and that it declares no foreign keys: a run is a job,
// not a child row, and the panel database is another file with another owner.
func TestNodeP4CronTable(t *testing.T) {
	db := openNodeForTest(t)
	ctx := context.Background()

	assertNodeTable(t, ctx, db, "sp_cron_tasks")
	assertNoNodeForeignKeys(t, ctx, db, "sp_cron_tasks")
	p3AssertMigrationApplied(t, ctx, db, "0008_cron.sql")

	var rows int
	if err := db.SQL().QueryRowContext(ctx,
		`SELECT COUNT(1) FROM sp_cron_tasks`).Scan(&rows); err != nil {
		t.Fatalf("count cron tasks: %v", err)
	}
	if rows != 0 {
		t.Errorf("fresh node db has %d cron rows, want 0 (no panel import)", rows)
	}
	if col := p3Columns(t, ctx, db, "sp_cron_tasks")["id"]; col.pk != 1 || !col.notNull {
		t.Errorf("id = %+v, want TEXT PRIMARY KEY NOT NULL", col)
	}
}

// TestNodeP4CronColumns pins the merged column set and its defaults. The count
// check is deliberate: the node table is the panel's 0008/0010/0011/0012/0032
// plus node_id and resource_version, and a column nobody agreed on must not
// appear silently.
func TestNodeP4CronColumns(t *testing.T) {
	db := openNodeForTest(t)
	ctx := context.Background()
	cols := p3Columns(t, ctx, db, "sp_cron_tasks")

	required := map[string]string{
		"id": "TEXT", "node_id": "TEXT", "name": "TEXT", "expr": "TEXT",
		"command": "TEXT", "type": "TEXT", "params": "TEXT", "backend": "TEXT",
		"enabled": "INTEGER", "overlap": "TEXT", "catch_up": "INTEGER",
		"timeout_sec": "INTEGER", "next_run_at": "INTEGER", "last_run_at": "INTEGER",
		"last_status": "TEXT", "last_job_id": "TEXT", "last_boot_id": "TEXT",
		"run_as": "TEXT", "resource_version": "INTEGER", "created_at": "INTEGER",
		"updated_at": "INTEGER",
	}
	for name, typ := range required {
		col, ok := cols[name]
		if !ok {
			t.Errorf("sp_cron_tasks.%s missing", name)
			continue
		}
		if col.typ != typ {
			t.Errorf("sp_cron_tasks.%s type = %q, want %q", name, col.typ, typ)
		}
		if !col.notNull {
			t.Errorf("sp_cron_tasks.%s is nullable, want NOT NULL", name)
		}
	}
	if len(cols) != len(required) {
		t.Errorf("sp_cron_tasks has %d columns, want %d: %v",
			len(cols), len(required), p4CronColNames(cols))
	}

	wantDefaults := map[string]string{
		"name": "", "command": "", "type": "shell", "params": "{}",
		"backend": "internal", "enabled": "1", "overlap": "skip", "catch_up": "0",
		"timeout_sec": "300", "next_run_at": "0", "last_run_at": "0",
		"last_status": "", "last_job_id": "", "last_boot_id": "",
		"run_as": "saopanel", "resource_version": "1",
	}
	for name, dflt := range wantDefaults {
		if got := cols[name].dflt; got != dflt {
			t.Errorf("sp_cron_tasks.%s default = %q, want %q", name, got, dflt)
		}
	}
	// A created/updated time is never "0": omitting it must fail, not store a
	// lie about when the resource appeared.
	if cols["created_at"].dflt != "" || cols["updated_at"].dflt != "" {
		t.Errorf("created_at/updated_at have defaults %q/%q, want none",
			cols["created_at"].dflt, cols["updated_at"].dflt)
	}
}

func p4CronColNames(cols map[string]p3Column) []string {
	out := make([]string, 0, len(cols))
	for name := range cols {
		out = append(out, name)
	}
	return out
}

// TestNodeP4CronIndexes pins the two lookups: the due sweep (enabled internal
// tasks in fire order) and the tasks page's definition recency.
func TestNodeP4CronIndexes(t *testing.T) {
	db := openNodeForTest(t)
	ctx := context.Background()
	want := map[string]string{
		"idx_sp_cron_due":     "[node_id enabled backend next_run_at]",
		"idx_sp_cron_updated": "[node_id updated_at]",
	}
	for index, cols := range want {
		got := p3IndexColumns(t, ctx, db, index)
		if fmt.Sprint(got) != cols {
			t.Errorf("%s = %v, want %s", index, got, cols)
		}
	}
}

// TestNodeP4CronDefaults inserts the way a raw writer would and reads the
// defaults back: a fresh row is an enabled internal shell task that runs as the
// service user, has no next/run time and starts at version 1.
func TestNodeP4CronDefaults(t *testing.T) {
	db := openNodeForTest(t)
	ctx := context.Background()

	if _, err := db.SQL().ExecContext(ctx,
		`INSERT INTO sp_cron_tasks (id, node_id, expr, created_at, updated_at)
		 VALUES ('raw', 'n_test', '0 3 * * *', 1000, 1000)`); err != nil {
		t.Fatalf("insert minimal cron task: %v", err)
	}
	var (
		name, command, typ, params, backend, overlap string
		lastStatus, lastJob, lastBoot, runAs         string
		enabled, catchUp, timeout                    int
		next, last, rv, created, updated             int64
	)
	if err := db.SQL().QueryRowContext(ctx, `SELECT name, command, type, params,
			backend, enabled, overlap, catch_up, timeout_sec, next_run_at,
			last_run_at, last_status, last_job_id, last_boot_id, run_as,
			resource_version, created_at, updated_at
		FROM sp_cron_tasks WHERE id = 'raw'`).Scan(
		&name, &command, &typ, &params, &backend, &enabled, &overlap, &catchUp,
		&timeout, &next, &last, &lastStatus, &lastJob, &lastBoot, &runAs,
		&rv, &created, &updated); err != nil {
		t.Fatalf("read minimal cron defaults: %v", err)
	}
	if name != "" || command != "" || typ != "shell" || params != "{}" {
		t.Errorf("defaults name=%q command=%q type=%q params=%q, want ''/''/shell/{}",
			name, command, typ, params)
	}
	if backend != "internal" || enabled != 1 || overlap != "skip" || catchUp != 0 {
		t.Errorf("defaults backend=%q enabled=%d overlap=%q catch_up=%d, want internal/1/skip/0",
			backend, enabled, overlap, catchUp)
	}
	if timeout != 300 {
		t.Errorf("timeout_sec default = %d, want 300", timeout)
	}
	if next != 0 || last != 0 || lastStatus != "" || lastJob != "" || lastBoot != "" {
		t.Errorf("run columns defaults next=%d last=%d status=%q job=%q boot=%q, want zeros",
			next, last, lastStatus, lastJob, lastBoot)
	}
	if runAs != "saopanel" || rv != 1 {
		t.Errorf("run_as/rv defaults = %q/%d, want saopanel/1", runAs, rv)
	}
	if created != 1000 || updated != 1000 {
		t.Errorf("created/updated = %d/%d, want the supplied 1000", created, updated)
	}

	_, err := db.SQL().ExecContext(ctx,
		`INSERT INTO sp_cron_tasks (id, node_id, expr) VALUES ('no_time', 'n_test', '@daily')`)
	if err == nil {
		t.Fatal("insert without created_at succeeded, want a NOT NULL failure")
	}
	if !strings.Contains(err.Error(), "NOT NULL") {
		t.Errorf("insert without created_at: %v, want a NOT NULL constraint error", err)
	}
}

// TestNodeP4CronMigrationIsIdempotent reopens the file: the migration must be
// recorded once and the row must survive. A replay would fail on the CREATE
// TABLE IF NOT EXISTS (harmlessly) but the schema_migrations row is what the
// store actually checks.
func TestNodeP4CronMigrationIsIdempotent(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "node.db")

	first, err := OpenNode(ctx, path)
	if err != nil {
		t.Fatalf("open node: %v", err)
	}
	if _, err := first.SQL().ExecContext(ctx,
		`INSERT INTO sp_cron_tasks (id, node_id, expr, created_at, updated_at)
		 VALUES ('nightly', 'n_test', '0 3 * * *', 1000, 1000)`); err != nil {
		t.Fatalf("insert cron task: %v", err)
	}
	if err := first.Close(); err != nil {
		t.Fatalf("close node: %v", err)
	}

	second, err := OpenNode(ctx, path)
	if err != nil {
		t.Fatalf("reopen node: %v", err)
	}
	defer second.Close()
	p3AssertMigrationApplied(t, ctx, second, "0008_cron.sql")

	var (
		expr string
		rv   int
	)
	if err := second.SQL().QueryRowContext(ctx,
		`SELECT expr, resource_version FROM sp_cron_tasks WHERE id = 'nightly'`).
		Scan(&expr, &rv); err != nil {
		t.Fatalf("read cron task after reopen: %v", err)
	}
	if expr != "0 3 * * *" || rv != 1 {
		t.Errorf("after reopen expr/rv = %q/%d, want 0 3 * * */1", expr, rv)
	}
}
