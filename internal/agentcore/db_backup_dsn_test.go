package agentcore

// P4d-5 tests for the credential/archive half: DSN parsing, the staged password
// and the archive path each engine produces. No test contacts a database.

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"saopanel/internal/core/databaserepo"
)

// TestDatabaseDumpPlanMariaDB pins the driver-form DSN path: host, port, user,
// database, the PATH client and a 0600 staged password.
func TestDatabaseDumpPlanMariaDB(t *testing.T) {
	f := newDatabaseDumpFixture(t)
	srv := f.addServerWithSecret(t, "mdb", databaserepo.EngineMariaDB,
		"backup:secret@tcp(127.0.0.1:3307)/appdb")
	db := f.addDatabase(t, "app", srv.ID)
	backup := f.addBackup(t, db.ID)
	d := newDatabaseDumper(f.repo, f.root)
	d.lookPath = func(name string) (string, error) {
		if name == "mariadb-dump" {
			return "/usr/bin/mariadb-dump", nil
		}
		return "", os.ErrNotExist
	}

	run, cleanup, err := f.planFor(t, d, databaseDumpSpec{
		BackupID: backup.ID, DatabaseID: db.ID, Operation: databaseDumpOperation,
	})
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	defer cleanup()
	if run.Engine != "mysql" || run.Operation != "backup" || run.SourceID != srv.ID ||
		run.Host != "127.0.0.1" || run.Port != "3307" || run.User != "backup" ||
		run.Database != "appdb" || run.DumpBin != "/usr/bin/mariadb-dump" {
		t.Fatalf("run = %+v", run)
	}
	wantArchive := filepath.Join(f.root, "state", "backups", "database", backup.ID+".sql.gz")
	if run.Archive != wantArchive || run.Staging != wantArchive+".tmp" ||
		run.Prefix != databaseDumpPrefix || run.PublishUser != databaseDumpPublishUser {
		t.Fatalf("archive fields = %+v", run)
	}
	info, err := os.Stat(run.Secret)
	if err != nil {
		t.Fatalf("staged secret: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("secret mode = %04o, want 0600", info.Mode().Perm())
	}
	if raw, err := os.ReadFile(run.Secret); err != nil || string(raw) != "secret" {
		t.Fatalf("secret content = %q, err %v", raw, err)
	}
	secret := run.Secret
	cleanup()
	if _, err := os.Stat(secret); !os.IsNotExist(err) {
		t.Fatalf("staged secret survived cleanup: %v", err)
	}
}

// TestDatabaseDumpPlanPostgres pins pgx parsing and the postgres wire engine.
func TestDatabaseDumpPlanPostgres(t *testing.T) {
	f := newDatabaseDumpFixture(t)
	srv := f.addServerWithSecret(t, "pg", databaserepo.EnginePostgreSQL,
		"postgres://backup:secret@127.0.0.1:5433/appdb")
	db := f.addDatabase(t, "app", srv.ID)
	backup := f.addBackup(t, db.ID)
	d := newDatabaseDumper(f.repo, f.root)
	d.lookPath = func(string) (string, error) { return "/usr/bin/pg_dump", nil }

	run, cleanup, err := f.planFor(t, d, databaseDumpSpec{
		BackupID: backup.ID, DatabaseID: db.ID, Operation: databaseDumpOperation,
	})
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	defer cleanup()
	if run.Engine != "postgres" || run.Host != "127.0.0.1" || run.Port != "5433" ||
		run.User != "backup" || run.Database != "appdb" || run.DumpBin != "/usr/bin/pg_dump" {
		t.Fatalf("run = %+v", run)
	}
	if run.Secret == "" {
		t.Fatal("postgres plan has no staged password file")
	}
}

// TestDatabaseDumpPlanSQLite uses the listen fallback: a sqlite row names its
// file, needs no client binary and gets the .sqlite archive extension.
func TestDatabaseDumpPlanSQLite(t *testing.T) {
	f := newDatabaseDumpFixture(t)
	source := filepath.Join(f.root, "state", "app.db")
	if err := os.WriteFile(source, []byte("sqlite"), 0o600); err != nil {
		t.Fatalf("write sqlite file: %v", err)
	}
	srv := f.addServer(t, "litedb", databaserepo.EngineSQLite, source, "")
	db := f.addDatabase(t, "app", srv.ID)
	backup := f.addBackup(t, db.ID)
	d := newDatabaseDumper(f.repo, f.root)
	d.lookPath = func(string) (string, error) { return "", os.ErrNotExist }

	run, cleanup, err := f.planFor(t, d, databaseDumpSpec{
		BackupID: backup.ID, DatabaseID: db.ID, Operation: databaseDumpOperation,
	})
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	defer cleanup()
	if run.Engine != "sqlite" || run.SQLite != source || run.Secret != "" ||
		!strings.HasSuffix(run.Archive, ".sqlite") {
		t.Fatalf("run = %+v", run)
	}
}

// TestDatabaseDumpPlanRejectsRows covers the two planning failures a client
// must be able to read in the job message.
func TestDatabaseDumpPlanRejectsRows(t *testing.T) {
	f := newDatabaseDumpFixture(t)
	d := newDatabaseDumper(f.repo, f.root)
	d.lookPath = func(string) (string, error) { return "/usr/bin/mariadb-dump", nil }

	// An engine the registry's Valid set does not include, inserted raw: a
	// migrated row is the realistic way this happens.
	now := time.Now().UnixMilli()
	if _, err := f.db.SQL().ExecContext(context.Background(), `INSERT INTO sp_database_servers
			(id, node_id, engine, name, listen, management_mode, version, secret_ref,
			 resource_version, created_at, updated_at)
		VALUES (?,?,?,?,?,?,?,?,1,?,?)`,
		"legacy", "n_dump", "mysql", "Legacy", "127.0.0.1:3306", "adopted", "", "", now, now); err != nil {
		t.Fatalf("seed legacy server: %v", err)
	}
	db := f.addDatabase(t, "legacy-app", "legacy")
	backup := f.addBackup(t, db.ID)
	_, _, err := f.planFor(t, d, databaseDumpSpec{
		BackupID: backup.ID, DatabaseID: db.ID, Operation: databaseDumpOperation,
	})
	if err == nil || !strings.Contains(err.Error(), "engine \"mysql\" is not supported") {
		t.Fatalf("unsupported engine error = %v", err)
	}

	// mariadb with no stored DSN is a planning failure, not a scope that dies.
	srv := f.addServer(t, "nod", databaserepo.EngineMariaDB, "127.0.0.1:3306", "")
	noDSN := f.addDatabase(t, "nod-app", srv.ID)
	backup = f.addBackup(t, noDSN.ID)
	_, _, err = f.planFor(t, d, databaseDumpSpec{
		BackupID: backup.ID, DatabaseID: noDSN.ID, Operation: databaseDumpOperation,
	})
	if err == nil || !strings.Contains(err.Error(), "no stored admin DSN") {
		t.Fatalf("missing DSN error = %v", err)
	}
}

// TestParseMariaDBDSN pins both accepted forms and that the failure text does
// not echo the password.
func TestParseMariaDBDSN(t *testing.T) {
	cfg, err := parseMariaDBDSN("backup:secret@tcp(db:3307)/appdb")
	if err != nil || cfg.User != "backup" || cfg.Passwd != "secret" ||
		cfg.Addr != "db:3307" || cfg.DBName != "appdb" {
		t.Fatalf("driver form = %+v, err %v", cfg, err)
	}
	cfg, err = parseMariaDBDSN("mysql://backup:secret@db:3307/appdb")
	if err != nil || cfg.Addr != "db:3307" || cfg.DBName != "appdb" {
		t.Fatalf("url form = %+v, err %v", cfg, err)
	}
	_, err = parseMariaDBDSN("not a dsn with secret")
	if err == nil || strings.Contains(err.Error(), "secret") {
		t.Fatalf("bad DSN error = %v, want no secret in it", err)
	}
}

func TestSQLitePathFromDSN(t *testing.T) {
	cases := []struct {
		dsn  string
		want string
		ok   bool
	}{
		{"/var/lib/saopanel/app.db", "/var/lib/saopanel/app.db", true},
		{"sqlite:///var/lib/saopanel/app.db", "/var/lib/saopanel/app.db", true},
		{"file:/var/lib/saopanel/app.db?mode=ro", "/var/lib/saopanel/app.db", true},
		{"relative/app.db", "", false},
	}
	for _, c := range cases {
		got, ok := sqlitePathFromDSN(c.dsn)
		if got != c.want || ok != c.ok {
			t.Errorf("sqlitePathFromDSN(%q) = %q,%v want %q,%v", c.dsn, got, ok, c.want, c.ok)
		}
	}
}
