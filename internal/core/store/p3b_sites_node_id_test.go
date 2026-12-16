package store

// P3b tests for migrations/node/0005_sites_node_id.sql: sp_sites gains the
// ownership column every other node table already has. The migration is an
// ALTER on a table that may already hold rows, so the two things that matter
// are that existing rows stay valid with DEFAULT '' and that a reopen records
// it once instead of replaying an ALTER that would fail.

import (
	"context"
	"fmt"
	"testing"
)

// TestNodeP3bSitesNodeIDColumn pins the column shape and the index the list
// path will use: TEXT NOT NULL DEFAULT ” because every reader compares
// strings and pre-0005 rows must stay valid without a backfill.
func TestNodeP3bSitesNodeIDColumn(t *testing.T) {
	db := openNodeForTest(t)
	ctx := context.Background()

	col, ok := p3Columns(t, ctx, db, "sp_sites")["node_id"]
	if !ok {
		t.Fatal("sp_sites.node_id missing")
	}
	if col.typ != "TEXT" || !col.notNull || col.dflt != "" {
		t.Errorf("sp_sites.node_id = %+v, want TEXT NOT NULL DEFAULT ''", col)
	}
	if got := p3IndexColumns(t, ctx, db, "idx_sp_sites_node_created"); fmt.Sprint(got) != "[node_id created_at]" {
		t.Errorf("idx_sp_sites_node_created = %v, want [node_id created_at]", got)
	}
	p3AssertMigrationApplied(t, ctx, db, "0005_sites_node_id.sql")

	// A row inserted the way 0002 allowed must still insert, and its node_id
	// must read back as the empty string rather than NULL.
	if _, err := db.SQL().ExecContext(ctx,
		`INSERT INTO sp_sites (id, name, root, created_at, updated_at)
		 VALUES ('legacy', 'Legacy', '/www/legacy', 1000, 1000)`); err != nil {
		t.Fatalf("insert pre-0005 site row: %v", err)
	}
	var nodeID string
	if err := db.SQL().QueryRowContext(ctx,
		`SELECT node_id FROM sp_sites WHERE id = 'legacy'`).Scan(&nodeID); err != nil {
		t.Fatalf("read node_id default: %v", err)
	}
	if nodeID != "" {
		t.Errorf("node_id default = %q, want empty", nodeID)
	}
}

// TestNodeP3bSitesNodeIDMigrationIsIdempotent reopens the file: the ALTER must
// be recorded once. A second run would fail with "duplicate column name", which
// is how a missing schema_migrations row would surface in production.
func TestNodeP3bSitesNodeIDMigrationIsIdempotent(t *testing.T) {
	ctx := context.Background()
	path := t.TempDir() + "/node.db"

	first, err := OpenNode(ctx, path)
	if err != nil {
		t.Fatalf("open node: %v", err)
	}
	if _, err := first.SQL().ExecContext(ctx,
		`INSERT INTO sp_sites (id, name, root, node_id, created_at, updated_at)
		 VALUES ('blog', 'Blog', '/www/blog', 'n_test', 1000, 1000)`); err != nil {
		t.Fatalf("insert site: %v", err)
	}
	if err := first.Close(); err != nil {
		t.Fatalf("close node: %v", err)
	}

	second, err := OpenNode(ctx, path)
	if err != nil {
		t.Fatalf("reopen node: %v", err)
	}
	defer second.Close()

	p3AssertMigrationApplied(t, ctx, second, "0005_sites_node_id.sql")
	var nodeID string
	if err := second.SQL().QueryRowContext(ctx,
		`SELECT node_id FROM sp_sites WHERE id = 'blog'`).Scan(&nodeID); err != nil {
		t.Fatalf("read site after reopen: %v", err)
	}
	if nodeID != "n_test" {
		t.Errorf("node_id after reopen = %q, want n_test", nodeID)
	}
}
