package store

// P4b tests for migrations/node/0007_appstore.sql: the node's installed-app
// ledger. P4b starts an empty node database (no panel rows are imported), so the
// fresh-install schema is the only schema that matters.
//
// The assertions pin what appstorerepo and the API mapping depend on: the
// column shapes (resource_version is a separate counter from the application
// version), the two indexes, the absence of foreign keys, and the defaults a
// raw INSERT gets.

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

// TestNodeP4bAppstoreTable checks the table exists, is empty on a fresh install
// and declares no foreign keys: nothing in this database is a parent of an app
// row, and the panel database is another file with another owner.
func TestNodeP4bAppstoreTable(t *testing.T) {
	db := openNodeForTest(t)
	ctx := context.Background()

	assertNodeTable(t, ctx, db, "sp_appstore_installed")
	assertNoNodeForeignKeys(t, ctx, db, "sp_appstore_installed")
	p3AssertMigrationApplied(t, ctx, db, "0007_appstore.sql")

	var rows int
	if err := db.SQL().QueryRowContext(ctx,
		`SELECT COUNT(1) FROM sp_appstore_installed`).Scan(&rows); err != nil {
		t.Fatalf("count apps: %v", err)
	}
	if rows != 0 {
		t.Errorf("fresh node db has %d app rows, want 0 (no panel import)", rows)
	}
}

// TestNodeP4bAppstoreColumns pins every column and its type. The count check is
// deliberate: the node table is "panel 0006 plus node_id and resource_version",
// and a column that nobody agreed on must not appear silently.
func TestNodeP4bAppstoreColumns(t *testing.T) {
	db := openNodeForTest(t)
	ctx := context.Background()
	cols := p3Columns(t, ctx, db, "sp_appstore_installed")

	required := map[string]string{
		"id": "TEXT", "node_id": "TEXT", "version": "TEXT",
		"resource_version": "INTEGER", "build": "TEXT", "version_dir": "TEXT",
		"state": "TEXT", "unit": "TEXT", "caps_json": "TEXT", "message": "TEXT",
		"updated_at": "INTEGER",
	}
	for name, typ := range required {
		col, ok := cols[name]
		if !ok {
			t.Errorf("sp_appstore_installed.%s missing", name)
			continue
		}
		if col.typ != typ {
			t.Errorf("sp_appstore_installed.%s type = %q, want %q", name, col.typ, typ)
		}
		if !col.notNull {
			t.Errorf("sp_appstore_installed.%s is nullable, want NOT NULL", name)
		}
	}
	if len(cols) != len(required) {
		t.Errorf("sp_appstore_installed has %d columns, want %d: %v",
			len(cols), len(required), colNames(cols))
	}
	if cols["id"].pk != 1 {
		t.Errorf("id pk = %d, want 1 (the only key)", cols["id"].pk)
	}
	if cols["resource_version"].dflt != "1" {
		t.Errorf("resource_version default = %q, want 1 (a fresh row starts at 1)",
			cols["resource_version"].dflt)
	}
	if cols["unit"].dflt != "" || cols["message"].dflt != "" {
		t.Errorf("unit/message defaults = %q/%q, want empty",
			cols["unit"].dflt, cols["message"].dflt)
	}
	if cols["caps_json"].dflt != "[]" {
		t.Errorf("caps_json default = %q, want []", cols["caps_json"].dflt)
	}
}

func colNames(cols map[string]p3Column) []string {
	out := make([]string, 0, len(cols))
	for name := range cols {
		out = append(out, name)
	}
	return out
}

// TestNodeP4bAppstoreIndexes pins the two lookups: the boot pass scanning the
// non-terminal states, and the ownership check.
func TestNodeP4bAppstoreIndexes(t *testing.T) {
	db := openNodeForTest(t)
	ctx := context.Background()
	want := map[string]string{
		"idx_sp_appstore_state": "[state]",
		"idx_sp_appstore_node":  "[node_id]",
	}
	for index, cols := range want {
		got := p3IndexColumns(t, ctx, db, index)
		if fmt.Sprint(got) != cols {
			t.Errorf("%s = %v, want %s", index, got, cols)
		}
	}
}

// TestNodeP4bAppstoreDefaults inserts the way a raw writer would and reads the
// defaults back: resource_version 1, an empty unit/message and a JSON '[]' for
// caps. updated_at has no default on purpose — the time a row last changed is
// never "0" — so omitting it must fail rather than store a lie.
func TestNodeP4bAppstoreDefaults(t *testing.T) {
	db := openNodeForTest(t)
	ctx := context.Background()

	if _, err := db.SQL().ExecContext(ctx,
		`INSERT INTO sp_appstore_installed
			(id, node_id, version, build, version_dir, state, updated_at)
		 VALUES ('raw', 'n_test', '1.0.0', '1', '/opt/apps/raw/1.0.0', 'stopped', 1000)`); err != nil {
		t.Fatalf("insert minimal app row: %v", err)
	}
	var (
		rv              int
		unit, caps, msg string
		version, state  string
	)
	if err := db.SQL().QueryRowContext(ctx,
		`SELECT version, resource_version, state, unit, caps_json, message
		 FROM sp_appstore_installed WHERE id = 'raw'`).Scan(
		&version, &rv, &state, &unit, &caps, &msg); err != nil {
		t.Fatalf("read app defaults: %v", err)
	}
	if rv != 1 {
		t.Errorf("resource_version default = %d, want 1", rv)
	}
	if unit != "" || msg != "" {
		t.Errorf("unit/message defaults = %q/%q, want empty", unit, msg)
	}
	if caps != "[]" {
		t.Errorf("caps_json default = %q, want []", caps)
	}
	if version != "1.0.0" || state != "stopped" {
		t.Errorf("version/state = %q/%q, want 1.0.0/stopped", version, state)
	}

	_, err := db.SQL().ExecContext(ctx,
		`INSERT INTO sp_appstore_installed
			(id, node_id, version, build, version_dir, state)
		 VALUES ('no_time', 'n_test', '1.0.0', '1', '/opt/apps/no_time/1.0.0', 'stopped')`)
	if err == nil {
		t.Fatal("insert without updated_at succeeded, want a NOT NULL failure")
	}
	if !strings.Contains(err.Error(), "NOT NULL") {
		t.Errorf("insert without updated_at: %v, want a NOT NULL constraint error", err)
	}
}

// TestNodeP4bAppstoreMigrationIsIdempotent reopens the file: the migration must
// be recorded once and the row must survive. A replay would fail on the
// CREATE TABLE IF NOT EXISTS (harmlessly) but the schema_migrations row is what
// the store actually checks.
func TestNodeP4bAppstoreMigrationIsIdempotent(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "node.db")

	first, err := OpenNode(ctx, path)
	if err != nil {
		t.Fatalf("open node: %v", err)
	}
	if _, err := first.SQL().ExecContext(ctx,
		`INSERT INTO sp_appstore_installed
			(id, node_id, version, build, version_dir, state, updated_at)
		 VALUES ('nginx', 'n_test', '1.27.0', '1', '/opt/apps/nginx/1.27.0', 'running', 1000)`); err != nil {
		t.Fatalf("insert app: %v", err)
	}
	if err := first.Close(); err != nil {
		t.Fatalf("close node: %v", err)
	}

	second, err := OpenNode(ctx, path)
	if err != nil {
		t.Fatalf("reopen node: %v", err)
	}
	defer second.Close()
	p3AssertMigrationApplied(t, ctx, second, "0007_appstore.sql")

	var (
		version string
		rv      int
	)
	if err := second.SQL().QueryRowContext(ctx,
		`SELECT version, resource_version FROM sp_appstore_installed WHERE id = 'nginx'`).
		Scan(&version, &rv); err != nil {
		t.Fatalf("read app after reopen: %v", err)
	}
	if version != "1.27.0" || rv != 1 {
		t.Errorf("after reopen version/rv = %q/%d, want 1.27.0/1", version, rv)
	}
}
