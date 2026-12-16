package store

// P7-5 tests for migrations/0044_drop_legacy_panel_domain.sql. The migration
// is a development-baseline one-shot: the tables it drops must not come back,
// the panel-owned tables it leaves behind must still be there, and a restart
// must not replay the DDL.

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"

	"saopanel/migrations"
)

var p7LegacyPanelTables = []string{
	"sp_site_databases", "sp_site_backups", "sp_site_certificates",
	"sp_site_versions", "sp_site_trash", "sp_sites",
	"sp_database_server_backups", "sp_databases", "sp_database_servers",
	"sp_database_sources", "sp_appstore_installed", "sp_cron_tasks",
	"job_logs", "job_attempts", "jobs",
}

var p7KeptPanelTables = []string{
	"nodes", "node_enrollments", "node_credentials", "panel_client_keys",
	"panel_settings", "node_api_addrs", "node_writer_leases",
	"users", "auth_totp", "audit_logs", "sp_api_keys",
	"sp_metrics_samples", "sp_alert_events", "sp_ai_docs", "sp_ai_turns",
}

func TestP7LegacyPanelTablesAreDropped(t *testing.T) {
	db := openP1NodesDB(t)
	ctx := context.Background()

	assertP7TablesAbsent(t, ctx, db)
	for _, name := range p7KeptPanelTables {
		if !p7HasTable(t, ctx, db, name) {
			t.Errorf("kept table %s is missing after 0044", name)
		}
	}
	p3AssertMigrationApplied(t, ctx, db, "0044_drop_legacy_panel_domain.sql")
}

// TestP7LegacyDropIsRerunnable executes the migration body twice by hand. The
// runner records a version and never replays it, but IF EXISTS makes a manual
// re-run safe as well.
func TestP7LegacyDropIsRerunnable(t *testing.T) {
	db := openP1NodesDB(t)
	ctx := context.Background()
	body, err := migrations.Read("0044_drop_legacy_panel_domain.sql")
	if err != nil {
		t.Fatal(err)
	}
	for round := 0; round < 2; round++ {
		for _, stmt := range splitStatements(body) {
			if _, err := db.SQL().ExecContext(ctx, stmt); err != nil {
				t.Fatalf("round %d: %v", round, err)
			}
		}
	}
	assertP7TablesAbsent(t, ctx, db)
}

// TestP7LegacyDropKeepsNodeRows empties a pre-0044 panel database that still has
// old rows, then opens it with the real migration runner. The dropped tables are
// gone with their data; the P1 node identity rows survive because 0044 must not
// touch the node database or the panel's node coordination tables.
func TestP7LegacyDropKeepsNodeRows(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "panel.db")
	seedPanelBeforeP7(t, path)

	db, err := Open(ctx, path)
	if err != nil {
		t.Fatalf("open after seeding: %v", err)
	}
	assertP7TablesAbsent(t, ctx, db)
	if n := p7Count(t, ctx, db, "nodes"); n != 1 {
		t.Errorf("nodes rows = %d, want 1", n)
	}
	if n := p7Count(t, ctx, db, "panel_client_keys"); n != 1 {
		t.Errorf("panel_client_keys rows = %d, want 1", n)
	}
	if n := p7Count(t, ctx, db, "panel_settings"); n != 1 {
		t.Errorf("panel_settings rows = %d, want 1", n)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	again, err := Open(ctx, path)
	if err != nil {
		t.Fatalf("reopen after 0044: %v", err)
	}
	defer again.Close()
	assertP7TablesAbsent(t, ctx, again)
}

func assertP7TablesAbsent(t *testing.T, ctx context.Context, db *DB) {
	t.Helper()
	for _, name := range p7LegacyPanelTables {
		if p7HasTable(t, ctx, db, name) {
			t.Errorf("%s still exists after 0044", name)
		}
	}
}

func p7HasTable(t *testing.T, ctx context.Context, db *DB, name string) bool {
	t.Helper()
	var n int
	if err := db.SQL().QueryRowContext(ctx,
		`SELECT COUNT(1) FROM sqlite_master WHERE type='table' AND name=?`, name).Scan(&n); err != nil {
		t.Fatalf("lookup table %s: %v", name, err)
	}
	return n > 0
}

func p7Count(t *testing.T, ctx context.Context, db *DB, table string) int {
	t.Helper()
	var n int
	if err := db.SQL().QueryRowContext(ctx, `SELECT COUNT(1) FROM `+table).Scan(&n); err != nil {
		t.Fatalf("count %s: %v", table, err)
	}
	return n
}

// seedPanelBeforeP7 builds the schema production had at 0043 and puts one row
// in each family the migration must destroy, plus the node rows it must keep.
func seedPanelBeforeP7(t *testing.T, path string) {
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
		if name >= "0044" {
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
	seedP7LegacyRows(t, raw)
	seedP7NodeRows(t, raw)
}

func seedP7LegacyRows(t *testing.T, raw *sql.DB) {
	t.Helper()
	stmts := []string{
		`INSERT INTO sp_sites (id, name, domains, root, created_at, updated_at)
		 VALUES ('blog', 'Blog', '["blog.test"]', '/www/blog', 1, 1)`,
		`INSERT INTO sp_site_versions
		 (site_id, version, status, template, template_version, conf, sha256, actor, tool, created_at)
		 VALUES ('blog', 1, 'current', 'static', 1, 'server {}', 'sha', 'admin', 'site.create', 1)`,
		`INSERT INTO sp_site_certificates
		 (site_id, primary_domain, domains, status, updated_at)
		 VALUES ('blog', 'blog.test', '["blog.test"]', 'valid', 1)`,
		`INSERT INTO sp_site_backups (id, site_id, state, path, created_at)
		 VALUES ('bak_1', 'blog', 'ready', '/state/backups/bak_1.tar.gz', 1)`,
		`INSERT INTO sp_database_servers (id, engine, management_mode, created_at)
		 VALUES ('mariadb', 'mariadb', 'managed', 1)`,
		`INSERT INTO sp_databases (id, server_id, name, created_at)
		 VALUES ('mariadb:app', 'mariadb', 'app', 1)`,
		`INSERT INTO sp_site_databases (site_id, database_id, created_at)
		 VALUES ('blog', 'mariadb:app', 1)`,
		`INSERT INTO sp_database_server_backups
		 (server_id, database_name, backup_name, created_at, updated_at)
		 VALUES ('mariadb', 'app', 'bak_1', 1, 1)`,
		`INSERT INTO sp_appstore_installed
		 (id, version, build, version_dir, state, updated_at)
		 VALUES ('nginx', '1.0', 'b1', '/apps/nginx', 'running', 1)`,
		`INSERT INTO sp_cron_tasks (id, expr, command, created_at, updated_at)
		 VALUES ('nightly', '0 3 * * *', '/bin/true', 1, 1)`,
		`INSERT INTO jobs (id, kind, status, created_at)
		 VALUES ('job_1', 'site_backup', 'queued', 1)`,
		`INSERT INTO job_attempts (job_id, attempt, status) VALUES ('job_1', 1, 'queued')`,
		`INSERT INTO job_logs (job_id, seq, ts, line) VALUES ('job_1', 1, 1, 'hello')`,
	}
	for _, stmt := range stmts {
		if _, err := raw.Exec(stmt); err != nil {
			t.Fatalf("seed %q: %v", stmt[:40], err)
		}
	}
}

func seedP7NodeRows(t *testing.T, raw *sql.DB) {
	t.Helper()
	stmts := []string{
		`INSERT INTO nodes (node_id, name, created_at, updated_at)
		 VALUES ('nd_keep', 'keep', '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')`,
		`INSERT INTO panel_client_keys (client_id, name, created_at)
		 VALUES ('pk_keep', 'panel', '2026-01-01T00:00:00Z')`,
	}
	for _, stmt := range stmts {
		if _, err := raw.Exec(stmt); err != nil {
			t.Fatalf("seed node row: %v", err)
		}
	}
}
