package store

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"saopanel/migrations"
)

// These tests pin the panel-side node identity schema landed by
// 0041_nodes.sql: the five tables exist, panel_settings is a singleton, nodes
// carries the credential columns, the partial unique index is partial (legacy
// rows carry ''), and nothing got an FK across tables/databases.
//
// Each test runs against a real Open (empty dev database) rather than a
// fixture: P1 explicitly does not migrate old data, so the fresh-install path
// is the only path that matters.

// openP1NodesDB opens an empty panel database that the schema assertions run
// against and closes it when the test ends.
func openP1NodesDB(t *testing.T) *DB {
	t.Helper()
	db, err := Open(context.Background(), filepath.Join(t.TempDir(), "panel.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func TestP1NodesSchemaTables(t *testing.T) {
	ctx := context.Background()
	db := openP1NodesDB(t)

	for _, name := range []string{
		"nodes", "node_enrollments", "node_credentials",
		"panel_client_keys", "panel_settings",
	} {
		var typ string
		err := db.SQL().QueryRowContext(ctx,
			`SELECT type FROM sqlite_master WHERE type='table' AND name=?`, name).Scan(&typ)
		if err != nil {
			t.Fatalf("table %s missing: %v", name, err)
		}
		if typ != "table" {
			t.Fatalf("%s type = %q, want table", name, typ)
		}
	}
}

func TestP1NodesSchemaPanelSettingsSingleton(t *testing.T) {
	ctx := context.Background()
	db := openP1NodesDB(t)

	var n int
	if err := db.SQL().QueryRowContext(ctx,
		`SELECT COUNT(1) FROM panel_settings`).Scan(&n); err != nil {
		t.Fatalf("count panel_settings: %v", err)
	}
	if n != 1 {
		t.Fatalf("panel_settings rows = %d, want 1", n)
	}
	var id int
	var home string
	if err := db.SQL().QueryRowContext(ctx,
		`SELECT id, home_node_id FROM panel_settings`).Scan(&id, &home); err != nil {
		t.Fatalf("read panel_settings: %v", err)
	}
	if id != 1 {
		t.Fatalf("panel_settings.id = %d, want 1", id)
	}
	if home != "" {
		t.Fatalf("panel_settings.home_node_id = %q, want empty", home)
	}

	// The CHECK on id must reject a second settings row, not just be
	// documented in a comment.
	if _, err := db.SQL().ExecContext(ctx,
		`INSERT INTO panel_settings (id, updated_at) VALUES (2, '2026-01-01T00:00:00Z')`); err == nil {
		t.Fatal("insert of panel_settings.id=2 succeeded, want CHECK constraint failure")
	}
}

func TestP1NodesSchemaNodeColumns(t *testing.T) {
	ctx := context.Background()
	db := openP1NodesDB(t)

	cols := p1NodeColumns(t, ctx, db)
	for _, want := range []string{
		"node_id", "name", "hostname", "status", "mode", "transport",
		"os", "arch", "agent_version", "protocol_version",
		"credential_hash", "credential_prefix", "credential_epoch",
		"credential_issued_at", "enrolled_at", "last_seen", "last_seen_ip",
		"revoked_at", "labels_json", "created_at", "updated_at",
	} {
		if _, ok := cols[want]; !ok {
			t.Errorf("nodes.%s missing", want)
		}
	}
	// Every timestamp is TEXT; a stray INTEGER column would silently break the
	// RFC3339 comparison order the handlers rely on.
	for _, name := range []string{
		"credential_issued_at", "enrolled_at", "last_seen",
		"revoked_at", "created_at", "updated_at",
	} {
		info, ok := cols[name]
		if !ok {
			continue // already reported above
		}
		if info.typ != "TEXT" {
			t.Errorf("nodes.%s type = %q, want TEXT", name, info.typ)
		}
	}
	if info := cols["node_id"]; info.pk != 1 {
		t.Errorf("nodes.node_id pk position = %d, want 1", info.pk)
	}
}

func TestP1NodesSchemaIndexes(t *testing.T) {
	ctx := context.Background()
	db := openP1NodesDB(t)

	if !p1IndexExists(t, ctx, db, "nodes", "nodes_status") {
		t.Error("nodes_status index missing")
	}
	p1AssertCredentialHashIndexIsPartial(t, ctx, db)
	p1AssertCredentialHashUnique(t, ctx, db)
}

// p1AssertCredentialHashIndexIsPartial reads the index DDL: nodes_credential_hash
// must be UNIQUE and PARTIAL, because without the WHERE clause every legacy row
// with an empty credential hash collides.
func p1AssertCredentialHashIndexIsPartial(t *testing.T, ctx context.Context, db *DB) {
	t.Helper()
	var ddl string
	if err := db.SQL().QueryRowContext(ctx,
		`SELECT COALESCE(sql, '') FROM sqlite_master
		  WHERE type='index' AND name='nodes_credential_hash'`).Scan(&ddl); err != nil {
		t.Fatalf("nodes_credential_hash index missing: %v", err)
	}
	up := strings.ToUpper(ddl)
	if !strings.Contains(up, "UNIQUE") {
		t.Errorf("nodes_credential_hash is not unique: %s", ddl)
	}
	if !strings.Contains(up, "WHERE") || !strings.Contains(ddl, "credential_hash") {
		t.Errorf("nodes_credential_hash is not a partial index: %s", ddl)
	}
}

// p1AssertCredentialHashUnique proves the partial predicate in behaviour: two
// legacy rows with an empty hash coexist, two rows with the same live hash do not.
func p1AssertCredentialHashUnique(t *testing.T, ctx context.Context, db *DB) {
	t.Helper()
	if _, err := db.SQL().ExecContext(ctx, `INSERT INTO nodes
		(node_id, name, status, mode, credential_hash, credential_epoch, created_at, updated_at)
		VALUES ('nd_legacy_a', 'a', 'active', 'legacy_dual_source', '', 0,
		        '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')`); err != nil {
		t.Fatalf("insert first legacy node: %v", err)
	}
	if _, err := db.SQL().ExecContext(ctx, `INSERT INTO nodes
		(node_id, name, status, mode, credential_hash, credential_epoch, created_at, updated_at)
		VALUES ('nd_legacy_b', 'b', 'active', 'legacy_dual_source', '', 0,
		        '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')`); err != nil {
		t.Fatalf("insert second legacy node with empty hash: %v", err)
	}
	const hash = "sha256:0000000000000000000000000000000000000000000000000000000000000001"
	if _, err := db.SQL().ExecContext(ctx, `INSERT INTO nodes
		(node_id, name, status, mode, credential_hash, credential_epoch, created_at, updated_at)
		VALUES ('nd_a', 'a', 'active', 'native', ?, 1,
		        '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')`, hash); err != nil {
		t.Fatalf("insert first enrolled node: %v", err)
	}
	if _, err := db.SQL().ExecContext(ctx, `INSERT INTO nodes
		(node_id, name, status, mode, credential_hash, credential_epoch, created_at, updated_at)
		VALUES ('nd_b', 'b', 'active', 'native', ?, 1,
		        '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')`, hash); err == nil {
		t.Fatal("duplicate credential_hash accepted, want unique index violation")
	}
}

func TestP1NodesSchemaNoForeignKeys(t *testing.T) {
	ctx := context.Background()
	db := openP1NodesDB(t)

	rows, err := db.SQL().QueryContext(ctx, `PRAGMA foreign_key_list(nodes)`)
	if err != nil {
		t.Fatalf("foreign_key_list: %v", err)
	}
	defer rows.Close()
	count := 0
	for rows.Next() {
		// id, seq, table, from, to, on_update, on_delete, match
		var (
			id, seq                   int
			table, from, to           string
			onUpdate, onDelete, match string
		)
		if err := rows.Scan(&id, &seq, &table, &from, &to,
			&onUpdate, &onDelete, &match); err != nil {
			t.Fatalf("scan foreign_key_list: %v", err)
		}
		count++
		t.Logf("unexpected FK nodes.%s -> %s.%s", from, table, to)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate foreign_key_list: %v", err)
	}
	if count != 0 {
		t.Fatalf("nodes has %d foreign keys, want 0 (node_id is a cross-db string)", count)
	}
}

func TestP1NodesSchemaMigrationApplied(t *testing.T) {
	ctx := context.Background()
	db := openP1NodesDB(t)

	var applied int
	if err := db.SQL().QueryRowContext(ctx,
		`SELECT COUNT(1) FROM schema_migrations WHERE version='0041_nodes.sql'`).Scan(&applied); err != nil {
		t.Fatalf("query 0041: %v", err)
	}
	if applied != 1 {
		t.Fatalf("0041_nodes.sql applied %d times, want 1", applied)
	}

	var total int
	if err := db.SQL().QueryRowContext(ctx,
		`SELECT COUNT(1) FROM schema_migrations`).Scan(&total); err != nil {
		t.Fatalf("count schema_migrations: %v", err)
	}
	names, err := migrations.List()
	if err != nil {
		t.Fatalf("list migrations: %v", err)
	}
	if total != len(names) {
		t.Fatalf("applied migrations = %d, want %d", total, len(names))
	}
}

// p1NodeColumn is the subset of PRAGMA table_info the assertions need.
type p1NodeColumn struct {
	typ string
	pk  int
}

func p1NodeColumns(t *testing.T, ctx context.Context, db *DB) map[string]p1NodeColumn {
	t.Helper()
	rows, err := db.SQL().QueryContext(ctx, `PRAGMA table_info(nodes)`)
	if err != nil {
		t.Fatalf("table_info(nodes): %v", err)
	}
	defer rows.Close()

	out := map[string]p1NodeColumn{}
	for rows.Next() {
		var (
			cid       int
			name      string
			typ       string
			notNull   int
			dfltValue any
			pk        int
		)
		if err := rows.Scan(&cid, &name, &typ, &notNull, &dfltValue, &pk); err != nil {
			t.Fatalf("scan table_info(nodes): %v", err)
		}
		out[name] = p1NodeColumn{typ: strings.ToUpper(typ), pk: pk}
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate table_info(nodes): %v", err)
	}
	if len(out) == 0 {
		t.Fatal("nodes has no columns; table missing?")
	}
	return out
}

func p1IndexExists(t *testing.T, ctx context.Context, db *DB, table, index string) bool {
	t.Helper()
	var n int
	if err := db.SQL().QueryRowContext(ctx,
		`SELECT COUNT(1) FROM sqlite_master WHERE type='index' AND tbl_name=? AND name=?`,
		table, index).Scan(&n); err != nil {
		t.Fatalf("lookup index %s: %v", index, err)
	}
	return n == 1
}
