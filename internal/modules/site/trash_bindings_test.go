package site

// The recycle bin has to carry the site/database relationships across the
// delete cascade. These tests use a real SQLite store so the foreign keys and
// the trash snapshot are the real ones.

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"saopanel/internal/core/store"
	"saopanel/internal/paths"
	sitemodel "saopanel/internal/site"
	"saopanel/internal/store/writer"
)

type flakyBindings struct {
	restored []string
}

func (f *flakyBindings) ListSiteDatabases(context.Context, string) ([]sitemodel.SiteDatabase, error) {
	return nil, nil
}

func (f *flakyBindings) BindSiteDatabase(_ context.Context, _, _, databaseID, _ string) (sitemodel.SiteDatabase, error) {
	if databaseID == "mariadb:broken" {
		return sitemodel.SiteDatabase{}, errors.New("catalog write failed")
	}
	f.restored = append(f.restored, databaseID)
	return sitemodel.SiteDatabase{DatabaseID: databaseID}, nil
}

func (f *flakyBindings) UnbindSiteDatabase(context.Context, string, string) error {
	return nil
}

func newRealBindingModule(t *testing.T) (*Module, *sitemodel.Store, *sql.DB, *fakeNode) {
	t.Helper()
	dir := t.TempDir()
	opened, err := store.Open(context.Background(), filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	w, err := writer.Open(opened.SQL(), writer.Options{})
	if err != nil {
		t.Fatalf("open writer: %v", err)
	}
	w.Start(context.Background())
	st := sitemodel.NewStore(opened.SQL(), w, nil)
	node := &fakeNode{}
	m := New(Deps{
		Store: st, Versions: st, Trash: st, Archiver: st, Bindings: st,
		ConfDir: paths.SiteConf(), WebRoot: paths.WWW(), Logger: testLogger(),
	})
	m.SetAgent(node)
	t.Cleanup(func() {
		w.Close()
		opened.Close()
	})
	return m, st, opened.SQL(), node
}

func seedBindingTarget(t *testing.T, db *sql.DB, serverID, databaseID, name string) {
	t.Helper()
	ctx := context.Background()
	now := time.Now().UTC().UnixMilli()
	engine := "mysql"
	if strings.HasPrefix(serverID, "postgres") {
		engine = "postgres"
	}
	_, err := db.ExecContext(ctx, `INSERT INTO sp_database_servers
			(id, node_id, engine, version, listen, management_mode, app_id,
			 auth_mode, admin_secret_ref, monitor_secret_ref, capabilities_json,
			 state, created_at, last_ok_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		serverID, "local", engine, "test", "/run/"+serverID+".sock",
		"managed", "", "socket", "", "", "[]", "running", now, now)
	if err != nil {
		t.Fatalf("seed server %s: %v", serverID, err)
	}
	_, err = db.ExecContext(ctx, `INSERT INTO sp_databases
			(id, server_id, name, charset, state, size_bytes, created_at)
		VALUES (?,?,?,?,?,?,?)`,
		databaseID, serverID, name, "utf8mb4", "ready", 4096, now)
	if err != nil {
		t.Fatalf("seed database %s: %v", databaseID, err)
	}
}

func countRows(t *testing.T, db *sql.DB, query string, args ...any) int {
	t.Helper()
	var n int
	if err := db.QueryRowContext(context.Background(), query, args...).Scan(&n); err != nil {
		t.Fatalf("count: %v", err)
	}
	return n
}

func assertCatalogSurvivesSiteDelete(t *testing.T, db *sql.DB) {
	t.Helper()
	if got := countRows(t, db, `SELECT COUNT(1) FROM sp_database_servers`); got != 2 {
		t.Fatalf("database servers after delete = %d, want 2", got)
	}
	if got := countRows(t, db, `SELECT COUNT(1) FROM sp_databases`); got != 2 {
		t.Fatalf("databases after delete = %d, want 2", got)
	}
	if got := countRows(t, db, `SELECT COUNT(1) FROM sp_site_databases`); got != 0 {
		t.Fatalf("bindings after delete = %d, want 0", got)
	}
}

func bindingPurposes(rows []sitemodel.SiteDatabase) map[string]string {
	purposes := map[string]string{}
	for _, row := range rows {
		purposes[row.DatabaseID] = row.Purpose
	}
	return purposes
}

func TestTrashRestoreRestoresSiteDatabaseBindings(t *testing.T) {
	m, st, db, _ := newRealBindingModule(t)
	ctx := context.Background()
	saveRealSite(t, st, "blog")
	seedBindingTarget(t, db, "mariadb", "mariadb:appdb", "appdb")
	seedBindingTarget(t, db, "postgres", "postgres:analytics", "analytics")
	if _, err := st.BindSiteDatabase(ctx, "blog", "mariadb", "mariadb:appdb", "primary"); err != nil {
		t.Fatalf("bind appdb: %v", err)
	}
	if _, err := st.BindSiteDatabase(ctx, "blog", "postgres", "postgres:analytics", "reports"); err != nil {
		t.Fatalf("bind analytics: %v", err)
	}

	if err := m.Delete(ctx, "blog"); err != nil {
		t.Fatalf("delete: %v", err)
	}
	// The site deletion removes the rows' link, not the database or server.
	assertCatalogSurvivesSiteDelete(t, db)

	trash, err := st.ListUnrestoredTrash(ctx)
	if err != nil || len(trash) != 1 {
		t.Fatalf("trash = %+v err=%v", trash, err)
	}
	if !strings.Contains(trash[0].BindingsJSON, "mariadb:appdb") ||
		!strings.Contains(trash[0].BindingsJSON, "postgres:analytics") {
		t.Fatalf("trash binding snapshot = %s", trash[0].BindingsJSON)
	}

	res, err := m.RestoreTrash(ctx, trash[0].ID, "tester", "site.trash.restore")
	if err != nil {
		t.Fatalf("restore: %v", err)
	}
	if res.BindingsRestored != 2 || len(res.BindingWarnings) != 0 {
		t.Fatalf("restore result = %+v", res)
	}
	rows, err := st.ListSiteDatabases(ctx, "blog")
	if err != nil {
		t.Fatalf("list bindings: %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("bindings after restore = %+v", rows)
	}
	purposes := bindingPurposes(rows)
	if purposes["mariadb:appdb"] != "primary" || purposes["postgres:analytics"] != "reports" {
		t.Fatalf("purposes after restore = %+v", purposes)
	}

	// A second restore is an explicit conflict, not a second duplicate row.
	if _, err := m.RestoreTrash(ctx, trash[0].ID, "tester", "site.trash.restore"); codeOf(err) != CodeTrashNotFound {
		t.Fatalf("second restore error = %v", err)
	}
	if got := countRows(t, db, `SELECT COUNT(1) FROM sp_site_databases WHERE site_id = ?`, "blog"); got != 2 {
		t.Fatalf("bindings after second restore = %d, want 2", got)
	}
}

func TestTrashRestoreSkipsMissingBindingTargets(t *testing.T) {
	m, st, db, _ := newRealBindingModule(t)
	ctx := context.Background()
	saveRealSite(t, st, "blog")
	seedBindingTarget(t, db, "mariadb", "mariadb:appdb", "appdb")
	seedBindingTarget(t, db, "mariadb-logs", "mariadb-logs:logs", "logs")
	seedBindingTarget(t, db, "postgres", "postgres:analytics", "analytics")
	for _, row := range []struct{ server, database string }{
		{"mariadb", "mariadb:appdb"},
		{"mariadb-logs", "mariadb-logs:logs"},
		{"postgres", "postgres:analytics"},
	} {
		if _, err := st.BindSiteDatabase(ctx, "blog", row.server, row.database, row.database); err != nil {
			t.Fatalf("bind %s: %v", row.database, err)
		}
	}
	if err := m.Delete(ctx, "blog"); err != nil {
		t.Fatalf("delete: %v", err)
	}
	trash, err := st.ListUnrestoredTrash(ctx)
	if err != nil || len(trash) != 1 {
		t.Fatalf("trash = %+v err=%v", trash, err)
	}

	// One catalog row disappears, one whole server disappears. The remaining
	// database must still be restored, so this is a partial recovery.
	if _, err := db.ExecContext(ctx, `DELETE FROM sp_databases WHERE id = ?`, "mariadb-logs:logs"); err != nil {
		t.Fatalf("delete database target: %v", err)
	}
	if _, err := db.ExecContext(ctx, `DELETE FROM sp_database_servers WHERE id = ?`, "postgres"); err != nil {
		t.Fatalf("delete server target: %v", err)
	}

	res, err := m.RestoreTrash(ctx, trash[0].ID, "tester", "site.trash.restore")
	if err != nil {
		t.Fatalf("restore must succeed while targets are missing: %v", err)
	}
	if res.BindingsRestored != 1 || len(res.BindingWarnings) != 2 {
		t.Fatalf("restore result = %+v", res)
	}
	if _, err := st.Get(ctx, "blog"); err != nil {
		t.Fatalf("site was not restored: %v", err)
	}
	rows, err := st.ListSiteDatabases(ctx, "blog")
	if err != nil {
		t.Fatalf("list bindings: %v", err)
	}
	if len(rows) != 1 || rows[0].DatabaseID != "mariadb:appdb" {
		t.Fatalf("bindings after partial restore = %+v", rows)
	}
	joined := strings.Join(res.BindingWarnings, "\n")
	if !strings.Contains(joined, "mariadb-logs:logs") || !strings.Contains(joined, "postgres:analytics") {
		t.Fatalf("warnings do not name the skipped targets: %s", joined)
	}
}

func TestRestoreSiteDatabasesWarnsAndContinuesAfterOneFailure(t *testing.T) {
	m, _ := newBindingModule(t)
	fake := &flakyBindings{}
	m.deps.Bindings = fake
	raw := sitemodel.SnapshotSiteDatabases([]sitemodel.SiteDatabase{
		{ServerID: "mariadb", DatabaseID: "mariadb:ok", DatabaseName: "ok"},
		{ServerID: "mariadb", DatabaseID: "mariadb:broken", DatabaseName: "broken"},
	})
	restored, warnings := m.restoreSiteDatabases(context.Background(), "blog", raw)
	if restored != 1 || len(warnings) != 1 || !strings.Contains(warnings[0], "catalog write failed") {
		t.Fatalf("restored=%d warnings=%v", restored, warnings)
	}
	if len(fake.restored) != 1 || fake.restored[0] != "mariadb:ok" {
		t.Fatalf("binding calls = %v", fake.restored)
	}
}
