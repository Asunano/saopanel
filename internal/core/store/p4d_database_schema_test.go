package store

// P4d tests for migrations/node/0009_database.sql: the agent-side database
// registry. P4d starts an empty node database (no panel rows are imported), so
// the fresh-install schema is the only schema that matters.
//
// The assertions pin what internal/core/databaserepo depends on: the three
// tables, the closed-set columns that are NOT a CHECK constraint, the unique
// schema name, the node/child indexes, the absence of foreign keys and
// credentials, and the defaults a raw INSERT gets.

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

// TestNodeP4DatabaseTables checks the three tables this migration creates, that
// a fresh node has no rows, and that none of them declares a foreign key: the
// node database deliberately does not cascade a server delete into databases or
// backups.
func TestNodeP4DatabaseTables(t *testing.T) {
	db := openNodeForTest(t)
	ctx := context.Background()

	tables := []string{"sp_database_servers", "sp_databases", "sp_database_backups"}
	for _, name := range tables {
		assertNodeTable(t, ctx, db, name)
		assertNoNodeForeignKeys(t, ctx, db, name)
		var rows int
		if err := db.SQL().QueryRowContext(ctx,
			`SELECT COUNT(1) FROM `+name).Scan(&rows); err != nil {
			t.Fatalf("count %s: %v", name, err)
		}
		if rows != 0 {
			t.Errorf("fresh node db has %d rows in %s, want 0 (no panel import)", rows, name)
		}
	}
	p3AssertMigrationApplied(t, ctx, db, "0009_database.sql")
}

// TestNodeP4DatabaseServerShape pins the server table: id as the only key, the
// engine version in `version` and the concurrency version in
// resource_version, and no default for node_id (the panel's `DEFAULT 'local'`
// must not survive into the node schema).
func TestNodeP4DatabaseServerShape(t *testing.T) {
	db := openNodeForTest(t)
	ctx := context.Background()
	cols := p3Columns(t, ctx, db, "sp_database_servers")

	required := map[string]string{
		"id": "TEXT", "node_id": "TEXT", "engine": "TEXT", "name": "TEXT",
		"listen": "TEXT", "management_mode": "TEXT", "version": "TEXT",
		"secret_ref": "TEXT", "resource_version": "INTEGER",
		"created_at": "INTEGER", "updated_at": "INTEGER",
	}
	assertColumns(t, "sp_database_servers", cols, required)
	if col := cols["id"]; col.pk != 1 || !col.notNull {
		t.Errorf("sp_database_servers.id = %+v, want TEXT PRIMARY KEY NOT NULL", col)
	}
	for _, name := range []string{"engine", "management_mode"} {
		// The closed set is Go's (databaserepo.Engine.Valid): a default here
		// would invent an engine the repository would then have to accept.
		if got := cols[name].dflt; got != "" {
			t.Errorf("sp_database_servers.%s default = %q, want none", name, got)
		}
	}
	if got := cols["node_id"].dflt; got != "" {
		t.Errorf("node_id default = %q, want none (no 'local')", got)
	}

	wantDefaults := map[string]string{
		"listen": "", "version": "", "secret_ref": "", "resource_version": "1",
	}
	for name, dflt := range wantDefaults {
		if got := cols[name].dflt; got != dflt {
			t.Errorf("sp_database_servers.%s default = %q, want %q", name, got, dflt)
		}
	}
}

// TestNodeP4DatabaseShape pins the schema table and the unique key that makes
// two rows for one name on one server impossible.
func TestNodeP4DatabaseShape(t *testing.T) {
	db := openNodeForTest(t)
	ctx := context.Background()
	cols := p3Columns(t, ctx, db, "sp_databases")

	required := map[string]string{
		"id": "TEXT", "node_id": "TEXT", "server_id": "TEXT", "name": "TEXT",
		"charset": "TEXT", "purpose": "TEXT", "resource_version": "INTEGER",
		"created_at": "INTEGER", "updated_at": "INTEGER",
	}
	assertColumns(t, "sp_databases", cols, required)
	if col := cols["id"]; col.pk != 1 || !col.notNull {
		t.Errorf("sp_databases.id = %+v, want TEXT PRIMARY KEY NOT NULL", col)
	}
	for name, dflt := range map[string]string{
		"charset": "", "purpose": "", "resource_version": "1",
	} {
		if got := cols[name].dflt; got != dflt {
			t.Errorf("sp_databases.%s default = %q, want %q", name, got, dflt)
		}
	}

	unique := p3IndexColumns(t, ctx, db, "sp_databases_server_name")
	if got := fmt.Sprint(unique); got != "[node_id server_id name]" {
		t.Errorf("sp_databases_server_name = %v, want [node_id server_id name]", unique)
	}
	var sqlText string
	if err := db.SQL().QueryRowContext(ctx,
		`SELECT COALESCE(sql, '') FROM sqlite_master WHERE type = 'index' AND name = 'sp_databases_server_name'`).
		Scan(&sqlText); err != nil {
		t.Fatalf("read sp_databases_server_name: %v", err)
	}
	if !strings.Contains(strings.ToUpper(sqlText), "UNIQUE") {
		t.Errorf("sp_databases_server_name is not UNIQUE: %q", sqlText)
	}
}

// TestNodeP4DatabaseBackupShape pins the backup catalogue: no resource_version,
// a state with a queued default, and the created_at the list sorts on.
func TestNodeP4DatabaseBackupShape(t *testing.T) {
	db := openNodeForTest(t)
	ctx := context.Background()
	cols := p3Columns(t, ctx, db, "sp_database_backups")

	required := map[string]string{
		"id": "TEXT", "node_id": "TEXT", "server_id": "TEXT", "database_id": "TEXT",
		"name": "TEXT", "path": "TEXT", "size_bytes": "INTEGER", "sha256": "TEXT",
		"state": "TEXT", "scope": "TEXT", "created_at": "INTEGER",
	}
	assertColumns(t, "sp_database_backups", cols, required)
	if _, ok := cols["resource_version"]; ok {
		t.Error("sp_database_backups has resource_version; a dump has no concurrency counter")
	}
	if col := cols["id"]; col.pk != 1 || !col.notNull {
		t.Errorf("sp_database_backups.id = %+v, want TEXT PRIMARY KEY NOT NULL", col)
	}
	for name, dflt := range map[string]string{
		"path": "", "size_bytes": "0", "sha256": "", "state": "queued",
		"server_id": "", "scope": "database",
	} {
		if got := cols[name].dflt; got != dflt {
			t.Errorf("sp_database_backups.%s default = %q, want %q", name, got, dflt)
		}
	}
}

// assertColumns fails when a column is missing, has another storage class, or is
// nullable, and when the table has a column nobody agreed on: an extra column
// with guessed meaning is as bad as a missing one.
func assertColumns(t *testing.T, table string, cols map[string]p3Column, required map[string]string) {
	t.Helper()
	for name, typ := range required {
		col, ok := cols[name]
		if !ok {
			t.Errorf("%s.%s missing", table, name)
			continue
		}
		if col.typ != typ {
			t.Errorf("%s.%s type = %q, want %q", table, name, col.typ, typ)
		}
		if !col.notNull {
			t.Errorf("%s.%s is nullable, want NOT NULL", table, name)
		}
	}
	if len(cols) != len(required) {
		names := make([]string, 0, len(cols))
		for name := range cols {
			names = append(names, name)
		}
		t.Errorf("%s has %d columns, want %d: %v", table, len(cols), len(required), names)
	}
}

// TestNodeP4DatabaseIndexes pins the one query each page runs: servers by node,
// a server's schemas, and a schema's backups newest first.
func TestNodeP4DatabaseIndexes(t *testing.T) {
	db := openNodeForTest(t)
	ctx := context.Background()
	want := map[string]string{
		"idx_sp_database_servers_node":     "[node_id engine]",
		"idx_sp_databases_server":          "[node_id server_id]",
		"idx_sp_database_backups_database": "[node_id database_id created_at]",
	}
	for index, cols := range want {
		if got := p3IndexColumns(t, ctx, db, index); fmt.Sprint(got) != cols {
			t.Errorf("%s = %v, want %s", index, got, cols)
		}
	}
}

// TestNodeP4DatabaseHasNoCredentials is the storage half of "the panel never
// reads a password": the only credential-shaped column is secret_ref, a file
// reference, and there is no password/DSN column anywhere in the three tables.
func TestNodeP4DatabaseHasNoCredentials(t *testing.T) {
	db := openNodeForTest(t)
	ctx := context.Background()

	banned := []string{"password", "passwd", "dsn", "connection_string"}
	for _, table := range []string{"sp_database_servers", "sp_databases", "sp_database_backups"} {
		for name := range p3Columns(t, ctx, db, table) {
			lower := strings.ToLower(name)
			for _, bad := range banned {
				if strings.Contains(lower, bad) {
					t.Errorf("%s.%s looks like stored credential material", table, name)
				}
			}
		}
	}

	if _, ok := p3Columns(t, ctx, db, "sp_database_servers")["secret_ref"]; !ok {
		t.Error("sp_database_servers.secret_ref missing: the admin DSN reference has no home")
	}
	for _, table := range []string{"sp_databases", "sp_database_backups"} {
		if _, ok := p3Columns(t, ctx, db, table)["secret_ref"]; ok {
			t.Errorf("%s.secret_ref exists; credentials belong to the server row", table)
		}
	}
}

// TestNodeP4DatabaseDefaults inserts the way a raw writer would and reads the
// defaults back: an engine row is version 1 with no listener, a schema keeps an
// empty charset/purpose, and a dump starts queued with an empty artifact.
func TestNodeP4DatabaseDefaults(t *testing.T) {
	db := openNodeForTest(t)
	ctx := context.Background()

	if _, err := db.SQL().ExecContext(ctx, `INSERT INTO sp_database_servers
			(id, node_id, engine, name, management_mode, created_at, updated_at)
		 VALUES ('raw-srv', 'n_test', 'mariadb', 'Raw', 'managed', 1000, 1000)`); err != nil {
		t.Fatalf("insert minimal server: %v", err)
	}
	var listen, version, secret, mode string
	var rv int
	if err := db.SQL().QueryRowContext(ctx, `SELECT listen, version, secret_ref,
			management_mode, resource_version FROM sp_database_servers
		 WHERE id = 'raw-srv'`).Scan(&listen, &version, &secret, &mode, &rv); err != nil {
		t.Fatalf("read server defaults: %v", err)
	}
	if listen != "" || version != "" || secret != "" || rv != 1 || mode != "managed" {
		t.Errorf("server defaults listen=%q version=%q secret=%q mode=%q rv=%d, want '', '', '', managed, 1",
			listen, version, secret, mode, rv)
	}

	if _, err := db.SQL().ExecContext(ctx, `INSERT INTO sp_databases
			(id, node_id, server_id, name, created_at, updated_at)
		 VALUES ('raw-db', 'n_test', 'raw-srv', 'rawdb', 1000, 1000)`); err != nil {
		t.Fatalf("insert minimal database: %v", err)
	}
	var charset, purpose string
	var dbRV int
	if err := db.SQL().QueryRowContext(ctx, `SELECT charset, purpose, resource_version
			FROM sp_databases WHERE id = 'raw-db'`).Scan(&charset, &purpose, &dbRV); err != nil {
		t.Fatalf("read database defaults: %v", err)
	}
	if charset != "" || purpose != "" || dbRV != 1 {
		t.Errorf("database defaults charset=%q purpose=%q rv=%d, want '', '', 1",
			charset, purpose, dbRV)
	}

	if _, err := db.SQL().ExecContext(ctx, `INSERT INTO sp_database_backups
			(id, node_id, database_id, name, created_at)
		 VALUES ('raw-bak', 'n_test', 'raw-db', 'raw.sql', 1000)`); err != nil {
		t.Fatalf("insert minimal backup: %v", err)
	}
	var path, sha, state string
	var size int64
	if err := db.SQL().QueryRowContext(ctx, `SELECT path, size_bytes, sha256, state
			FROM sp_database_backups WHERE id = 'raw-bak'`).Scan(&path, &size, &sha, &state); err != nil {
		t.Fatalf("read backup defaults: %v", err)
	}
	if path != "" || size != 0 || sha != "" || state != "queued" {
		t.Errorf("backup defaults path=%q size=%d sha=%q state=%q, want '', 0, '', queued",
			path, size, sha, state)
	}

	// A created time is never "0": omitting it must fail, not store a lie.
	if _, err := db.SQL().ExecContext(ctx, `INSERT INTO sp_database_servers
			(id, node_id, engine, name, management_mode) VALUES ('no_time', 'n_test', 'sqlite', 'X', 'readonly')`); err == nil {
		t.Fatal("insert without created_at succeeded, want a NOT NULL failure")
	}
}

// TestNodeP4DatabaseUniqueSchemaName proves the unique index is what rejects a
// second row for one name, and that the same name on another server is allowed:
// the key is (node_id, server_id, name), not (node_id, name).
func TestNodeP4DatabaseUniqueSchemaName(t *testing.T) {
	db := openNodeForTest(t)
	ctx := context.Background()

	insert := func(id, server string) error {
		_, err := db.SQL().ExecContext(ctx, `INSERT INTO sp_databases
				(id, node_id, server_id, name, created_at, updated_at)
			 VALUES (?, 'n_test', ?, 'appdb', 1000, 1000)`, id, server)
		return err
	}
	if err := insert("d1", "srv-a"); err != nil {
		t.Fatalf("insert first database: %v", err)
	}
	if err := insert("d2", "srv-a"); err == nil {
		t.Fatal("second row for the same (node, server, name) succeeded, want a UNIQUE failure")
	} else if !strings.Contains(err.Error(), "UNIQUE constraint failed") {
		t.Errorf("duplicate name error = %v, want a UNIQUE constraint failure", err)
	}
	if err := insert("d3", "srv-b"); err != nil {
		t.Errorf("same name on another server: %v, want it to be allowed", err)
	}
}
