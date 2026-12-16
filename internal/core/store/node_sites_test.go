package store

// P3a tests for migrations/node/0002_sites.sql. The agent database is a dev,
// empty file (no panel import), so these assertions are about shape only: the
// three tables, their indexes and the defaults a later writer relies on.

import (
	"context"
	"strings"
	"testing"
)

// TestNodeSitesMigrationCreatesSchema pins the DDL the P3a read endpoints query:
// three tables, one partial unique "current" index and the list/expiry indexes.
func TestNodeSitesMigrationCreatesSchema(t *testing.T) {
	db := openNodeForTest(t)
	ctx := context.Background()

	for _, name := range []string{"sp_sites", "sp_site_versions", "sp_site_trash"} {
		assertNodeTable(t, ctx, db, name)
		assertNoNodeForeignKeys(t, ctx, db, name)
	}

	// A partial unique index is only partial if its SQL says so: a total unique
	// index on site_id would also reject every superseded history row.
	for name, wantSQL := range map[string]string{
		"idx_sp_sites_created":       "",
		"idx_sp_sites_category":      "",
		"sp_site_versions_current":   "WHERE status = 'current'",
		"idx_sp_site_versions_state": "",
		"idx_sp_site_trash_expiry":   "",
	} {
		assertNodeIndex(t, ctx, db, name, wantSQL)
	}

	var applied int
	if err := db.SQL().QueryRowContext(ctx,
		`SELECT COUNT(1) FROM schema_migrations WHERE version = '0002_sites.sql'`).Scan(&applied); err != nil {
		t.Fatalf("lookup 0002_sites.sql: %v", err)
	}
	if applied != 1 {
		t.Fatalf("0002_sites.sql applied %d times, want 1", applied)
	}
}

// assertNodeTable fails when one agent table is missing or is not a table.
func assertNodeTable(t *testing.T, ctx context.Context, db *DB, name string) {
	t.Helper()
	var typ string
	err := db.SQL().QueryRowContext(ctx,
		`SELECT type FROM sqlite_master WHERE name = ?`, name).Scan(&typ)
	if err != nil {
		t.Fatalf("table %s missing: %v", name, err)
	}
	if typ != "table" {
		t.Fatalf("%s type = %q, want table", name, typ)
	}
}

// assertNoNodeForeignKeys keeps the node DB free of cross-database claims: the
// panel DB is another file with another owner, so an FK here could never hold.
func assertNoNodeForeignKeys(t *testing.T, ctx context.Context, db *DB, table string) {
	t.Helper()
	var n int
	if err := db.SQL().QueryRowContext(ctx,
		`SELECT COUNT(1) FROM pragma_foreign_key_list('`+table+`')`).Scan(&n); err != nil {
		t.Fatalf("foreign_key_list(%s): %v", table, err)
	}
	if n != 0 {
		t.Errorf("%s declares %d foreign keys, want 0", table, n)
	}
}

// assertNodeIndex fails when an index is missing, or when its SQL does not
// contain the fragment a partial index needs.
func assertNodeIndex(t *testing.T, ctx context.Context, db *DB, name, wantSQL string) {
	t.Helper()
	var sqlText string
	err := db.SQL().QueryRowContext(ctx,
		`SELECT COALESCE(sql, '') FROM sqlite_master WHERE type='index' AND name = ?`,
		name).Scan(&sqlText)
	if err != nil {
		t.Errorf("index %s missing: %v", name, err)
		return
	}
	if wantSQL != "" && !strings.Contains(sqlText, wantSQL) {
		t.Errorf("index %s sql = %q, want it to contain %q", name, sqlText, wantSQL)
	}
}

// TestNodeSitesColumnTypes pins the storage classes the API reads: domains is
// still TEXT JSON (never a JSON column), every timestamp is INTEGER unix
// milliseconds, and the two version counters are separate INTEGER columns.
func TestNodeSitesColumnTypes(t *testing.T) {
	db := openNodeForTest(t)
	ctx := context.Background()

	for table, want := range map[string]map[string]string{
		"sp_sites": {
			"domains":          "TEXT",
			"version":          "INTEGER",
			"resource_version": "INTEGER",
			"listen_port":      "INTEGER",
			"template_version": "INTEGER",
			"tls":              "INTEGER",
			"force_https":      "INTEGER",
			"hsts":             "INTEGER",
			"created_at":       "INTEGER",
			"updated_at":       "INTEGER",
		},
		"sp_site_versions": {
			"conf":         "TEXT",
			"sha256":       "TEXT",
			"base_version": "INTEGER",
			"status":       "TEXT",
			"created_at":   "INTEGER",
			"committed_at": "INTEGER",
		},
		"sp_site_trash": {
			"site_json":   "TEXT",
			"conf":        "TEXT",
			"expires_at":  "INTEGER",
			"restored_at": "INTEGER",
		},
	} {
		got := nodeColumnTypes(t, ctx, db, table)
		for col, typ := range want {
			if got[col] != typ {
				t.Errorf("%s.%s type = %q, want %s", table, col, got[col], typ)
			}
		}
	}
}

// TestNodeSitesDefaults inserts the minimum a writer would supply and checks
// the rest: config version and resource version both start at 1, templates
// default to static, and the boolean switches default to off.
func TestNodeSitesDefaults(t *testing.T) {
	db := openNodeForTest(t)
	ctx := context.Background()

	if _, err := db.SQL().ExecContext(ctx,
		`INSERT INTO sp_sites (id, name, root, created_at, updated_at)
		 VALUES ('blog', 'Blog', '/www/blog', 1000, 1000)`); err != nil {
		t.Fatalf("insert minimal site: %v", err)
	}

	var (
		domains, runtime, template, category string
		listenPort, version, resourceVersion int
		templateVersion                      int
		tls, forceHTTPS, hsts                int
	)
	if err := db.SQL().QueryRowContext(ctx,
		`SELECT domains, runtime, template, category, listen_port, version,
		        resource_version, template_version, tls, force_https, hsts
		   FROM sp_sites WHERE id = 'blog'`).Scan(
		&domains, &runtime, &template, &category, &listenPort, &version,
		&resourceVersion, &templateVersion, &tls, &forceHTTPS, &hsts); err != nil {
		t.Fatalf("read defaults: %v", err)
	}
	if domains != "[]" || runtime != "static" || template != "static" {
		t.Errorf("defaults = domains %q runtime %q template %q", domains, runtime, template)
	}
	if category == "" {
		t.Error("category default is empty")
	}
	if listenPort != 80 || version != 1 || resourceVersion != 1 || templateVersion != 1 {
		t.Errorf("counters = listen %d version %d resource %d template %d",
			listenPort, version, resourceVersion, templateVersion)
	}
	if tls != 0 || forceHTTPS != 0 || hsts != 0 {
		t.Errorf("switches = tls %d force_https %d hsts %d, want 0", tls, forceHTTPS, hsts)
	}
}

// TestNodeSiteVersionsOneCurrentPerSite pins the partial index: a site may have
// many versions, but only one may be 'current'; the same version number under a
// different site is a different row.
func TestNodeSiteVersionsOneCurrentPerSite(t *testing.T) {
	db := openNodeForTest(t)
	ctx := context.Background()

	insert := func(siteID string, version int, status string) error {
		_, err := db.SQL().ExecContext(ctx,
			`INSERT INTO sp_site_versions
			   (site_id, version, status, template, template_version, conf,
			    sha256, base_version, actor, tool, created_at)
			 VALUES (?, ?, ?, 'static', 1, 'server {}', 'sha256:conf', 0,
			         'local-admin', 'site.create', 1000)`,
			siteID, version, status)
		return err
	}

	if err := insert("blog", 1, "current"); err != nil {
		t.Fatalf("insert current v1: %v", err)
	}
	if err := insert("blog", 2, "superseded"); err != nil {
		t.Fatalf("insert superseded v2: %v", err)
	}
	if err := insert("shop", 1, "current"); err != nil {
		t.Fatalf("insert current v1 for another site: %v", err)
	}
	if err := insert("blog", 3, "current"); err == nil {
		t.Fatal("second current version accepted for one site")
	}
	if err := insert("blog", 2, "pending"); err == nil {
		t.Fatal("duplicate (site_id, version) accepted")
	}
}

// TestNodeSitesMigrationIsIdempotent reopens the file: 0002 must be recorded
// once, not replayed because CREATE TABLE IF NOT EXISTS made a second run
// invisible.
func TestNodeSitesMigrationIsIdempotent(t *testing.T) {
	ctx := context.Background()
	path := t.TempDir() + "/node.db"

	first, err := OpenNode(ctx, path)
	if err != nil {
		t.Fatalf("open node: %v", err)
	}
	if err := first.Close(); err != nil {
		t.Fatalf("close node: %v", err)
	}
	second, err := OpenNode(ctx, path)
	if err != nil {
		t.Fatalf("reopen node: %v", err)
	}
	defer second.Close()

	var applied int
	if err := second.SQL().QueryRowContext(ctx,
		`SELECT COUNT(1) FROM schema_migrations WHERE version = '0002_sites.sql'`).Scan(&applied); err != nil {
		t.Fatalf("count 0002_sites.sql: %v", err)
	}
	if applied != 1 {
		t.Fatalf("0002_sites.sql applied %d times after reopen, want 1", applied)
	}
}
