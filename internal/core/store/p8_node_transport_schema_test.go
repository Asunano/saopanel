package store

// P8-4 schema tests for 0043_node_transport_leases.sql. The migration is all
// ALTERs on a table that already has rows, so the risky parts are:
//   - every added column has a default that preserves single-host behaviour;
//   - a pre-0043 row survives and reads back those defaults, not NULL;
//   - the lease table stays on the panel side, with no agent-DB twin and no FK
//     that would contradict 0041's cross-database string reference.

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"

	"saopanel/migrations"
)

func TestP8NodeTransportSchemaColumns(t *testing.T) {
	db := openP1NodesDB(t)
	cols := p3Columns(t, context.Background(), db, "nodes")

	type want struct {
		name    string
		typ     string
		notNull bool
		dflt    string
	}
	for _, w := range []want{
		{"api_transport", "TEXT", true, "loopback"},
		{"api_cert_sha256", "TEXT", false, ""},
		{"api_cert_not_after", "INTEGER", false, ""},
		{"entry_mode", "TEXT", true, "relay"},
		{"public_url", "TEXT", false, ""},
		{"control_panel_id", "TEXT", false, ""},
		{"writer_panel_id", "TEXT", false, ""},
		{"writer_epoch", "INTEGER", true, "0"},
	} {
		col, ok := cols[w.name]
		if !ok {
			t.Errorf("nodes.%s missing", w.name)
			continue
		}
		if col.typ != w.typ || col.notNull != w.notNull || col.dflt != w.dflt {
			t.Errorf("nodes.%s = %+v, want type=%s notNull=%v default=%q",
				w.name, col, w.typ, w.notNull, w.dflt)
		}
	}
	p3AssertMigrationApplied(t, context.Background(), db, "0043_node_transport_leases.sql")
}

func TestP8NodeWriterLeaseTableShape(t *testing.T) {
	ctx := context.Background()
	db := openP1NodesDB(t)

	cols := p3Columns(t, ctx, db, "node_writer_leases")
	type want struct {
		name    string
		typ     string
		notNull bool
		pk      int
	}
	for _, w := range []want{
		{"node_id", "TEXT", false, 1},
		{"holder_panel_id", "TEXT", true, 0},
		{"epoch", "INTEGER", true, 0},
		{"expires_at", "INTEGER", true, 0},
	} {
		col, ok := cols[w.name]
		if !ok {
			t.Errorf("node_writer_leases.%s missing", w.name)
			continue
		}
		// PRIMARY KEY implies uniqueness, not NOT NULL in SQLite's table_info,
		// so node_id is asserted by pk position and the other three by flag.
		if col.typ != w.typ || col.pk != w.pk || (w.name != "node_id" && !col.notNull) {
			t.Errorf("node_writer_leases.%s = %+v, want type=%s notNull=%v pk=%d",
				w.name, col, w.typ, w.notNull, w.pk)
		}
	}

	rows, err := db.SQL().QueryContext(ctx, `PRAGMA foreign_key_list(node_writer_leases)`)
	if err != nil {
		t.Fatalf("foreign_key_list(node_writer_leases): %v", err)
	}
	defer rows.Close()
	if rows.Next() {
		t.Fatal("node_writer_leases has a foreign key; 0041 keeps node_id a logical cross-db string")
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate foreign_key_list: %v", err)
	}
}

// TestP8NodeTransportMigrationDefaultsOnOldRows builds a database that stopped
// at 0042 with a real pre-P8 node row, then lets Open apply 0043. This is the
// only path that proves an existing row gets defaults instead of NULL or a
// table rebuild, and that the old transport value is untouched.
func TestP8NodeTransportMigrationDefaultsOnOldRows(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "panel.db")
	seedPanelDBBefore0043(t, path)
	seedOldNodeRow(t, path)

	db, err := Open(ctx, path)
	if err != nil {
		t.Fatalf("open after seeding: %v", err)
	}
	defer db.Close()

	var (
		apiTransport, certSHA, entryMode, publicURL, controlPanel, writerPanel string
		certNotAfter, writerEpoch                                              int64
		name, legacyTransport                                                  string
	)
	err = db.SQL().QueryRowContext(ctx, `
		SELECT api_transport, COALESCE(api_cert_sha256, ''), COALESCE(api_cert_not_after, 0),
		       entry_mode, COALESCE(public_url, ''), COALESCE(control_panel_id, ''),
		       COALESCE(writer_panel_id, ''), writer_epoch,
		       name, COALESCE(transport, '')
		FROM nodes WHERE node_id = 'nd_old'`).
		Scan(&apiTransport, &certSHA, &certNotAfter, &entryMode, &publicURL, &controlPanel,
			&writerPanel, &writerEpoch, &name, &legacyTransport)
	if err != nil {
		t.Fatalf("read old row after 0043: %v", err)
	}
	if apiTransport != "loopback" || entryMode != "relay" {
		t.Errorf("old row defaults = api_transport %q entry_mode %q, want loopback/relay",
			apiTransport, entryMode)
	}
	if writerEpoch != 0 || writerPanel != "" || certNotAfter != 0 || certSHA != "" {
		t.Errorf("old row lease/cert defaults = epoch %d panel %q not_after %d sha %q, want zero/empty",
			writerEpoch, writerPanel, certNotAfter, certSHA)
	}
	if publicURL != "" || controlPanel != "" {
		t.Errorf("old row URL/control defaults = %q/%q, want empty", publicURL, controlPanel)
	}
	if name != "old" || legacyTransport != "direct" {
		t.Errorf("pre-0043 columns changed: name %q transport %q", name, legacyTransport)
	}
	p3AssertMigrationApplied(t, ctx, db, "0043_node_transport_leases.sql")

	// Reopen: an ALTER replayed would fail, so this also proves the migration
	// is recorded before the next startup.
	if err := db.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	again, err := Open(ctx, path)
	if err != nil {
		t.Fatalf("reopen after 0043: %v", err)
	}
	defer again.Close()
	p3AssertMigrationApplied(t, ctx, again, "0043_node_transport_leases.sql")
}

// TestP8NodeWriterLeaseIsPanelOnly pins the documented decision not to add an
// agent migration: the agent database has no lease table, because a lease is
// panel coordination and the agent never reads it.
func TestP8NodeWriterLeaseIsPanelOnly(t *testing.T) {
	ctx := context.Background()
	db, err := OpenNode(ctx, filepath.Join(t.TempDir(), "node.db"))
	if err != nil {
		t.Fatalf("open node db: %v", err)
	}
	defer db.Close()

	var n int
	if err := db.SQL().QueryRowContext(ctx,
		`SELECT COUNT(1) FROM sqlite_master WHERE type='table' AND name='node_writer_leases'`).Scan(&n); err != nil {
		t.Fatalf("lookup agent lease table: %v", err)
	}
	if n != 0 {
		t.Fatal("node_writer_leases exists in the agent DB; the lease is panel-side coordination only")
	}
}

// seedPanelDBBefore0043 applies the real embedded migrations up to 0042, so the
// old row is inserted into the same schema production would have.
func seedPanelDBBefore0043(t *testing.T, path string) {
	t.Helper()
	raw, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatalf("open raw: %v", err)
	}
	defer raw.Close()
	if _, err := raw.Exec(`CREATE TABLE schema_migrations (
		version TEXT PRIMARY KEY, applied_at TEXT NOT NULL)`); err != nil {
		t.Fatalf("create schema_migrations: %v", err)
	}
	names, err := migrations.List()
	if err != nil {
		t.Fatalf("list migrations: %v", err)
	}
	for _, name := range names {
		if name >= "0043" {
			continue
		}
		body, err := migrations.Read(name)
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		for _, stmt := range splitStatements(body) {
			if _, err := raw.Exec(stmt); err != nil {
				t.Fatalf("apply %s: %v", name, err)
			}
		}
		if _, err := raw.Exec(
			`INSERT INTO schema_migrations (version, applied_at) VALUES (?, '2026-01-01T00:00:00Z')`,
			name); err != nil {
			t.Fatalf("mark %s: %v", name, err)
		}
	}
}

func seedOldNodeRow(t *testing.T, path string) {
	t.Helper()
	raw, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatalf("open raw for old row: %v", err)
	}
	defer raw.Close()
	if _, err := raw.Exec(`INSERT INTO nodes
		(node_id, name, hostname, status, mode, transport, os, arch,
		 agent_version, protocol_version, last_seen_ip, labels_json, created_at, updated_at)
		VALUES ('nd_old', 'old', 'old.local', 'active', 'native', 'direct',
		        'linux', 'amd64', '1.0.0', 1, '10.0.0.9', '{}',
		        '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')`); err != nil {
		t.Fatalf("insert pre-0043 node row: %v", err)
	}
}
