package agentcore

// P9-2 M-4 tests for the database_backup cron task. The scope is fake, so no
// engine runs: the assertions are the catalogue row the task creates, the
// payload the dump executor would receive and the retention it applies.

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"saopanel/internal/core/databaserepo"
	"saopanel/internal/core/jobrepo"
	"saopanel/pkg/protocol"
)

func newCronDatabaseFixture(t *testing.T) (*databaseDumpFixture, *databaseCronBackup) {
	t.Helper()
	f := newDatabaseDumpFixture(t)
	d := newDatabaseDumper(f.repo, f.root)
	d.lookPath = func(name string) (string, error) { return "/usr/bin/" + name, nil }
	d.stageSecret = func(string) (string, error) {
		path := filepath.Join(t.TempDir(), "pass")
		return path, os.WriteFile(path, []byte("secret"), 0o600)
	}
	cb := &databaseCronBackup{
		root: f.root, repo: f.repo, dumper: d,
		log: slog.New(slog.NewTextHandler(io.Discard, nil)), now: time.Now,
	}
	return f, cb
}

// createArchiveScope is the fake child: it writes the dump file the executor
// hashes, and records the payload it was given.
func createArchiveScope(got *protocol.JobRun) cronScope {
	return func(_ context.Context, _ chan<- protocol.Frame, run protocol.JobRun) protocol.JobResult {
		*got = run
		if run.Database == nil {
			return protocol.JobResult{ID: run.ID, Code: "no_database"}
		}
		if err := os.MkdirAll(filepath.Dir(run.Database.Archive), 0o700); err != nil {
			return protocol.JobResult{ID: run.ID, Code: "mkdir", Msg: err.Error()}
		}
		if err := os.WriteFile(run.Database.Archive, []byte("dump"), 0o600); err != nil {
			return protocol.JobResult{ID: run.ID, Code: "write", Msg: err.Error()}
		}
		return protocol.JobResult{ID: run.ID, OK: true}
	}
}

func TestCronDatabaseBackupRunsOneSchemaDump(t *testing.T) {
	f, cb := newCronDatabaseFixture(t)
	srv := f.addServerWithSecret(t, "pg-main", databaserepo.EnginePostgreSQL,
		"postgres://backup:secret@127.0.0.1:5432/app")
	db := f.addDatabase(t, "app", srv.ID)
	var got protocol.JobRun
	cb.dumper.run = createArchiveScope(&got)
	jc := &JobContext{Job: jobrepo.Job{ID: "job_cron_db", Kind: string(KindCronRun), Target: "nightly"}}

	res := cb.run(context.Background(), jc, protocol.CronTask{
		Type: "database_backup", DatabaseID: db.ID, Keep: 3,
	})
	if !res.OK {
		t.Fatalf("cron database backup failed: %+v", res)
	}
	if got.Kind != string(KindDatabaseDump) || got.Database == nil {
		t.Fatalf("scope run = %+v", got)
	}
	if got.Database.Operation != "backup" ||
		got.Database.Database != "app" || got.Database.AllDatabases {
		t.Fatalf("payload = %+v", got.Database)
	}
	rows, err := f.repo.ListBackups(context.Background(), db.ID)
	if err != nil || len(rows) != 1 {
		t.Fatalf("catalogue = %+v, %v", rows, err)
	}
	if rows[0].State != databaserepo.BackupReady ||
		!strings.HasPrefix(rows[0].Name, cronDatabaseBackupNamePrefix) {
		t.Fatalf("catalogue row = %+v", rows[0])
	}
}

func TestCronDatabaseBackupRunsInstanceDump(t *testing.T) {
	f, cb := newCronDatabaseFixture(t)
	srv := f.addServerWithSecret(t, "pg-main", databaserepo.EnginePostgreSQL,
		"postgres://backup:secret@127.0.0.1:5432/app")
	var got protocol.JobRun
	cb.dumper.run = createArchiveScope(&got)
	jc := &JobContext{Job: jobrepo.Job{ID: "job_cron_instance", Kind: string(KindCronRun)}}

	// app_id is the installed program id and, by the P9-2 registrar, the server
	// id. A task may name only it.
	res := cb.run(context.Background(), jc, protocol.CronTask{
		Type: "database_backup", AppID: srv.ID, Keep: 2,
	})
	if !res.OK {
		t.Fatalf("instance cron failed: %+v", res)
	}
	if got.Database == nil || !got.Database.AllDatabases ||
		got.Database.Engine != databaseDumpEnginePostgres {
		t.Fatalf("instance payload = %+v", got.Database)
	}
	rows, err := f.repo.ListInstanceBackups(context.Background(), srv.ID)
	if err != nil || len(rows) != 1 {
		t.Fatalf("instance catalogue = %+v, %v", rows, err)
	}
	if rows[0].Scope != databaserepo.BackupScopeInstance || rows[0].DatabaseID != "" {
		t.Fatalf("instance row = %+v", rows[0])
	}
}

// seedOldCronBackups writes ready cron-named archives with real files, older
// than the run under test, so retention has something to prune.
func seedOldCronBackups(t *testing.T, f *databaseDumpFixture, databaseID, archDir string,
	ids ...string) {
	t.Helper()
	for _, id := range ids {
		path := filepath.Join(archDir, id+databaseArchiveSuffix)
		if err := os.WriteFile(path, []byte("old"), 0o600); err != nil {
			t.Fatalf("write old %s: %v", id, err)
		}
		time.Sleep(2 * time.Millisecond)
		if _, err := f.repo.CreateBackup(context.Background(), databaserepo.Backup{
			ID: id, DatabaseID: databaseID, Name: cronDatabaseBackupNamePrefix + "old",
			Path: path, State: databaserepo.BackupReady,
		}); err != nil {
			t.Fatalf("seed old cron %s: %v", id, err)
		}
	}
}
func TestCronDatabaseBackupPrunesOnlyItsOwnArchives(t *testing.T) {
	f, cb := newCronDatabaseFixture(t)
	srv := f.addServerWithSecret(t, "pg-main", databaserepo.EnginePostgreSQL,
		"postgres://backup:secret@127.0.0.1:5432/app")
	db := f.addDatabase(t, "app", srv.ID)
	archDir := filepath.Join(f.root, "state", "backups", "database")
	if err := os.MkdirAll(archDir, 0o700); err != nil {
		t.Fatalf("mkdir archive dir: %v", err)
	}
	// A manual archive must survive the schedule's retention.
	manualPath := filepath.Join(archDir, "manual.sql.gz")
	if err := os.WriteFile(manualPath, []byte("manual"), 0o600); err != nil {
		t.Fatalf("write manual: %v", err)
	}
	if _, err := f.repo.CreateBackup(context.Background(), databaserepo.Backup{
		ID: "bk_manual", DatabaseID: db.ID, Name: "manual", Path: manualPath,
		State: databaserepo.BackupReady,
	}); err != nil {
		t.Fatalf("seed manual backup: %v", err)
	}
	seedOldCronBackups(t, f, db.ID, archDir, "bk_cron_old1", "bk_cron_old2")
	var got protocol.JobRun
	cb.dumper.run = createArchiveScope(&got)
	jc := &JobContext{Job: jobrepo.Job{ID: "job_prune", Kind: string(KindCronRun)}}
	res := cb.run(context.Background(), jc, protocol.CronTask{
		Type: "database_backup", DatabaseID: db.ID, Keep: 1,
	})
	if !res.OK {
		t.Fatalf("cron backup failed: %+v", res)
	}
	rows, err := f.repo.ListBackups(context.Background(), db.ID)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	names := make([]string, 0, len(rows))
	for _, row := range rows {
		names = append(names, row.Name)
	}
	if len(rows) != 2 {
		t.Fatalf("rows after prune = %v, want the manual row and the new cron row", names)
	}
	for _, row := range rows {
		if row.Name == "manual" {
			if _, err := os.Stat(manualPath); err != nil {
				t.Fatalf("manual archive was removed: %v", err)
			}
			continue
		}
		if !strings.HasPrefix(row.Name, cronDatabaseBackupNamePrefix) {
			t.Fatalf("unexpected retained row %+v", row)
		}
	}
	for _, id := range []string{"bk_cron_old1", "bk_cron_old2"} {
		if _, err := os.Stat(filepath.Join(archDir, id+databaseArchiveSuffix)); !os.IsNotExist(err) {
			t.Fatalf("pruned archive %s still exists: %v", id, err)
		}
	}
}

func TestCronDatabaseBackupMissingTargetFails(t *testing.T) {
	_, cb := newCronDatabaseFixture(t)
	jc := &JobContext{Job: jobrepo.Job{ID: "job_missing", Kind: string(KindCronRun)}}
	res := cb.run(context.Background(), jc, protocol.CronTask{
		Type: "database_backup", DatabaseID: "ghost",
	})
	if res.OK || !strings.Contains(res.Msg, "database") {
		t.Fatalf("missing target result = %+v", res)
	}
}
