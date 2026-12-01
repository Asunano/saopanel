package database

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"saopanel/internal/jobs"
	"saopanel/pkg/protocol"
)

func TestCreateServerBackupSubmitsTCPJob(t *testing.T) {
	h := newHarness(t)
	seedTCPBackupServer(t, h)
	q := &serverBackupQueue{status: jobs.StatusQueued}
	h.module.deps.Jobs = q
	ctx := adminBackupContext()

	job, backup, err := h.module.CreateServerBackup(ctx, "mariadb", "appdb", CreateServerBackupInput{})
	if err != nil {
		t.Fatalf("create backup: %v", err)
	}
	if job.ID != "job-server" || backup.JobID != "job-server" ||
		backup.State != serverBackupStateQueued || backup.BackupName == "" {
		t.Fatalf("job = %+v, backup = %+v", job, backup)
	}
	if len(q.submits) != 1 {
		t.Fatalf("submits = %d", len(q.submits))
	}
	spec := q.submits[0]
	if spec.Kind != jobs.KindDatabaseDump || spec.Target != "mariadb" ||
		len(spec.IdempotencyKey) > 128 || spec.RunAs != "" {
		t.Fatalf("spec = %+v", spec)
	}
	run := spec.Database
	assertTCPBackupRun(t, h, run, backup.BackupName)

	// A running job has no file yet; after it succeeds the file turns the row
	// ready and records the size.
	list, err := h.module.ListServerBackups(ctx, "mariadb", "appdb")
	if err != nil {
		t.Fatalf("list running backup: %v", err)
	}
	if len(list.Backups) != 1 || list.Backups[0].State != serverBackupStateQueued {
		t.Fatalf("running list = %+v", list.Backups)
	}
	if err := os.WriteFile(run.Archive, []byte("select 1;\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	q.status = jobs.StatusSucceeded
	list, err = h.module.ListServerBackups(ctx, "mariadb", "appdb")
	if err != nil {
		t.Fatalf("list succeeded backup: %v", err)
	}
	if len(list.Backups) != 1 || list.Backups[0].State != serverBackupStateReady ||
		list.Backups[0].SizeBytes != int64(len("select 1;\n")) {
		t.Fatalf("ready list = %+v", list.Backups)
	}
}

func assertTCPBackupRun(t *testing.T, h *harness, run *protocol.DatabaseRun, backupName string) {
	t.Helper()
	if run == nil || run.SourceID != "mariadb" || run.Engine != engineMySQL ||
		run.Operation != "backup" || run.Database != "appdb" ||
		run.Host != "127.0.0.1" || run.Port != "3306" ||
		run.User != "backup_admin" || run.Keep != serverBackupKeep ||
		run.Staging != "" || run.Socket != "" ||
		run.DumpBin != "/usr/bin/mysqldump" || run.ImportBin != "" ||
		filepath.Base(run.Archive) != backupName {
		t.Fatalf("run = %+v", run)
	}
	if _, err := os.Stat(run.Secret); err != nil {
		t.Fatalf("job secret: %v", err)
	}
	if runtime.GOOS != "windows" {
		dir, _ := h.module.serverBackupDir("mariadb", "appdb")
		info, err := os.Stat(dir)
		if err != nil {
			t.Fatalf("backup dir stat: %v", err)
		}
		if info.Mode().Perm() != 0o700 {
			t.Fatalf("backup dir mode = %v", info.Mode().Perm())
		}
	}
}

func TestCreateServerBackupSubmitFailureCleansUp(t *testing.T) {
	h := newHarness(t)
	seedTCPBackupServer(t, h)
	q := &serverBackupQueue{submitErr: errors.New("queue offline")}
	h.module.deps.Jobs = q
	ctx := adminBackupContext()

	if _, _, err := h.module.CreateServerBackup(ctx, "mariadb", "appdb", CreateServerBackupInput{}); codeOf(err) != CodeBackupSubmit {
		t.Fatalf("submit error = %s (%v)", codeOf(err), err)
	}
	list, err := h.module.ListServerBackups(ctx, "mariadb", "appdb")
	if err != nil {
		t.Fatalf("list after failure: %v", err)
	}
	if len(list.Backups) != 0 {
		t.Fatalf("rows after failed submit = %+v", list.Backups)
	}
	dir, _ := h.module.serverBackupDir("mariadb", "appdb")
	if entries, err := os.ReadDir(dir); err == nil && len(entries) != 0 {
		t.Fatalf("backup dir after failed submit = %v", entries)
	}
	jobDir := filepath.Join(h.dataDir, "tmp", "db-jobs")
	if entries, err := os.ReadDir(jobDir); err == nil && len(entries) != 0 {
		t.Fatalf("job secret files after failed submit = %v", entries)
	}
}

func TestCreateServerBackupRefusesOrphanFile(t *testing.T) {
	h := newHarness(t)
	seedTCPBackupServer(t, h)
	q := &serverBackupQueue{status: jobs.StatusQueued}
	h.module.deps.Jobs = q
	dir, err := h.module.serverBackupDir("mariadb", "appdb")
	if err != nil {
		t.Fatalf("backup dir: %v", err)
	}
	if err := ensureServerBackupDir(dir); err != nil {
		t.Fatalf("ensure backup dir: %v", err)
	}
	orphan := filepath.Join(dir, "orphan.sql")
	if err := os.WriteFile(orphan, []byte("do not overwrite\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	_, _, err = h.module.CreateServerBackup(adminBackupContext(), "mariadb", "appdb",
		CreateServerBackupInput{Name: "orphan.sql"})
	if codeOf(err) != CodeBackupExists {
		t.Fatalf("orphan file = %s (%v)", codeOf(err), err)
	}
	if len(q.submits) != 0 {
		t.Fatalf("orphan file submitted %+v", q.submits)
	}
	body, err := os.ReadFile(orphan)
	if err != nil {
		t.Fatal(err)
	}
	if string(body) != "do not overwrite\n" {
		t.Fatalf("orphan file content = %q", body)
	}
}

func TestRestoreServerBackupSubmitsSafetyStaging(t *testing.T) {
	h := newHarness(t)
	seedTCPBackupServer(t, h)
	q := &serverBackupQueue{status: jobs.StatusSucceeded}
	h.module.deps.Jobs = q
	path := seedBackupArtifact(t, h, "mariadb", "appdb", "backup-test", "select 1;\n")
	ctx := adminBackupContext()

	job, err := h.module.RestoreServerBackup(ctx, "mariadb", "appdb", "backup-test", "appdb")
	if err != nil {
		t.Fatalf("restore: %v", err)
	}
	if job.ID != "job-server" || len(q.submits) != 1 {
		t.Fatalf("job = %+v, submits = %d", job, len(q.submits))
	}
	run := q.submits[0].Database
	if q.submits[0].Kind != jobs.KindDatabaseImport || run == nil ||
		run.Operation != "restore" || run.Archive != path ||
		run.Staging != path+".safety" || run.Database != "appdb" {
		t.Fatalf("restore spec = %+v, run = %+v", q.submits[0], run)
	}
	if _, err := os.Stat(run.Secret); err != nil {
		t.Fatalf("job secret: %v", err)
	}
}
