package store

// P8-4b2b schema tests for 0045_node_relay_host.sql. The migration is one
// additive column plus a partial unique index, and the risks are:
//   - an old row must read back NULL/"not configured", never a backfilled Host;
//   - the index must allow many unconfigured rows while refusing two nodes that
//     claim the same Host.

import (
	"context"
	"database/sql"
	"strings"
	"testing"
)

func TestP8B2BRelayHostColumnAndIndex(t *testing.T) {
	ctx := context.Background()
	db := openP1NodesDB(t)

	col, ok := p3Columns(t, ctx, db, "nodes")["relay_host"]
	if !ok {
		t.Fatal("nodes.relay_host missing")
	}
	if col.typ != "TEXT" || col.notNull || col.dflt != "" {
		t.Fatalf("nodes.relay_host = %+v, want nullable TEXT with no default", col)
	}

	var indexSQL string
	if err := db.SQL().QueryRowContext(ctx,
		`SELECT sql FROM sqlite_master WHERE type='index' AND name='nodes_relay_host'`).
		Scan(&indexSQL); err != nil {
		t.Fatalf("nodes_relay_host index missing: %v", err)
	}
	for _, want := range []string{"UNIQUE INDEX", "WHERE relay_host IS NOT NULL"} {
		if !strings.Contains(indexSQL, want) {
			t.Fatalf("index SQL %q misses %q", indexSQL, want)
		}
	}
	p3AssertMigrationApplied(t, ctx, db, "0045_node_relay_host.sql")
}

func TestP8B2BRelayHostUniquenessAndOldRowDefault(t *testing.T) {
	ctx := context.Background()
	db := openP1NodesDB(t)
	insert := func(id string) {
		t.Helper()
		if _, err := db.SQL().ExecContext(ctx, `
			INSERT INTO nodes (node_id, name, labels_json, created_at, updated_at)
			VALUES (?, ?, '{}', '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')`,
			id, id); err != nil {
			t.Fatalf("insert %s: %v", id, err)
		}
	}
	insert("n1")
	insert("n2")

	// A row created before the Host was configured is NULL, not "" and not a
	// guessed value: no backfill.
	var host sql.NullString
	if err := db.SQL().QueryRowContext(ctx,
		`SELECT relay_host FROM nodes WHERE node_id = 'n1'`).Scan(&host); err != nil {
		t.Fatal(err)
	}
	if host.Valid {
		t.Fatalf("relay_host default = %q, want NULL", host.String)
	}

	// Many unconfigured rows coexist; the WHERE clause is what makes the index
	// partial instead of a one-NULL-only unique index.
	if _, err := db.SQL().ExecContext(ctx,
		`UPDATE nodes SET relay_host = '' WHERE node_id = 'n2'`); err != nil {
		t.Fatalf("empty relay_host rejected: %v", err)
	}
	if _, err := db.SQL().ExecContext(ctx,
		`UPDATE nodes SET relay_host = 'relay-b.example.com' WHERE node_id = 'n1'`); err != nil {
		t.Fatalf("set relay_host: %v", err)
	}
	if _, err := db.SQL().ExecContext(ctx,
		`UPDATE nodes SET relay_host = 'relay-b.example.com' WHERE node_id = 'n2'`); err == nil {
		t.Fatal("two nodes claimed the same relay_host; the partial unique index did not hold")
	}
}
