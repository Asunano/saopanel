package agentcore

// P9-2 M-4 executor tests: an instance export plans the whole-instance command,
// an uploaded import plans the child's import verb, and a restore refuses a
// full-instance archive. No test runs a real dump or import.

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"saopanel/internal/core/databaserepo"
)

func TestDatabaseInstancePlanBuildsWholeInstanceDump(t *testing.T) {
	f := newDatabaseDumpFixture(t)
	srv := f.addServerWithSecret(t, "pg-main", databaserepo.EnginePostgreSQL,
		"postgres://backup:secret@127.0.0.1:5432/app")
	backup, err := f.repo.CreateBackup(context.Background(), databaserepo.Backup{
		ID: "bk_instance", ServerID: srv.ID, Name: "instance",
		Scope: databaserepo.BackupScopeInstance, State: databaserepo.BackupQueued,
	})
	if err != nil {
		t.Fatalf("seed instance backup: %v", err)
	}
	d := newDatabaseDumper(f.repo, f.root)
	d.lookPath = func(name string) (string, error) { return "/usr/bin/" + name, nil }
	d.stageSecret = func(string) (string, error) {
		path := filepath.Join(t.TempDir(), "pass")
		return path, os.WriteFile(path, []byte("secret"), 0o600)
	}
	spec := databaseDumpSpec{BackupID: backup.ID, ServerID: srv.ID,
		Operation: databaseExportOperation}
	raw, err := json.Marshal(spec)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	parsed, err := parseDatabaseInstanceDumpSpec(string(raw), srv.ID)
	if err != nil {
		t.Fatalf("parse instance spec: %v", err)
	}
	run, cleanup, err := d.planServer(context.Background(), parsed)
	if err != nil {
		t.Fatalf("plan instance: %v", err)
	}
	defer cleanup()
	if !run.AllDatabases || run.Engine != databaseDumpEnginePostgres {
		t.Fatalf("run = %+v, want all_databases postgres", run)
	}
	if run.Database != "" || !strings.HasSuffix(run.DumpBin, "pg_dumpall") {
		t.Fatalf("database/dumpbin = %q/%q, want empty/pg_dumpall", run.Database, run.DumpBin)
	}
	if run.Archive != filepath.Join(f.root, "state", "backups", "database", backup.ID+databaseArchiveSuffix) {
		t.Fatalf("archive = %q", run.Archive)
	}
	if run.Secret == "" || run.Host != "127.0.0.1" || run.Port != "5432" {
		t.Fatalf("credential/connection = %q %s:%s", run.Secret, run.Host, run.Port)
	}
}

func TestDatabaseInstancePlanRefusesSchemaRow(t *testing.T) {
	f := newDatabaseDumpFixture(t)
	srv := f.addServerWithSecret(t, "pg-main", databaserepo.EnginePostgreSQL,
		"postgres://backup:secret@127.0.0.1:5432/app")
	db := f.addDatabase(t, "app", srv.ID)
	backup := f.addReadyBackup(t, "bk_schema", db.ID)
	d := newDatabaseDumper(f.repo, f.root)
	_, _, err := d.planServer(context.Background(), databaseDumpSpec{
		BackupID: backup.ID, ServerID: srv.ID, Operation: databaseExportOperation,
	})
	if err == nil || !strings.Contains(err.Error(), "not an instance backup") {
		t.Fatalf("schema row accepted by instance planner: %v", err)
	}
}

func TestDatabaseUploadImportPlan(t *testing.T) {
	f := newDatabaseDumpFixture(t)
	srv := f.addServerWithSecret(t, "pg-main", databaserepo.EnginePostgreSQL,
		"postgres://backup:secret@127.0.0.1:5432/app")
	db := f.addDatabase(t, "app", srv.ID)
	dir, err := databaseImportDir(f.root)
	if err != nil {
		t.Fatalf("import dir: %v", err)
	}
	staged := filepath.Join(dir, "upload.sql")
	if err := os.WriteFile(staged, []byte("CREATE TABLE t (id int);\n"), 0o600); err != nil {
		t.Fatalf("write staged: %v", err)
	}
	d := newDatabaseDumper(f.repo, f.root)
	d.lookPath = func(name string) (string, error) { return "/usr/bin/" + name, nil }
	d.stageSecret = func(string) (string, error) {
		path := filepath.Join(t.TempDir(), "pass")
		return path, os.WriteFile(path, []byte("secret"), 0o600)
	}
	raw, err := json.Marshal(databaseImportSpec{
		DatabaseID: db.ID, Path: staged, Operation: databaseImportOperation,
	})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	spec, err := parseDatabaseImportSpec(string(raw), db.ID)
	if err != nil {
		t.Fatalf("parse import spec: %v", err)
	}
	run, cleanup, err := d.planUploadImport(context.Background(), spec)
	if err != nil {
		t.Fatalf("plan import: %v", err)
	}
	defer cleanup()
	if run.Operation != databaseImportOperation || run.Archive != staged ||
		run.Database != "app" || run.Staging != "" || run.AllDatabases {
		t.Fatalf("import run = %+v", run)
	}
	if run.Engine != databaseDumpEnginePostgres {
		t.Fatalf("engine = %q", run.Engine)
	}
}

func TestDatabaseUploadImportRefusesSQLiteAndEscapes(t *testing.T) {
	f := newDatabaseDumpFixture(t)
	srv := f.addServer(t, "lite", databaserepo.EngineSQLite, filepath.Join(f.root, "app.db"), "")
	db := f.addDatabase(t, "app", srv.ID)
	d := newDatabaseDumper(f.repo, f.root)
	dir, err := databaseImportDir(f.root)
	if err != nil {
		t.Fatalf("import dir: %v", err)
	}
	staged := filepath.Join(dir, "upload.sql")
	if err := os.WriteFile(staged, []byte("select 1;\n"), 0o600); err != nil {
		t.Fatalf("write staged: %v", err)
	}
	if _, _, err := d.planUploadImport(context.Background(), databaseImportSpec{
		DatabaseID: db.ID, Path: staged, Operation: databaseImportOperation,
	}); err == nil || !strings.Contains(err.Error(), "sqlite has no file import") {
		t.Fatalf("sqlite import = %v", err)
	}

	outside := filepath.Join(f.root, "state", "secrets", "dump.sql")
	if err := os.MkdirAll(filepath.Dir(outside), 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(outside, []byte("secret"), 0o600); err != nil {
		t.Fatalf("write outside: %v", err)
	}
	if _, ok := databaseImportArchive(f.root, outside); ok {
		t.Fatal("a file outside the import directory was accepted")
	}
}

func TestParseDatabaseImportSpec(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want string
	}{
		{"empty", "", "spec is empty"},
		{"unparsable", `{"path":`, "parse job spec"},
		{"missing database", `{"path":"/tmp/x.sql","operation":"import"}`, "no database_id"},
		{"missing path", `{"database_id":"app","operation":"import"}`, "no path"},
		{"wrong verb", `{"database_id":"app","path":"/tmp/x.sql","operation":"restore"}`,
			"operation must be"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := parseDatabaseImportSpec(c.raw, "app")
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("error = %v, want %q", err, c.want)
			}
			if !strings.HasPrefix(err.Error(), databaseImportLabel) {
				t.Fatalf("error = %v, want the %q prefix", err, databaseImportLabel)
			}
		})
	}
	if _, err := parseDatabaseImportSpec(
		`{"database_id":"other","path":"/tmp/x.sql","operation":"import"}`, "app"); err == nil {
		t.Fatal("an import row for another database was accepted")
	}
}

func TestDatabaseRestoreRefusesInstanceArchive(t *testing.T) {
	f := newDatabaseDumpFixture(t)
	srv := f.addServerWithSecret(t, "pg-main", databaserepo.EnginePostgreSQL,
		"postgres://backup:secret@127.0.0.1:5432/app")
	backup, err := f.repo.CreateBackup(context.Background(), databaserepo.Backup{
		ID: "bk_instance", ServerID: srv.ID, Name: "instance",
		Scope: databaserepo.BackupScopeInstance, State: databaserepo.BackupReady,
	})
	if err != nil {
		t.Fatalf("seed instance backup: %v", err)
	}
	d := newDatabaseDumper(f.repo, f.root)
	_, _, err = d.planRestore(context.Background(), databaseDumpSpec{
		BackupID: backup.ID, DatabaseID: "app", Operation: databaseRestoreOperation,
	})
	if err == nil || !strings.Contains(err.Error(), "full-instance archive") {
		t.Fatalf("instance archive restore = %v", err)
	}
}
