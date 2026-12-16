package store

// P3a tests for migrations/node/0003_site_audit.sql and
// 0004_site_certificates_backups.sql. 0003 closes the two audit columns P2 left
// behind (a writer needs them for the approval/request trace); 0004 adds the
// certificate and backup tables the P3a read endpoints query. Both are shape
// tests against a real agent database: P3a does not import panel rows, so the
// fresh-install path is the only path that matters.

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

// p3Column is the subset of PRAGMA table_info one assertion needs: declared
// type, NOT NULL, the SQL literal of the default and the primary-key position.
type p3Column struct {
	typ     string
	notNull bool
	dflt    string
	pk      int
}

func p3Columns(t *testing.T, ctx context.Context, db *DB, table string) map[string]p3Column {
	t.Helper()
	rows, err := db.SQL().QueryContext(ctx, fmt.Sprintf(`PRAGMA table_info(%s)`, table))
	if err != nil {
		t.Fatalf("table_info(%s): %v", table, err)
	}
	defer rows.Close()

	out := map[string]p3Column{}
	for rows.Next() {
		var (
			cid     int
			name    string
			typ     string
			notNull int
			dflt    any
			pk      int
		)
		if err := rows.Scan(&cid, &name, &typ, &notNull, &dflt, &pk); err != nil {
			t.Fatalf("scan table_info(%s): %v", table, err)
		}
		out[name] = p3Column{typ: typ, notNull: notNull != 0, dflt: p3Literal(dflt), pk: pk}
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate table_info(%s): %v", table, err)
	}
	return out
}

// p3Literal renders a SQL default the way table_info stores it ("”" for the
// empty string, "'[]'" for the JSON array, "0" for an integer) and strips the
// quoting so a test can compare against the value it means.
func p3Literal(v any) string {
	raw := ""
	switch s := v.(type) {
	case nil:
		return ""
	case string:
		raw = s
	case []byte:
		raw = string(s)
	default:
		return fmt.Sprint(s)
	}
	if len(raw) >= 2 && strings.HasPrefix(raw, "'") && strings.HasSuffix(raw, "'") {
		return raw[1 : len(raw)-1]
	}
	return raw
}

func p3AssertMigrationApplied(t *testing.T, ctx context.Context, db *DB, name string) {
	t.Helper()
	var applied int
	if err := db.SQL().QueryRowContext(ctx,
		`SELECT COUNT(1) FROM schema_migrations WHERE version = ?`, name).Scan(&applied); err != nil {
		t.Fatalf("lookup %s: %v", name, err)
	}
	if applied != 1 {
		t.Fatalf("%s applied %d times, want 1", name, applied)
	}
}

// TestNodeP3AuditMigrationColumns pins 0003: both columns exist as TEXT NOT NULL
// DEFAULT ” so the rows P2 already wrote stay valid without a backfill, and the
// (client_id, node_id, approval_jti) index is the lookup that reconciles the
// chain against approval_consumed.
func TestNodeP3AuditMigrationColumns(t *testing.T) {
	db := openNodeForTest(t)
	ctx := context.Background()
	cols := p3Columns(t, ctx, db, "audit_logs")

	for _, name := range []string{"approval_jti", "request_id"} {
		col, ok := cols[name]
		if !ok {
			t.Fatalf("audit_logs.%s missing", name)
		}
		if col.typ != "TEXT" || !col.notNull || col.dflt != "" {
			t.Errorf("audit_logs.%s = %+v, want TEXT NOT NULL DEFAULT ''", name, col)
		}
	}
	if got := p3Columns(t, ctx, db, "audit_logs")["id"].pk; got != 1 {
		t.Errorf("audit_logs.id pk = %d, want 1", got)
	}

	// A row written by P2's shape must still insert, and the defaults must be
	// the empty string rather than NULL (every reader compares strings).
	if _, err := db.SQL().ExecContext(ctx,
		`INSERT INTO audit_logs (ts, event, hash) VALUES ('2026-12-01T00:00:00Z', 'file.write', 'h1')`); err != nil {
		t.Fatalf("insert legacy audit row: %v", err)
	}
	var jti, requestID string
	if err := db.SQL().QueryRowContext(ctx,
		`SELECT approval_jti, request_id FROM audit_logs WHERE hash = 'h1'`).Scan(&jti, &requestID); err != nil {
		t.Fatalf("read audit defaults: %v", err)
	}
	if jti != "" || requestID != "" {
		t.Errorf("audit defaults = %q/%q, want empty", jti, requestID)
	}

	if got := p3IndexColumns(t, ctx, db, "idx_audit_logs_approval"); fmt.Sprint(got) != "[client_id node_id approval_jti]" {
		t.Errorf("idx_audit_logs_approval = %v", got)
	}
	p3AssertMigrationApplied(t, ctx, db, "0003_site_audit.sql")
}

// p3IndexColumns returns the indexed columns in index order.
func p3IndexColumns(t *testing.T, ctx context.Context, db *DB, index string) []string {
	t.Helper()
	rows, err := db.SQL().QueryContext(ctx,
		fmt.Sprintf(`PRAGMA index_info(%s)`, index))
	if err != nil {
		t.Fatalf("index_info(%s): %v", index, err)
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var (
			seqno, cid int
			name       string
		)
		if err := rows.Scan(&seqno, &cid, &name); err != nil {
			t.Fatalf("scan index_info(%s): %v", index, err)
		}
		out = append(out, name)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate index_info(%s): %v", index, err)
	}
	return out
}

// TestNodeP3CertificateBackupTables pins 0004's two tables: one certificate per
// site keyed by site_id, a backup catalogue keyed by a locally minted id, and
// node_id as a real NOT NULL column with no default.
func TestNodeP3CertificateBackupTables(t *testing.T) {
	db := openNodeForTest(t)
	ctx := context.Background()

	for _, name := range []string{"sp_site_certificates", "sp_site_backups"} {
		assertNodeTable(t, ctx, db, name)
		assertNoNodeForeignKeys(t, ctx, db, name)
	}

	cert := p3Columns(t, ctx, db, "sp_site_certificates")
	if cert["site_id"].pk != 1 {
		t.Errorf("sp_site_certificates.site_id pk = %d, want 1", cert["site_id"].pk)
	}
	for _, name := range []string{"node_id", "primary_domain", "status", "updated_at"} {
		if !cert[name].notNull {
			t.Errorf("sp_site_certificates.%s is nullable, want NOT NULL", name)
		}
	}
	if cert["node_id"].dflt != "" {
		t.Errorf("sp_site_certificates.node_id default = %q, want none", cert["node_id"].dflt)
	}
	if cert["domains"].dflt != "[]" || cert["domains"].typ != "TEXT" {
		t.Errorf("sp_site_certificates.domains = %+v, want TEXT DEFAULT '[]'", cert["domains"])
	}
	if cert["updated_at"].typ != "INTEGER" {
		t.Errorf("sp_site_certificates.updated_at type = %q, want INTEGER ms", cert["updated_at"].typ)
	}

	backup := p3Columns(t, ctx, db, "sp_site_backups")
	if backup["id"].pk != 1 {
		t.Errorf("sp_site_backups.id pk = %d, want 1", backup["id"].pk)
	}
	for _, name := range []string{"id", "site_id", "node_id", "state", "path", "created_at"} {
		if !backup[name].notNull {
			t.Errorf("sp_site_backups.%s is nullable, want NOT NULL", name)
		}
	}
	for _, name := range []string{"finished_at", "deleted_at", "approval_id"} {
		if backup[name].notNull {
			t.Errorf("sp_site_backups.%s is NOT NULL, want nullable", name)
		}
	}
	if backup["db_included"].dflt != "0" || backup["db_included"].typ != "INTEGER" {
		t.Errorf("sp_site_backups.db_included = %+v, want INTEGER DEFAULT 0", backup["db_included"])
	}
}

func TestNodeP3BackupIndexes(t *testing.T) {
	db := openNodeForTest(t)
	ctx := context.Background()
	for index, want := range map[string]string{
		"idx_sp_site_backups_site_created":  "[site_id created_at]",
		"idx_sp_site_backups_state_created": "[state created_at]",
	} {
		if got := fmt.Sprint(p3IndexColumns(t, ctx, db, index)); got != want {
			t.Errorf("%s = %s, want %s", index, got, want)
		}
	}
}

// TestNodeP3CertificateOnePerSite proves the primary key in behaviour: a second
// certificate for the same site is rejected, the same site under another node
// is still the same row.
func TestNodeP3CertificateOnePerSite(t *testing.T) {
	db := openNodeForTest(t)
	ctx := context.Background()
	insert := func(siteID string) error {
		_, err := db.SQL().ExecContext(ctx,
			`INSERT INTO sp_site_certificates
			   (site_id, node_id, primary_domain, status, updated_at)
			 VALUES (?, 'n_test', 'a.example.com', 'pending', 1000)`, siteID)
		return err
	}
	if err := insert("blog"); err != nil {
		t.Fatalf("insert first certificate: %v", err)
	}
	if err := insert("blog"); err == nil {
		t.Fatal("second certificate for one site accepted, want primary-key violation")
	}
	if err := insert("shop"); err != nil {
		t.Fatalf("insert certificate for another site: %v", err)
	}
}

// TestNodeP3BackupDefaults inserts the minimum a writer supplies and checks the
// rest: node_id has no default (a writer must say which node owns the row), the
// hashes and counters default to empty/zero, and db_included defaults to 0.
func TestNodeP3BackupDefaults(t *testing.T) {
	db := openNodeForTest(t)
	ctx := context.Background()

	if _, err := db.SQL().ExecContext(ctx,
		`INSERT INTO sp_site_backups
		   (id, site_id, node_id, state, path, created_at)
		 VALUES ('bak1', 'blog', 'n_test', 'ready', '/srv/backups/blog/bak1.tar.gz', 1000)`); err != nil {
		t.Fatalf("insert minimal backup: %v", err)
	}
	var (
		siteJSON, conf, sha, cfgSHA, filesSHA, message, actor, tool string
		size, filesCount, dbIncluded                                int
	)
	if err := db.SQL().QueryRowContext(ctx,
		`SELECT site_json, conf, sha256, config_sha256, files_sha256, message,
		        actor, tool, size_bytes, files_count, db_included
		   FROM sp_site_backups WHERE id = 'bak1'`).Scan(
		&siteJSON, &conf, &sha, &cfgSHA, &filesSHA, &message,
		&actor, &tool, &size, &filesCount, &dbIncluded); err != nil {
		t.Fatalf("read backup defaults: %v", err)
	}
	if siteJSON != "{}" || conf != "" || sha != "" || cfgSHA != "" || filesSHA != "" {
		t.Errorf("backup text defaults = %q %q %q %q %q", siteJSON, conf, sha, cfgSHA, filesSHA)
	}
	if size != 0 || filesCount != 0 || dbIncluded != 0 || message != "" || actor != "" || tool != "" {
		t.Errorf("backup numeric defaults = %d %d %d %q %q %q",
			size, filesCount, dbIncluded, message, actor, tool)
	}

	if _, err := db.SQL().ExecContext(ctx,
		`INSERT INTO sp_site_backups (id, site_id, state, path, created_at)
		 VALUES ('bak2', 'blog', 'ready', '/srv/backups/blog/bak2.tar.gz', 1000)`); err == nil {
		t.Fatal("backup without node_id accepted, want NOT NULL violation")
	}
}

// TestNodeP3MigrationsAreIdempotent reopens the file: 0003 and 0004 must be
// recorded once each, not replayed because IF NOT EXISTS made a second run
// invisible (0003's ALTER TABLE would fail on a replay anyway).
func TestNodeP3MigrationsAreIdempotent(t *testing.T) {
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

	p3AssertMigrationApplied(t, ctx, second, "0003_site_audit.sql")
	p3AssertMigrationApplied(t, ctx, second, "0004_site_certificates_backups.sql")
}
