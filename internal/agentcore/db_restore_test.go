package agentcore

// P4d-5b executor tests. No test imports a real database: the restore
// executor's contract starts at the registry rows and ends at the scope payload,
// so every case here is a spec it refuses, a row it will not read, or the
// database_import run it hands the child.

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"saopanel/internal/core/databaserepo"
	"saopanel/internal/core/jobrepo"
	"saopanel/pkg/protocol"
)

// addBackupRow seeds one catalogue row with the state and path a case needs.
func (f *databaseDumpFixture) addBackupRow(t *testing.T, id, databaseID, path string,
	state databaserepo.BackupState) databaserepo.Backup {
	t.Helper()
	row, err := f.repo.CreateBackup(context.Background(), databaserepo.Backup{
		ID: id, DatabaseID: databaseID, Name: id, Path: path, State: state,
	})
	if err != nil {
		t.Fatalf("seed backup %s: %v", id, err)
	}
	return row
}

// addReadyBackup writes a real archive under state/backups/database and seeds
// the ready row that names it: the shape a restore accepts.
func (f *databaseDumpFixture) addReadyBackup(t *testing.T, id, databaseID string) databaserepo.Backup {
	t.Helper()
	dir := filepath.Join(f.root, "state", "backups", "database")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("mkdir archive dir: %v", err)
	}
	path := filepath.Join(dir, id+databaseSQLiteSuffix)
	if err := os.WriteFile(path, []byte("sqlite-bytes"), 0o600); err != nil {
		t.Fatalf("write archive %s: %v", id, err)
	}
	return f.addBackupRow(t, id, databaseID, path, databaserepo.BackupReady)
}

// restoreSpec is the parsed spec of one restore row.
func restoreSpec(backupID, databaseID string) databaseDumpSpec {
	return databaseDumpSpec{
		BackupID: backupID, DatabaseID: databaseID, Operation: databaseRestoreOperation,
	}
}

// restoreJob is the job row the executor receives.
func restoreJob(id, target, backupID string) *JobContext {
	return &JobContext{Job: jobrepo.Job{
		ID: id, Kind: string(KindDatabaseImport), Target: target,
		SpecJSON: fmt.Sprintf(`{"backup_id":%q,"database_id":%q,"operation":"restore"}`,
			backupID, target),
	}}
}

func TestParseDatabaseRestoreSpec(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want string
	}{
		{"empty", "", "spec is empty"},
		{"unparsable", `{"backup_id":`, "parse job spec"},
		{"missing backup", `{"database_id":"app","operation":"restore"}`, "no backup_id"},
		{"missing database", `{"backup_id":"bk_1","operation":"restore"}`, "no database_id"},
		{"path separator", `{"backup_id":"../bk","database_id":"app","operation":"restore"}`,
			"path separator"},
		{"traversal", `{"backup_id":"..","database_id":"app","operation":"restore"}`, "not an id"},
		{"wrong verb", `{"backup_id":"bk_1","database_id":"app","operation":"dump"}`,
			"operation must be"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := parseDatabaseRestoreSpec(c.raw, "app")
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("error = %v, want it to contain %q", err, c.want)
			}
			// The label is the restore executor's, so a log line says which half
			// of the job family refused the row.
			if !strings.HasPrefix(err.Error(), databaseRestoreLabel) {
				t.Fatalf("error = %v, want the %q prefix", err, databaseRestoreLabel)
			}
		})
	}
	if _, err := parseDatabaseRestoreSpec(
		`{"backup_id":"bk_1","database_id":"other","operation":"restore"}`, "app"); err == nil {
		t.Fatal("a restore row for another database was accepted")
	}
}

// TestDatabaseRestoreExecutorPayload runs the executor with a fake child: the
// scope run must be a database_import whose payload reads the recorded archive
// and keeps the pre-restore safety copy next to it.
func TestDatabaseRestoreExecutorPayload(t *testing.T) {
	f := newDatabaseDumpFixture(t)
	source := filepath.Join(f.root, "app.db")
	srv := f.addServer(t, "litedb", databaserepo.EngineSQLite, source, "")
	db := f.addDatabase(t, "app", srv.ID)
	backup := f.addReadyBackup(t, "bk_r1", db.ID)
	d := newDatabaseDumper(f.repo, f.root)
	var got protocol.JobRun
	d.run = func(_ context.Context, _ chan<- protocol.Frame, run protocol.JobRun) protocol.JobResult {
		got = run
		return protocol.JobResult{ID: run.ID, OK: true}
	}
	if _, err := d.executeRestore(context.Background(), restoreJob("job_r1", db.ID, backup.ID)); err != nil {
		t.Fatalf("execute restore: %v", err)
	}
	if got.ID != "job_r1" || got.Kind != string(KindDatabaseImport) || got.Database == nil {
		t.Fatalf("scope run = %+v", got)
	}
	payload := got.Database
	if payload.Operation != databaseRestoreOperation {
		t.Fatalf("operation = %q, want %q", payload.Operation, databaseRestoreOperation)
	}
	if payload.Archive != backup.Path || payload.Staging != backup.Path+databaseSafetySuffix {
		t.Fatalf("archive/staging = %q/%q, want the row's path and its safety copy",
			payload.Archive, payload.Staging)
	}
	if payload.SQLite != source {
		t.Fatalf("sqlite source = %q, want %q", payload.SQLite, source)
	}
	// A dump's options mean nothing to an import and must not leak into it.
	if payload.Prefix != "" || payload.PublishUser != "" || payload.Keep != 0 {
		t.Fatalf("dump-only options survived: %+v", payload)
	}
	// The catalogue row is not a participant: a restore reads it, and a ready
	// archive stays ready.
	stored, err := f.repo.GetBackup(context.Background(), backup.ID)
	if err != nil || stored.State != databaserepo.BackupReady {
		t.Fatalf("catalogue row after restore = %+v, %v", stored, err)
	}
}

// TestDatabaseRestoreExecutorChildFailure keeps the child's message as the job
// error and leaves the row alone.
func TestDatabaseRestoreExecutorChildFailure(t *testing.T) {
	f := newDatabaseDumpFixture(t)
	srv := f.addServer(t, "litedb", databaserepo.EngineSQLite, filepath.Join(f.root, "app.db"), "")
	db := f.addDatabase(t, "app", srv.ID)
	backup := f.addReadyBackup(t, "bk_r2", db.ID)
	d := newDatabaseDumper(f.repo, f.root)
	d.run = func(_ context.Context, _ chan<- protocol.Frame, run protocol.JobRun) protocol.JobResult {
		return protocol.JobResult{ID: run.ID, Code: "database_restore_failed",
			Msg: "sqlite restore: disk full"}
	}
	_, err := d.executeRestore(context.Background(), restoreJob("job_r2", db.ID, backup.ID))
	if err == nil || !strings.Contains(err.Error(), "disk full") {
		t.Fatalf("execute error = %v, want the child's message", err)
	}
	stored, err := f.repo.GetBackup(context.Background(), backup.ID)
	if err != nil || stored.State != databaserepo.BackupReady {
		t.Fatalf("catalogue row after a failed restore = %+v, %v", stored, err)
	}
}

// TestDatabaseRestorePlanRefuses covers every row the planner will not turn into
// a scope: the wrong schema, a row that is not ready, a path outside the archive
// directory and a file that is gone.
func TestDatabaseRestorePlanRefuses(t *testing.T) {
	f := newDatabaseDumpFixture(t)
	srv := f.addServer(t, "litedb", databaserepo.EngineSQLite, filepath.Join(f.root, "app.db"), "")
	db := f.addDatabase(t, "app", srv.ID)
	ready := f.addReadyBackup(t, "bk_ready", db.ID)
	d := newDatabaseDumper(f.repo, f.root)
	ctx := context.Background()

	if _, _, err := d.planRestore(ctx, restoreSpec(ready.ID, "other")); err == nil ||
		!strings.Contains(err.Error(), "belongs to") {
		t.Fatalf("another schema's backup = %v", err)
	}
	f.addBackupRow(t, "bk_queued", db.ID, ready.Path, databaserepo.BackupQueued)
	if _, _, err := d.planRestore(ctx, restoreSpec("bk_queued", db.ID)); err == nil ||
		!strings.Contains(err.Error(), "not ready") {
		t.Fatalf("queued backup = %v", err)
	}
	outside := filepath.Join(f.root, "state", "secrets", "bk_outside.sql.gz")
	if err := os.MkdirAll(filepath.Dir(outside), 0o700); err != nil {
		t.Fatalf("mkdir secrets: %v", err)
	}
	if err := os.WriteFile(outside, []byte("secret"), 0o600); err != nil {
		t.Fatalf("write outside file: %v", err)
	}
	f.addBackupRow(t, "bk_outside", db.ID, outside, databaserepo.BackupReady)
	if _, _, err := d.planRestore(ctx, restoreSpec("bk_outside", db.ID)); err == nil ||
		!strings.Contains(err.Error(), "outside the database archive directory") {
		t.Fatalf("path escape = %v", err)
	}
	if err := os.Remove(ready.Path); err != nil {
		t.Fatalf("remove archive: %v", err)
	}
	if _, _, err := d.planRestore(ctx, restoreSpec(ready.ID, db.ID)); err == nil {
		t.Fatal("a restore planned from a missing archive")
	}
}

// TestDatabaseRestorePlanResolvesImportClient pins the postgres payload: a
// restore needs psql for the archive and pg_dump for the safety copy, and the
// connection comes from the stored DSN, never from the spec.
func TestDatabaseRestorePlanResolvesImportClient(t *testing.T) {
	f := newDatabaseDumpFixture(t)
	srv := f.addServerWithSecret(t, "pg-main", databaserepo.EnginePostgreSQL,
		"postgres://saopanel:pw@127.0.0.1:5432/app")
	db := f.addDatabase(t, "app", srv.ID)
	backup := f.addReadyBackup(t, "bk_pg", db.ID)
	d := newDatabaseDumper(f.repo, f.root)
	d.lookPath = func(name string) (string, error) { return "/usr/bin/" + name, nil }
	d.stageSecret = func(string) (string, error) { return filepath.Join(f.root, "secret.pass"), nil }

	run, cleanup, err := d.planRestore(context.Background(), restoreSpec(backup.ID, db.ID))
	defer cleanup()
	if err != nil {
		t.Fatalf("plan restore: %v", err)
	}
	if run.ImportBin != "/usr/bin/psql" || run.DumpBin != "/usr/bin/pg_dump" {
		t.Fatalf("clients = %q/%q", run.ImportBin, run.DumpBin)
	}
	if run.Host != "127.0.0.1" || run.Port != "5432" || run.User != "saopanel" ||
		run.Database != "app" {
		t.Fatalf("connection = %+v", run)
	}
	if run.Operation != databaseRestoreOperation || run.Archive != backup.Path ||
		run.Staging != backup.Path+databaseSafetySuffix {
		t.Fatalf("payload = %+v", run)
	}
	if run.Secret != filepath.Join(f.root, "secret.pass") {
		t.Fatalf("secret = %q", run.Secret)
	}
}

// TestDatabaseRestoreSpecIsJSON pins the wire shape the panel and the executor
// share: three fields, the same names the dump spec uses.
func TestDatabaseRestoreSpecIsJSON(t *testing.T) {
	raw, err := json.Marshal(restoreSpec("bk_1", "app"))
	if err != nil {
		t.Fatalf("marshal spec: %v", err)
	}
	if string(raw) != `{"backup_id":"bk_1","database_id":"app","operation":"restore"}` {
		t.Fatalf("spec = %s", raw)
	}
}
