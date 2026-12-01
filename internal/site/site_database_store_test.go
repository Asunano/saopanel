package site

import (
	"context"
	"errors"
	"testing"
	"time"
)

// seedServerDatabase writes the catalog rows a binding points at. The binding
// table's foreign keys require both sides to exist, which is exactly what the
// test wants to prove.
func seedServerDatabase(t *testing.T, st *Store, serverID, databaseID, name string) {
	t.Helper()
	ctx := context.Background()
	now := time.Now().UTC().UnixMilli()
	if err := st.w.Exec(ctx, `INSERT INTO sp_database_servers
			(id, node_id, engine, version, listen, management_mode, app_id,
			 auth_mode, admin_secret_ref, monitor_secret_ref, capabilities_json,
			 state, created_at, last_ok_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		serverID, "local", "mysql", "10.11", "/run/saopanel/mariadb/mysqld.sock",
		"managed", "mariadb", "socket", "", "", "[]", "running", now, now); err != nil {
		t.Fatalf("seed server %s: %v", serverID, err)
	}
	if err := st.w.Exec(ctx, `INSERT INTO sp_databases
			(id, server_id, name, charset, state, size_bytes, created_at)
		VALUES (?,?,?,?,?,?,?)`,
		databaseID, serverID, name, "utf8mb4", "ready", 4096, now); err != nil {
		t.Fatalf("seed database %s: %v", databaseID, err)
	}
}

func TestSiteDatabaseBindingIsValidatedAndIdempotent(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()
	saveSite(t, st, "blog")
	seedServerDatabase(t, st, "mariadb", "mariadb:appdb", "appdb")

	first, err := st.BindSiteDatabase(ctx, "blog", "mariadb", "mariadb:appdb", "primary")
	if err != nil {
		t.Fatalf("bind: %v", err)
	}
	if first.DatabaseName != "appdb" || first.Engine != "mysql" ||
		first.ServerListen != "/run/saopanel/mariadb/mysqld.sock" || first.Purpose != "primary" {
		t.Fatalf("binding = %+v", first)
	}

	second, err := st.BindSiteDatabase(ctx, "blog", "mariadb", "mariadb:appdb", "cache")
	if err != nil {
		t.Fatalf("rebind: %v", err)
	}
	if second.Purpose != "cache" || !second.CreatedAt.Equal(first.CreatedAt) {
		t.Fatalf("rebind = %+v, first = %+v", second, first)
	}
	rows, err := st.ListSiteDatabases(ctx, "blog")
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(rows) != 1 || rows[0].Purpose != "cache" {
		t.Fatalf("list = %+v", rows)
	}
	// One database may be used by more than one site; the pair is unique, not
	// the database.
	saveSite(t, st, "shop")
	if _, err := st.BindSiteDatabase(ctx, "shop", "mariadb", "mariadb:appdb", "storefront"); err != nil {
		t.Fatalf("bind to second site: %v", err)
	}
	shop, err := st.ListSiteDatabases(ctx, "shop")
	if err != nil || len(shop) != 1 || shop[0].DatabaseID != "mariadb:appdb" {
		t.Fatalf("second site binding = %+v err=%v", shop, err)
	}

	if _, err := st.BindSiteDatabase(ctx, "missing", "mariadb", "mariadb:appdb", ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing site error = %v", err)
	}
	if _, err := st.BindSiteDatabase(ctx, "blog", "missing", "mariadb:appdb", ""); !errors.Is(err, ErrDatabaseServerNotFound) {
		t.Fatalf("missing server error = %v", err)
	}
	if _, err := st.BindSiteDatabase(ctx, "blog", "mariadb", "missing", ""); !errors.Is(err, ErrDatabaseNotFound) {
		t.Fatalf("missing database error = %v", err)
	}
	if _, err := st.BindSiteDatabase(ctx, "blog", "other", "mariadb:appdb", ""); !errors.Is(err, ErrDatabaseServerNotFound) {
		t.Fatalf("mismatched server error = %v", err)
	}
}

func TestSiteDatabaseUnbindAndCascades(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()
	saveSite(t, st, "blog")
	seedServerDatabase(t, st, "mariadb", "mariadb:appdb", "appdb")
	if _, err := st.BindSiteDatabase(ctx, "blog", "mariadb", "mariadb:appdb", "primary"); err != nil {
		t.Fatalf("bind: %v", err)
	}
	if err := st.UnbindSiteDatabase(ctx, "blog", "mariadb:appdb"); err != nil {
		t.Fatalf("unbind: %v", err)
	}
	var mysqlLeft int
	if err := st.db.QueryRowContext(ctx,
		`SELECT COUNT(1) FROM sp_databases WHERE id = ?`, "mariadb:appdb").Scan(&mysqlLeft); err != nil {
		t.Fatalf("count database after unbind: %v", err)
	}
	if mysqlLeft != 1 {
		t.Fatalf("unbind deleted the database")
	}
	if err := st.UnbindSiteDatabase(ctx, "blog", "mariadb:appdb"); !errors.Is(err, ErrSiteDatabaseNotFound) {
		t.Fatalf("second unbind error = %v", err)
	}

	// Deleting the database catalog row removes the association, not the site.
	if _, err := st.BindSiteDatabase(ctx, "blog", "mariadb", "mariadb:appdb", "primary"); err != nil {
		t.Fatalf("bind again: %v", err)
	}
	if err := st.w.Exec(ctx, `DELETE FROM sp_databases WHERE id = ?`, "mariadb:appdb"); err != nil {
		t.Fatalf("delete database: %v", err)
	}
	if rows, err := st.ListSiteDatabases(ctx, "blog"); err != nil || len(rows) != 0 {
		t.Fatalf("binding survived database delete: rows=%+v err=%v", rows, err)
	}

	// Deleting the site removes the association, not the database.
	seedServerDatabase(t, st, "postgres", "postgres:appdb", "appdb")
	if _, err := st.BindSiteDatabase(ctx, "blog", "postgres", "postgres:appdb", "primary"); err != nil {
		t.Fatalf("bind postgres: %v", err)
	}
	if err := st.w.Exec(ctx, `DELETE FROM sp_sites WHERE id = ?`, "blog"); err != nil {
		t.Fatalf("delete site: %v", err)
	}
	var bindings int
	if err := st.db.QueryRowContext(ctx,
		`SELECT COUNT(1) FROM sp_site_databases WHERE site_id = ?`, "blog").Scan(&bindings); err != nil {
		t.Fatalf("count bindings: %v", err)
	}
	if bindings != 0 {
		t.Fatalf("bindings survived site delete: %d", bindings)
	}
	var databaseLeft int
	if err := st.db.QueryRowContext(ctx,
		`SELECT COUNT(1) FROM sp_databases WHERE id = ?`, "postgres:appdb").Scan(&databaseLeft); err != nil {
		t.Fatalf("count database: %v", err)
	}
	if databaseLeft != 1 {
		t.Fatalf("database was removed with the site: %d", databaseLeft)
	}
}
