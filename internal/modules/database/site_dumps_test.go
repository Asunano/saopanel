package database

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	bkp "saopanel/internal/backup"
	"saopanel/internal/jobs"
)

func TestDumpSiteDatabaseWaitsForTheJobAndReturnsDigest(t *testing.T) {
	h := newHarness(t)
	seedTCPBackupServer(t, h)
	queue := &serverBackupQueue{status: jobs.StatusSucceeded}
	queue.onSubmit = func(_ context.Context, spec jobs.Spec) {
		if spec.Database == nil {
			t.Fatal("dump job has no database payload")
		}
		if err := os.MkdirAll(filepath.Dir(spec.Database.Archive), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(spec.Database.Archive, []byte("dump-body"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	h.module.SetJobs(queue)
	dump, err := h.module.DumpSiteDatabase(adminBackupContext(), "mariadb", "appdb", "site-b1-01.sql")
	if err != nil {
		t.Fatal(err)
	}
	if dump.SizeBytes != int64(len("dump-body")) || dump.SHA256 == "" {
		t.Fatalf("dump = %+v", dump)
	}
	if dump.Tool != "mysqldump" || dump.BackupName != "site-b1-01.sql" {
		t.Fatalf("dump metadata = %+v", dump)
	}
	if err := h.module.DiscardSiteDatabaseDump(adminBackupContext(), "mariadb", "appdb", dump.BackupName); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dump.SourcePath); !os.IsNotExist(err) {
		t.Fatalf("dump file still exists: %v", err)
	}
}

func TestRestoreSiteDatabaseUsesTheServerRestoreJob(t *testing.T) {
	h := newHarness(t)
	seedTCPBackupServer(t, h)
	queue := &serverBackupQueue{status: jobs.StatusSucceeded}
	h.module.SetJobs(queue)
	dumpPath := filepath.Join(t.TempDir(), "site.sql")
	if err := os.WriteFile(dumpPath, []byte("dump-body"), 0o600); err != nil {
		t.Fatal(err)
	}
	size, sha, err := bkp.FileDigest(dumpPath)
	if err != nil {
		t.Fatal(err)
	}
	result, err := h.module.RestoreSiteDatabase(
		adminBackupContext(), "mariadb", "appdb", "utf8mb4", dumpPath, size, sha)
	if err != nil {
		t.Fatal(err)
	}
	if !result.OK || result.State != "restored" || result.BackupName == "" {
		t.Fatalf("result = %+v", result)
	}
	if len(queue.submits) != 1 || queue.submits[0].Kind != jobs.KindDatabaseImport {
		t.Fatalf("submits = %+v", queue.submits)
	}
	if _, err := h.module.servers.GetServerBackup(
		context.Background(), "mariadb", "appdb", result.BackupName); codeOf(err) != CodeBackupNotFound {
		t.Fatalf("temporary restore artifact was not cleaned up: %v", err)
	}
}
