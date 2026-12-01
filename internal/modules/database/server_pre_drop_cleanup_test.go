package database

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"saopanel/internal/jobs"
)

func TestListServersCleansExpiredPreDropAcrossDeletedDatabase(t *testing.T) {
	fixed := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	h := newHarnessAt(t, func() time.Time { return fixed })
	seedTCPBackupServer(t, h)
	h.module.deps.Jobs = &serverBackupQueue{status: jobs.StatusRunning}
	ctx := context.Background()
	dir, err := h.module.serverBackupDir("mariadb", "appdb")
	if err != nil {
		t.Fatal(err)
	}
	seedDeletedDatabasePreDropTree(t, h, ctx, dir, fixed)

	res, err := h.module.ListServers(adminBackupContext())
	if err != nil {
		t.Fatalf("list servers: %v", err)
	}
	if res.Count != 1 {
		t.Fatalf("servers = %+v", res)
	}
	for _, name := range []string{"pre-drop-old.sql", "pre-drop-orphan.sql"} {
		if _, err := os.Stat(filepath.Join(dir, name)); !os.IsNotExist(err) {
			t.Fatalf("%s still exists: %v", name, err)
		}
	}
	if _, err := h.module.servers.GetServerBackup(ctx, "mariadb", "appdb", "pre-drop-old.sql"); codeOf(err) != CodeBackupNotFound {
		t.Fatalf("old row still exists: %v", err)
	}
	for _, name := range []string{"pre-drop-recent.sql", "pre-drop-running.sql",
		"pre-drop-queued.sql", "backup-old.sql"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Fatalf("%s was removed: %v", name, err)
		}
	}
}

func seedDeletedDatabasePreDropTree(t *testing.T, h *harness, ctx context.Context, dir string, fixed time.Time) {
	t.Helper()
	if err := h.module.servers.DeleteDatabase(ctx, serverDatabaseID("mariadb", "appdb")); err != nil {
		t.Fatalf("delete catalog row: %v", err)
	}
	if err := ensureServerBackupDir(dir); err != nil {
		t.Fatal(err)
	}
	old := fixed.Add(-8 * 24 * time.Hour)
	recent := fixed.Add(-24 * time.Hour)
	write := func(name, body string, created time.Time, state, jobID string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := h.module.servers.InsertServerBackup(ctx, ServerBackup{
			ServerID: "mariadb", DatabaseName: "appdb", BackupName: name,
			JobID: jobID, SizeBytes: int64(len(body)), State: state, CreatedAt: created,
		}); err != nil {
			t.Fatal(err)
		}
	}
	write("pre-drop-old.sql", "old\n", old, serverBackupStateReady, "")
	write("pre-drop-recent.sql", "recent\n", recent, serverBackupStateReady, "")
	write("pre-drop-running.sql", "running\n", old, serverBackupStateRunning, "job-running")
	write("pre-drop-queued.sql", "queued\n", old, serverBackupStateQueued, "job-running")
	if err := os.WriteFile(filepath.Join(dir, "backup-old.sql"), []byte("ordinary\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "pre-drop-orphan.sql"), []byte("orphan\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"backup-old.sql", "pre-drop-orphan.sql"} {
		if err := os.Chtimes(filepath.Join(dir, name), old, old); err != nil {
			t.Fatal(err)
		}
	}
}

func TestListServersIgnoresPreDropCleanupFailure(t *testing.T) {
	h := newHarness(t)
	seedTCPBackupServer(t, h)
	h.module.deps.DataDir = ""
	res, err := h.module.ListServers(adminBackupContext())
	if err != nil {
		t.Fatalf("list servers: %v", err)
	}
	if res.Count != 1 {
		t.Fatalf("servers = %+v", res)
	}
}
