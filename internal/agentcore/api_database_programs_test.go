package agentcore

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"saopanel/internal/core/appstorerepo"
	"saopanel/internal/core/databaserepo"
	"saopanel/pkg/agentapi"
)

// TestAPIDatabaseProgramsList pins the join that makes the database page's
// primary model: a MariaDB app ledger row, the registry row of the same engine,
// its schema and one backup. A non-database app (alpha) must not appear.
func TestAPIDatabaseProgramsList(t *testing.T) {
	fx := newAppsFixture(t)
	fx.add(t, appstorerepo.Record{
		ID: "mariadb", Version: "11.4.2", Build: "sao-r1",
		VersionDir: "/opt/saopanel/apps/mariadb/11.4.2",
		State:      appstorerepo.Running,
		Unit:       "saopanel-mariadb.service",
	})
	fx.add(t, appstorerepo.Record{
		ID: "alpha", Version: "1.0.0", Build: "sao-r1",
		VersionDir: "/opt/saopanel/apps/alpha/1.0.0",
		State:      appstorerepo.Stopped,
	})
	srv, err := fx.s.dbrepo.CreateServer(context.Background(), databaserepo.Server{
		ID: "mariadb", Engine: databaserepo.EngineMariaDB, Name: "mariadb",
		Listen: "127.0.0.1:3306", ManagementMode: databaserepo.ManagementManaged,
		Version: "11.4.2",
	})
	if err != nil {
		t.Fatalf("create server: %v", err)
	}
	db, err := fx.s.dbrepo.CreateDatabase(context.Background(), databaserepo.Database{
		ID: srv.ID + ":app", ServerID: srv.ID, Name: "app", Charset: "utf8mb4",
	})
	if err != nil {
		t.Fatalf("create database: %v", err)
	}
	if _, err := fx.s.dbrepo.CreateBackup(context.Background(), databaserepo.Backup{
		ID: "bk_1", DatabaseID: db.ID, Name: "app-1", State: databaserepo.BackupReady,
	}); err != nil {
		t.Fatalf("create backup: %v", err)
	}

	rec := apiDo(t, fx.s, http.MethodGet, apiPathDatabasePrograms,
		apiTestToken, "req_programs_0001")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (%s)", rec.Code, rec.Body)
	}
	list := dataAs[agentapi.DatabaseProgramList](t, envelopeOf(t, rec))
	if len(list.Items) != 1 {
		t.Fatalf("items = %+v, want only the database program", list.Items)
	}
	got := list.Items[0]
	if got.ID != "mariadb" || got.Engine != "mariadb" || got.ServerID != "mariadb" {
		t.Fatalf("program identity = %+v", got)
	}
	if got.Version != "11.4.2" || got.State != "running" || got.Unit == "" {
		t.Fatalf("program install fields = %+v", got)
	}
	if got.Listen != "127.0.0.1:3306" {
		t.Fatalf("listen = %q, want the registry address", got.Listen)
	}
	if got.BackupCount != 1 {
		t.Fatalf("backup_count = %d, want 1", got.BackupCount)
	}
	if got.UptimeSeconds <= 0 {
		t.Fatalf("uptime_seconds = %d, want the running row's age", got.UptimeSeconds)
	}
}

// TestAPIDatabaseProgramsEmptyItemsAreArray: a node with no database program
// answers [], never null, and does not 404.
func TestAPIDatabaseProgramsEmptyItemsAreArray(t *testing.T) {
	fx := newAppsFixture(t)
	fx.add(t, appstorerepo.Record{
		ID: "alpha", Version: "1.0.0", Build: "sao-r1",
		VersionDir: "/opt/saopanel/apps/alpha/1.0.0",
		State:      appstorerepo.Stopped,
	})
	rec := apiDo(t, fx.s, http.MethodGet, apiPathDatabasePrograms,
		apiTestToken, "req_programs_0002")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (%s)", rec.Code, rec.Body)
	}
	list := dataAs[agentapi.DatabaseProgramList](t, envelopeOf(t, rec))
	if list.Items == nil || len(list.Items) != 0 {
		t.Fatalf("items = %v, want an empty array", list.Items)
	}
}

// TestAPIDatabaseProgramGet resolves by app id and answers 404 for a program the
// ledger does not hold.
func TestAPIDatabaseProgramGet(t *testing.T) {
	fx := newAppsFixture(t)
	fx.add(t, appstorerepo.Record{
		ID: "postgresql", Version: "16.3", Build: "sao-r1",
		VersionDir: "/opt/saopanel/apps/postgresql/16.3",
		State:      appstorerepo.Stopped,
		Unit:       "saopanel-postgresql.service",
	})
	rec := apiDo(t, fx.s, http.MethodGet, apiPathDatabasePrograms+"/postgresql",
		apiTestToken, "req_programs_0003")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (%s)", rec.Code, rec.Body)
	}
	got := dataAs[agentapi.DatabaseProgram](t, envelopeOf(t, rec))
	if got.ID != "postgresql" || got.Engine != "postgresql" {
		t.Fatalf("program = %+v", got)
	}
	rec = apiDo(t, fx.s, http.MethodGet, apiPathDatabasePrograms+"/mysql",
		apiTestToken, "req_programs_0004")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("unknown program status = %d, want 404", rec.Code)
	}
}

// TestAPIDatabaseProgramsUnlinkedProgramKeepsServerIDEmpty covers the honest
// half: an installed app with no matching registry row is still a card, but it
// has no management connection to claim.
func TestAPIDatabaseProgramsUnlinkedProgramKeepsServerIDEmpty(t *testing.T) {
	fx := newAppsFixture(t)
	fx.add(t, appstorerepo.Record{
		ID: "mariadb", Version: "11.4.2", Build: "sao-r1",
		VersionDir: "/opt/saopanel/apps/mariadb/11.4.2",
		State:      appstorerepo.Running,
	})
	rec := apiDo(t, fx.s, http.MethodGet, apiPathDatabasePrograms,
		apiTestToken, "req_programs_0005")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (%s)", rec.Code, rec.Body)
	}
	list := dataAs[agentapi.DatabaseProgramList](t, envelopeOf(t, rec))
	if len(list.Items) != 1 || list.Items[0].ServerID != "" {
		t.Fatalf("items = %+v, want one unlinked program", list.Items)
	}
}

// TestDatabaseProgramEngineIsNarrow: a client word that merely contains "sql"
// must not be classified as a database program.
func TestDatabaseProgramEngineIsNarrow(t *testing.T) {
	cases := []struct{ id, name, want string }{
		{"mariadb", "MariaDB", "mariadb"},
		{"mysql", "MySQL", "mariadb"},
		{"postgresql", "PostgreSQL", "postgresql"},
		{"pgadmin", "pgAdmin", ""},
		{"phpmyadmin", "phpMyAdmin", ""},
		{"nginx", "nginx", ""},
		{"sqlite", "SQLite", ""},
	}
	for _, c := range cases {
		if got := databaseProgramEngine(c.id, c.name); got != c.want {
			t.Errorf("databaseProgramEngine(%q,%q) = %q, want %q", c.id, c.name, got, c.want)
		}
	}
}

// TestDatabaseProgramDataSizeSkipsSymlinks keeps the walk from following a link
// out of the data tree.
func TestDatabaseProgramDataSizeSkipsSymlinks(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "ibdata1"), make([]byte, 1024), 0o600); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "outside.bin")
	if err := os.WriteFile(outside, make([]byte, 4096), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "link")); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	if got := databaseProgramDataSize(dir); got != 1024 {
		t.Fatalf("data size = %d, want 1024 (the link target is not counted)", got)
	}
}
