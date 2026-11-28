package site

// The two extra columns of the list page: how many backups a site has, and when
// its certificate expires.
//
// They are queries over two tables the site row does not own, so the cases that
// matter are the shapes a real panel meets - several sites, a site with no
// backup at all, one with several, a site with no certificate - plus the panel
// that predates the tables entirely, where "no rows" has to read as "none"
// rather than as a failure.

import (
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"saopanel/internal/core/store"
	"saopanel/internal/paths"
	sitemodel "saopanel/internal/site"
)

// newExtraDB opens a migrated database: the queries read the real schema, so
// the test would catch a column that migration 0018 or 0016 renamed.
func newExtraDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	return db.SQL()
}

func newExtraModule(db *sql.DB) *Module {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	return New(Deps{DB: db, Logger: logger})
}

func insertBackup(t *testing.T, db *sql.DB, id, siteID string) {
	t.Helper()
	insertBackupIn(t, db, id, siteID, sitemodel.BackupReady)
}

func insertBackupIn(t *testing.T, db *sql.DB, id, siteID, state string) {
	t.Helper()
	_, err := db.ExecContext(context.Background(), `INSERT INTO sp_site_backups
		(id, site_id, state, path, created_at) VALUES (?,?,?,?,?)`,
		id, siteID, state, "/backups/"+id+".tar.gz", time.Now().UnixMilli())
	if err != nil {
		t.Fatalf("insert backup %s: %v", id, err)
	}
}

// insertCert writes one certificate row. notAfter is in milliseconds, which is
// what the store writes; 0 means the row exists but has no expiry yet.
func insertCert(t *testing.T, db *sql.DB, siteID string, notAfter int64) {
	t.Helper()
	_, err := db.ExecContext(context.Background(), `INSERT INTO sp_site_certificates
		(site_id, primary_domain, domains, status, not_after, updated_at)
		VALUES (?,?,?,?,?,?)`,
		siteID, siteID+".example", `["`+siteID+`.example"]`, "valid", notAfter,
		time.Now().UnixMilli())
	if err != nil {
		t.Fatalf("insert certificate %s: %v", siteID, err)
	}
}

// TestExtrasAnswersEverySiteOnce is the ordinary page: three sites, two of them
// backed up, one certificate, and a site the database has never heard of.
//
// The deleted row is a tombstone the catalog keeps for the audit trail, and the
// failed one is still a row the detail page lists, so it counts: the column has
// to agree with the list the operator can open.
func TestExtrasAnswersEverySiteOnce(t *testing.T) {
	db := newExtraDB(t)
	insertBackup(t, db, "b1", "blog")
	insertBackup(t, db, "b2", "blog")
	insertBackupIn(t, db, "b4", "blog", sitemodel.BackupDeleted)
	insertBackup(t, db, "b3", "shop")
	insertBackupIn(t, db, "b5", "shop", sitemodel.BackupFailed)
	expiry := time.Now().Add(12 * 24 * time.Hour).UTC().Truncate(time.Second)
	insertCert(t, db, "blog", expiry.UnixMilli())

	got, err := newExtraModule(db).extras(context.Background(), []string{"blog", "shop", "empty"})
	if err != nil {
		t.Fatalf("extras: %v", err)
	}
	if len(got) != 3 {
		t.Fatalf("extras = %v, want one entry per site", got)
	}
	if v := got["blog"]; v.BackupCount != 2 || v.CertNotAfter != expiry.Unix() {
		t.Fatalf("blog = %+v, want 2 backups expiring %d", v, expiry.Unix())
	}
	if v := got["shop"]; v.BackupCount != 2 || v.CertNotAfter != 0 {
		t.Fatalf("shop = %+v, want 2 backups and no certificate", v)
	}
	// A site with nothing recorded is still part of the map: the page has a
	// row for it, and a missing key would render as "unknown" for a site whose
	// answer really is zero.
	if v, ok := got["empty"]; !ok || v.BackupCount != 0 || v.CertNotAfter != 0 {
		t.Fatalf("empty = %+v, present=%v; want zeroes", v, ok)
	}
}

// TestExtrasReadsACertificateWithoutExpiry: the certificate row can exist while
// not_after is still 0 or NULL. Neither is a 1970 expiry.
func TestExtrasReadsACertificateWithoutExpiry(t *testing.T) {
	db := newExtraDB(t)
	insertCert(t, db, "pending", 0)
	if _, err := db.ExecContext(context.Background(), `INSERT INTO sp_site_certificates
		(site_id, primary_domain, domains, status, not_after, updated_at)
		VALUES ('absent', 'absent.example', '[]', 'absent', NULL, ?)`,
		time.Now().UnixMilli()); err != nil {
		t.Fatalf("insert null expiry: %v", err)
	}

	got, err := newExtraModule(db).extras(context.Background(), []string{"pending", "absent"})
	if err != nil {
		t.Fatalf("extras: %v", err)
	}
	for _, id := range []string{"pending", "absent"} {
		if v := got[id]; v.CertNotAfter != 0 || v.BackupCount != 0 {
			t.Fatalf("%s = %+v, want no certificate", id, v)
		}
	}
}

// TestExtrasWireShape pins what the page reads: backup_count is always there,
// and a zero expiry is dropped rather than sent as 1970. The list tells "no
// certificate" from "this panel cannot answer" by which of the two is missing,
// so the tags are part of the contract.
func TestExtrasWireShape(t *testing.T) {
	b, err := json.Marshal(SiteExtra{BackupCount: 2})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if got := string(b); got != `{"backup_count":2}` {
		t.Fatalf("json = %s", got)
	}
	b, err = json.Marshal(SiteExtra{BackupCount: 2, CertNotAfter: 1735689600})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if got := string(b); got != `{"backup_count":2,"cert_not_after":1735689600}` {
		t.Fatalf("json = %s", got)
	}
}

// TestExtrasOnAnOldDatabase: a panel that has not run 0016/0018 yet has the
// tables missing, not empty, and the answer is an empty map: "this database
// cannot say", not a zero invented for every site.
func TestExtrasOnAnOldDatabase(t *testing.T) {
	db := newExtraDB(t)
	ctx := context.Background()
	m := newExtraModule(db)
	for _, table := range []string{"sp_site_backups", "sp_site_certificates"} {
		if _, err := db.ExecContext(ctx, "DROP TABLE "+table); err != nil {
			t.Fatalf("drop %s: %v", table, err)
		}
		got, err := m.extras(ctx, []string{"blog"})
		if err != nil {
			t.Fatalf("a missing %s must read as empty, not as an error: %v", table, err)
		}
		if len(got) != 0 {
			t.Fatalf("after dropping %s extras = %v, want an empty map", table, got)
		}
	}
}

// TestExtrasWithoutADatabase: the module can be built without one (see Deps),
// and then the answer is "unknown", not "zero backups".
func TestExtrasWithoutADatabase(t *testing.T) {
	got, err := New(Deps{}).extras(context.Background(), []string{"blog"})
	if err != nil {
		t.Fatalf("extras: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("extras = %v, want no answer", got)
	}
}

// TestExtrasKeepsRealFailures: only a missing table is silence. A database that
// cannot be read at all is a failure the caller has to see.
func TestExtrasKeepsRealFailures(t *testing.T) {
	db := newExtraDB(t)
	db.Close()
	if _, err := newExtraModule(db).extras(context.Background(), []string{"blog"}); err == nil {
		t.Fatal("a closed database was reported as 'no backups'")
	}
}

// TestListCarriesTheExtras: the two columns reach the page through List, and a
// failed aggregate does not take the rows down with it.
func TestListCarriesTheExtras(t *testing.T) {
	ctx := context.Background()
	db := newExtraDB(t)
	insertBackup(t, db, "b1", "blog")
	st := newFakeStore()
	st.rows["blog"] = sitemodel.Site{ID: "blog", Name: "博客"}
	st.rows["shop"] = sitemodel.Site{ID: "shop", Name: "商店"}

	m := New(Deps{Store: st, DB: db, ConfDir: paths.SiteConf(), WebRoot: paths.WWW(),
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	m.SetAgent(&fakeCaller{readCode: "nginx_missing"})

	res, err := m.List(ctx)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(res.Sites) != 2 {
		t.Fatalf("sites = %d, want 2", len(res.Sites))
	}
	if v := res.Extras["blog"]; v.BackupCount != 1 {
		t.Fatalf("blog extras = %+v, want 1 backup", v)
	}
	if v := res.Extras["shop"]; v.BackupCount != 0 {
		t.Fatalf("shop extras = %+v, want no backups", v)
	}

	// The same page with the aggregate broken: the rows survive, the columns
	// are simply unknown.
	db.Close()
	res, err = m.List(ctx)
	if err != nil {
		t.Fatalf("a failed aggregate failed the list: %v", err)
	}
	if len(res.Sites) != 2 || res.Extras != nil {
		t.Fatalf("sites = %d, extras = %v; want 2 sites and no extras", len(res.Sites), res.Extras)
	}
}
