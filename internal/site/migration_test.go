package site

// The upgrade from S1's schema.
//
// A panel that was already running has a database with sites in it. The
// migration adds columns and two tables; none of that may cost an operator
// a site. The test builds a database that looks like the old one - the real
// 0014 schema, with rows in it - and opens it with the current code.

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"testing"

	"saopanel/internal/core/store"
	"saopanel/internal/paths"
	"saopanel/internal/store/writer"
)

// oldSchema is S1's sp_sites, exactly as migration 0014 wrote it.
const oldSchema = `
CREATE TABLE sp_sites (
    id          TEXT    PRIMARY KEY,
    name        TEXT    NOT NULL,
    domains     TEXT    NOT NULL,
    root        TEXT    NOT NULL,
    runtime     TEXT    NOT NULL DEFAULT 'static',
    listen_port INTEGER NOT NULL DEFAULT 80,
    created_at  INTEGER NOT NULL,
    updated_at  INTEGER NOT NULL
);
CREATE UNIQUE INDEX sp_sites_created ON sp_sites(created_at);
`

// buildOldDB writes a database that looks like the one S1 left behind: the
// old schema, and the given sites in it.
func buildOldDB(t *testing.T, rows string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "old.db")
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if _, err := db.ExecContext(context.Background(), oldSchema); err != nil {
		t.Fatalf("create old schema: %v", err)
	}
	if rows != "" {
		if _, err := db.ExecContext(context.Background(), rows); err != nil {
			t.Fatalf("insert sites: %v", err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	return path
}

// openMigrated opens an old database with the current code, so the
// migrations run against it.
func openMigrated(t *testing.T, path string) *Store {
	t.Helper()
	ctx := context.Background()
	opened, err := store.Open(ctx, path)
	if err != nil {
		t.Fatalf("open with migrations: %v", err)
	}
	t.Cleanup(func() { opened.Close() })
	w, err := writer.Open(opened.SQL(), writer.Options{})
	if err != nil {
		t.Fatalf("open writer: %v", err)
	}
	w.Start(ctx)
	t.Cleanup(w.Close)
	return NewStore(opened.SQL(), w, nil)
}

// twoSites is the row set the old database is built with. Its roots come from
// internal/paths: a fixture that hard-codes where the tree used to be tests a
// deployment that no longer exists.
var twoSites = fmt.Sprintf(`INSERT INTO sp_sites
	(id, name, domains, root, runtime, listen_port, created_at, updated_at)
	VALUES ('blog', '博客', '["example.com"]', '%s', 'static', 80, 1000, 2000),
	       ('shop', '商店', '["shop.example"]', '%s', 'static', 80, 1001, 2001)`,
	paths.SiteRoot("blog"), paths.SiteRoot("shop"))

// oneSite is a single old site.
var oneSite = fmt.Sprintf(`INSERT INTO sp_sites
	(id, name, domains, root, runtime, listen_port, created_at, updated_at)
	VALUES ('blog', '博客', '["example.com"]', '%s', 'static', 80, 1000, 2000)`,
	paths.SiteRoot("blog"))

// TestUpgradeKeepsTheOldSites: a database from S1 comes up with its sites
// still in it, and the new columns carry their defaults.
func TestUpgradeKeepsTheOldSites(t *testing.T) {
	ctx := context.Background()
	st := openMigrated(t, buildOldDB(t, twoSites))

	sites, err := st.List(ctx)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(sites) != 2 {
		t.Fatalf("sites = %d, want 2: the upgrade lost one", len(sites))
	}
	blog, err := st.Get(ctx, "blog")
	if err != nil {
		t.Fatalf("get blog: %v", err)
	}
	if blog.Name != "博客" || blog.Root != paths.SiteRoot("blog") || blog.Listen != 80 {
		t.Fatalf("the site came back different: %+v", blog)
	}
	if len(blog.Domains) != 1 || blog.Domains[0] != "example.com" {
		t.Fatalf("the domains came back different: %+v", blog.Domains)
	}
	// The new columns carry their defaults, so a site that was never
	// versioned reads as version 1 of the static template.
	if blog.Version != 1 {
		t.Fatalf("version = %d, want 1", blog.Version)
	}
	if blog.Template != "static" {
		t.Fatalf("template = %q, want static", blog.Template)
	}
	if blog.TemplateVersion != 1 {
		t.Fatalf("template_version = %d, want 1", blog.TemplateVersion)
	}
	if blog.PHPVersion != "" {
		t.Fatalf("php_version = %q, want empty", blog.PHPVersion)
	}
	if blog.Category != DefaultCategory {
		t.Fatalf("category = %q, want %q", blog.Category, DefaultCategory)
	}
}

// TestUpgradeThenBackfillGivesTheOldSitesAVersion: the migration adds the
// columns, and the backfill turns the old sites into sites with a version
// each. Without it they would have a version number and no version.
func TestUpgradeThenBackfillGivesTheOldSitesAVersion(t *testing.T) {
	ctx := context.Background()
	st := openMigrated(t, buildOldDB(t, oneSite))

	read := func(id string) (string, bool) {
		return "server { " + id + "; }", id == "blog"
	}
	count, err := st.BackfillSiteVersions(ctx, read)
	if err != nil {
		t.Fatalf("backfill: %v", err)
	}
	if count != 1 {
		t.Fatalf("backfilled %d sites, want 1", count)
	}
	cur, err := st.CurrentVersion(ctx, "blog")
	if err != nil {
		t.Fatalf("the old site has no current version: %v", err)
	}
	if cur.Version != 1 || cur.Conf != "server { blog; }" {
		t.Fatalf("the backfilled version = %+v", cur)
	}
}
