package siterepo_test

// P4d-6 tests for migrations/node/0010_site_databases.sql and the binding
// repository. Every test opens a real empty node database through
// store.OpenNode, because the fresh-install schema is the only schema an agent
// has (no panel rows are imported). Database existence is deliberately not
// exercised here: the node schema has no foreign key and databaserepo owns that
// row, so the API's optional validator is the only place that check can run.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"saopanel/internal/core/siterepo"
	"saopanel/internal/core/store"
)

// TestSiteDatabasesSchema pins the table and both indexes 0010 creates, the
// composite primary key, the absence of foreign keys and the absence of a
// node_id default: a binding may not silently belong to "local".
func TestSiteDatabasesSchema(t *testing.T) {
	_, db, _ := newRepo(t, "n_test")
	ctx := context.Background()

	var typ string
	if err := db.SQL().QueryRowContext(ctx,
		`SELECT type FROM sqlite_master WHERE name = 'sp_site_databases'`).Scan(&typ); err != nil {
		t.Fatalf("sp_site_databases missing after OpenNode: %v", err)
	}
	if typ != "table" {
		t.Fatalf("sp_site_databases type = %q, want table", typ)
	}
	var applied int
	if err := db.SQL().QueryRowContext(ctx,
		`SELECT COUNT(1) FROM schema_migrations WHERE version = '0010_site_databases.sql'`).
		Scan(&applied); err != nil {
		t.Fatalf("lookup 0010_site_databases.sql: %v", err)
	}
	if applied != 1 {
		t.Fatalf("0010_site_databases.sql applied %d times, want 1", applied)
	}
	assertSiteDatabaseColumns(t, db)
	assertSiteDatabaseIndexes(t, db)

	rows, err := db.SQL().QueryContext(ctx, `PRAGMA foreign_key_list(sp_site_databases)`)
	if err != nil {
		t.Fatalf("foreign_key_list: %v", err)
	}
	defer rows.Close()
	if rows.Next() {
		t.Fatal("sp_site_databases declares a foreign key, want none")
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("foreign_key_list: %v", err)
	}
}

// siteDatabaseColumn is one PRAGMA table_info row.
type siteDatabaseColumn struct {
	typ     string
	notNull int
	dflt    sql.NullString
	pk      int
}

func assertSiteDatabaseColumns(t *testing.T, db *store.DB) {
	t.Helper()
	rows, err := db.SQL().Query(`PRAGMA table_info(sp_site_databases)`)
	if err != nil {
		t.Fatalf("table_info: %v", err)
	}
	defer rows.Close()

	cols := make(map[string]siteDatabaseColumn, 6)
	for rows.Next() {
		var (
			cid, notNull, pk int
			name, typ        string
			dflt             sql.NullString
		)
		if err := rows.Scan(&cid, &name, &typ, &notNull, &dflt, &pk); err != nil {
			t.Fatalf("scan table_info: %v", err)
		}
		cols[name] = siteDatabaseColumn{typ: typ, notNull: notNull, dflt: dflt, pk: pk}
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("table_info: %v", err)
	}
	want := map[string]struct {
		typ     string
		notNull bool
		pk      int
	}{
		"site_id":     {"TEXT", true, 1},
		"database_id": {"TEXT", true, 2},
		"node_id":     {"TEXT", true, 0},
		"server_id":   {"TEXT", true, 0},
		"purpose":     {"TEXT", true, 0},
		"created_at":  {"INTEGER", true, 0},
	}
	if len(cols) != len(want) {
		t.Fatalf("columns = %v, want six", cols)
	}
	for name, w := range want {
		got, ok := cols[name]
		if !ok {
			t.Fatalf("column %q is missing", name)
		}
		if got.typ != w.typ || (got.notNull != 0) != w.notNull || got.pk != w.pk {
			t.Fatalf("column %q = %+v, want %+v", name, got, w)
		}
	}
	if got := cols["node_id"].dflt; got.Valid {
		t.Fatalf("node_id default = %q, want none (no 'local')", got.String)
	}
	if got := cols["purpose"].dflt; !got.Valid || strings.Trim(got.String, "'") != "" {
		t.Fatalf("purpose default = %q, want ''", got.String)
	}
}

// assertSiteDatabaseIndexes pins both directions the schema indexes: one
// database-side lookup and one server-side lookup, each led by node_id.
func assertSiteDatabaseIndexes(t *testing.T, db *store.DB) {
	t.Helper()
	rows, err := db.SQL().Query(`PRAGMA index_list(sp_site_databases)`)
	if err != nil {
		t.Fatalf("index_list: %v", err)
	}
	defer rows.Close()

	// Collect the names first, then read each index's columns: the node
	// database is pinned to one connection, so a second query while this result
	// set is open would wait for itself.
	var names []string
	for rows.Next() {
		var (
			seq, unique, partial int
			name, origin         string
		)
		if err := rows.Scan(&seq, &name, &unique, &origin, &partial); err != nil {
			t.Fatalf("scan index_list: %v", err)
		}
		if name == "sqlite_autoindex_sp_site_databases_1" {
			continue // the composite primary key's own index
		}
		names = append(names, name)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("index_list: %v", err)
	}
	_ = rows.Close()

	indexes := make(map[string][]string, len(names))
	for _, name := range names {
		indexes[name] = siteDatabaseIndexColumns(t, db, name)
	}
	want := map[string]string{
		"idx_sp_site_databases_database": "[node_id database_id]",
		"idx_sp_site_databases_server":   "[node_id server_id]",
	}
	if len(indexes) != len(want) {
		t.Fatalf("indexes = %v, want %v", indexes, want)
	}
	for name, cols := range want {
		if got := fmt.Sprint(indexes[name]); got != cols {
			t.Fatalf("index %q = %v, want %s", name, indexes[name], cols)
		}
	}
}

func siteDatabaseIndexColumns(t *testing.T, db *store.DB, index string) []string {
	t.Helper()
	rows, err := db.SQL().Query(`PRAGMA index_info(` + index + `)`)
	if err != nil {
		t.Fatalf("index_info %s: %v", index, err)
	}
	defer rows.Close()
	var cols []string
	for rows.Next() {
		var (
			seqno, cid int
			name       string
		)
		if err := rows.Scan(&seqno, &cid, &name); err != nil {
			t.Fatalf("scan index_info %s: %v", index, err)
		}
		cols = append(cols, name)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("index_info %s: %v", index, err)
	}
	return cols
}

// TestBindListUnbindSiteDatabase covers the lifecycle: two bindings list in
// database-id order, the node id is the repository's, and an unbind leaves the
// other link alone. A repeated unbind is ErrNotFound, not a silent success.
func TestBindListUnbindSiteDatabase(t *testing.T) {
	r, db, clk := newRepo(t, "n_test")
	ctx := context.Background()
	mustCreate(t, r, "blog")
	mustCreate(t, r, "shop")

	if err := r.BindSiteDatabase(ctx, "blog", "app", "pg-main", "site data"); err != nil {
		t.Fatalf("bind app: %v", err)
	}
	clk.Advance(time.Minute)
	if err := r.BindSiteDatabase(ctx, "blog", "analytics", "pg-main", "metrics"); err != nil {
		t.Fatalf("bind analytics: %v", err)
	}

	rows, err := r.ListSiteDatabases(ctx, "blog")
	if err != nil {
		t.Fatalf("list blog: %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("blog bindings = %+v, want two", rows)
	}
	// analytics sorts before app: the list must not be insertion order.
	if rows[0].DatabaseID != "analytics" || rows[1].DatabaseID != "app" {
		t.Fatalf("list order = %v, want analytics then app", []string{rows[0].DatabaseID, rows[1].DatabaseID})
	}
	want := siterepo.SiteDatabase{
		SiteID: "blog", DatabaseID: "analytics", NodeID: "n_test",
		ServerID: "pg-main", Purpose: "metrics", CreatedAt: clk.Now(),
	}
	if rows[0] != want {
		t.Fatalf("binding = %+v, want %+v", rows[0], want)
	}

	// The ownership column is the repository's, whatever a caller might think.
	var nodeID string
	if err := db.SQL().QueryRowContext(ctx,
		`SELECT node_id FROM sp_site_databases WHERE site_id = ? AND database_id = ?`,
		"blog", "app").Scan(&nodeID); err != nil {
		t.Fatalf("read node_id: %v", err)
	}
	if nodeID != "n_test" {
		t.Fatalf("node_id = %q, want n_test", nodeID)
	}

	if got, err := r.ListSiteDatabases(ctx, "shop"); err != nil || len(got) != 0 {
		t.Fatalf("shop bindings = %+v, %v, want empty", got, err)
	}

	if err := r.UnbindSiteDatabase(ctx, "blog", "app"); err != nil {
		t.Fatalf("unbind app: %v", err)
	}
	wantErr(t, r.UnbindSiteDatabase(ctx, "blog", "app"), siterepo.ErrNotFound)
	rows, err = r.ListSiteDatabases(ctx, "blog")
	if err != nil {
		t.Fatalf("list after unbind: %v", err)
	}
	if len(rows) != 1 || rows[0].DatabaseID != "analytics" {
		t.Fatalf("after unbind = %+v, want analytics only", rows)
	}
}

// TestBindSiteDatabaseErrors pins the typed failures: an unknown site and a
// duplicate link cannot become rows.
func TestBindSiteDatabaseErrors(t *testing.T) {
	r, db, _ := newRepo(t, "n_test")
	ctx := context.Background()
	mustCreate(t, r, "blog")

	wantErr(t, r.BindSiteDatabase(ctx, "ghost", "app", "pg-main", ""), siterepo.ErrNotFound)
	assertBindingCount(t, db, "ghost", 0)

	if err := r.BindSiteDatabase(ctx, "blog", "app", "pg-main", "site data"); err != nil {
		t.Fatalf("bind app: %v", err)
	}
	wantErr(t, r.BindSiteDatabase(ctx, "blog", "app", "pg-main", "again"), siterepo.ErrExists)
	assertBindingCount(t, db, "blog", 1)

	wantErr(t, r.UnbindSiteDatabase(ctx, "ghost", "app"), siterepo.ErrNotFound)
}

// TestRemoveAllForSite is the site-delete cleanup: one site's bindings go, the
// other site's stay, and a second pass is not an error.
func TestRemoveAllForSite(t *testing.T) {
	r, db, _ := newRepo(t, "n_test")
	ctx := context.Background()
	mustCreate(t, r, "blog")
	mustCreate(t, r, "shop")
	for _, databaseID := range []string{"app", "analytics"} {
		if err := r.BindSiteDatabase(ctx, "blog", databaseID, "pg-main", ""); err != nil {
			t.Fatalf("bind blog/%s: %v", databaseID, err)
		}
	}
	if err := r.BindSiteDatabase(ctx, "shop", "app", "pg-main", ""); err != nil {
		t.Fatalf("bind shop/app: %v", err)
	}

	if err := r.RemoveAllForSite(ctx, "blog"); err != nil {
		t.Fatalf("remove blog bindings: %v", err)
	}
	assertBindingCount(t, db, "blog", 0)
	assertBindingCount(t, db, "shop", 1)

	if err := r.RemoveAllForSite(ctx, "blog"); err != nil {
		t.Fatalf("second remove blog bindings: %v", err)
	}
}

// TestDeleteSiteWithBindingsTx is the delete path's contract in one call: the
// row and its bindings leave together, another site's binding stays, the
// version history survives (the delete's rule since DeleteSiteTx) and a second
// pass is ErrNotFound rather than a silent success.
func TestDeleteSiteWithBindingsTx(t *testing.T) {
	r, db, _ := newRepo(t, "n_test")
	ctx := context.Background()
	mustCreate(t, r, "blog")
	mustCreate(t, r, "shop")
	pending, err := r.CreatePending(ctx, siterepo.Version{
		SiteID: "blog", Template: "static", TemplateVersion: 1,
		Conf: "server {}", Actor: "test", Tool: "site.create",
	})
	if err != nil {
		t.Fatalf("create pending: %v", err)
	}
	if _, err := r.CommitVersion(ctx, "blog", pending.Version); err != nil {
		t.Fatalf("commit version: %v", err)
	}
	for _, databaseID := range []string{"app", "analytics"} {
		if err := r.BindSiteDatabase(ctx, "blog", databaseID, "pg-main", ""); err != nil {
			t.Fatalf("bind blog/%s: %v", databaseID, err)
		}
	}
	if err := r.BindSiteDatabase(ctx, "shop", "app", "pg-main", ""); err != nil {
		t.Fatalf("bind shop/app: %v", err)
	}

	if err := r.DeleteSiteWithBindingsTx(ctx, "blog"); err != nil {
		t.Fatalf("delete site with bindings: %v", err)
	}
	if _, err := r.GetSite(ctx, "blog"); !errors.Is(err, siterepo.ErrNotFound) {
		t.Fatalf("site after delete = %v, want ErrNotFound", err)
	}
	assertBindingCount(t, db, "blog", 0)
	assertBindingCount(t, db, "shop", 1)
	if _, err := r.GetSite(ctx, "shop"); err != nil {
		t.Fatalf("the other site was deleted too: %v", err)
	}
	versions, err := r.ListVersions(ctx, "blog")
	if err != nil {
		t.Fatalf("list versions after delete: %v", err)
	}
	if len(versions) != 1 || versions[0].Status != siterepo.StatusCurrent {
		t.Fatalf("versions after delete = %+v, want the history kept", versions)
	}

	wantErr(t, r.DeleteSiteWithBindingsTx(ctx, "blog"), siterepo.ErrNotFound)
	assertBindingCount(t, db, "shop", 1)
}

// TestDeleteSiteWithBindingsTxRollsBack holds the transaction to its promise: a
// store that refuses the binding delete must leave the site row and its
// bindings exactly as they were, never a deleted row with links still pointing
// at it. The trigger fails the second statement of the transaction, after the
// first has already removed the row.
func TestDeleteSiteWithBindingsTxRollsBack(t *testing.T) {
	r, db, _ := newRepo(t, "n_test")
	ctx := context.Background()
	mustCreate(t, r, "blog")
	if err := r.BindSiteDatabase(ctx, "blog", "app", "pg-main", ""); err != nil {
		t.Fatalf("bind blog/app: %v", err)
	}
	if _, err := db.SQL().ExecContext(ctx, `CREATE TRIGGER refuse_site_database_delete
			BEFORE DELETE ON sp_site_databases
		BEGIN SELECT RAISE(ABORT, 'refused by the test'); END`); err != nil {
		t.Fatalf("install trigger: %v", err)
	}

	if err := r.DeleteSiteWithBindingsTx(ctx, "blog"); err == nil {
		t.Fatal("delete with a refused binding delete returned nil")
	}
	if _, err := r.GetSite(ctx, "blog"); err != nil {
		t.Fatalf("the site row was not rolled back: %v", err)
	}
	assertBindingCount(t, db, "blog", 1)
}

func assertBindingCount(t *testing.T, db *store.DB, siteID string, want int) {
	t.Helper()
	var got int
	if err := db.SQL().QueryRow(
		`SELECT COUNT(1) FROM sp_site_databases WHERE site_id = ?`, siteID).Scan(&got); err != nil {
		t.Fatalf("count bindings of %s: %v", siteID, err)
	}
	if got != want {
		t.Fatalf("bindings of %s = %d, want %d", siteID, got, want)
	}
}
