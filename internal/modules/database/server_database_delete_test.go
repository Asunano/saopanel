package database

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"saopanel/internal/jobs"
)

func TestDeleteServerDatabaseDumpsBeforeDrop(t *testing.T) {
	fixed := time.Date(2026, 11, 29, 12, 34, 56, 0, time.UTC)
	h := newHarnessAt(t, func() time.Time { return fixed })
	seedTCPBackupServer(t, h)
	q := &serverBackupQueue{status: jobs.StatusSucceeded}
	var archive string
	q.onSubmit = func(_ context.Context, spec jobs.Spec) {
		archive = spec.Database.Archive
		if err := os.WriteFile(archive, []byte("CREATE TABLE t (id int);\n"), 0o600); err != nil {
			t.Fatalf("write fake safety dump: %v", err)
		}
	}
	h.module.deps.Jobs = q
	drops := 0
	h.module.dropDatabase = func(_ context.Context, _ Server, _ string) error {
		drops++
		info, err := os.Stat(archive)
		if err != nil || info.Size() == 0 {
			t.Fatalf("drop ran without a non-empty safety dump: %v", err)
		}
		return nil
	}

	if err := h.module.DeleteServerDatabase(adminBackupContext(), "mariadb", "appdb", "appdb"); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if drops != 1 || len(q.submits) != 1 {
		t.Fatalf("drops = %d, submits = %d", drops, len(q.submits))
	}
	if got := filepath.Base(archive); got != "pre-drop-20261129T123456.sql" {
		t.Fatalf("safety dump name = %q", got)
	}
	entry, err := h.module.servers.GetServerBackup(context.Background(), "mariadb", "appdb",
		"pre-drop-20261129T123456.sql")
	if err != nil {
		t.Fatalf("safety dump row: %v", err)
	}
	if entry.State != serverBackupStateReady || entry.SizeBytes == 0 {
		t.Fatalf("safety dump row = %+v", entry)
	}
	if _, err := h.module.servers.GetDatabase(context.Background(), serverDatabaseID("mariadb", "appdb")); err == nil {
		t.Fatal("database catalog row survived the drop")
	}
}

func TestDeleteServerDatabaseRefusesWithoutReadySafetyDump(t *testing.T) {
	cases := []struct {
		name      string
		status    jobs.Status
		submitErr error
		write     bool
		body      string
		want      string
	}{
		{name: "job failed", status: jobs.StatusFailed, want: CodeDropBackupFailed},
		{name: "job timeout", status: jobs.StatusTimeout, want: CodeDropBackupTimeout},
		{name: "job canceled", status: jobs.StatusCanceled, want: CodeDropCanceled},
		{name: "submit failed", status: jobs.StatusQueued, submitErr: errors.New("queue offline"), want: CodeBackupSubmit},
		{name: "file missing", status: jobs.StatusSucceeded, want: CodeDropBackupFailed},
		{name: "file empty", status: jobs.StatusSucceeded, write: true, want: CodeDropBackupFailed},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t)
			seedTCPBackupServer(t, h)
			q := &serverBackupQueue{status: tc.status, submitErr: tc.submitErr}
			if tc.write {
				q.onSubmit = func(_ context.Context, spec jobs.Spec) {
					if err := os.WriteFile(spec.Database.Archive, []byte(tc.body), 0o600); err != nil {
						t.Fatalf("write fake safety dump: %v", err)
					}
				}
			}
			h.module.deps.Jobs = q
			drops := 0
			h.module.dropDatabase = func(context.Context, Server, string) error {
				drops++
				return nil
			}

			err := h.module.DeleteServerDatabase(adminBackupContext(), "mariadb", "appdb", "appdb")
			if codeOf(err) != tc.want {
				t.Fatalf("code = %s, want %s (%v)", codeOf(err), tc.want, err)
			}
			if drops != 0 {
				t.Fatalf("DROP ran %d time(s)", drops)
			}
			if _, err := h.module.servers.GetDatabase(context.Background(), serverDatabaseID("mariadb", "appdb")); err != nil {
				t.Fatalf("catalog row was removed: %v", err)
			}
		})
	}
}

func TestDeleteServerDatabaseConfirmRejectsBeforeDump(t *testing.T) {
	h := newHarness(t)
	seedTCPBackupServer(t, h)
	q := &serverBackupQueue{status: jobs.StatusSucceeded}
	h.module.deps.Jobs = q
	drops := 0
	h.module.dropDatabase = func(context.Context, Server, string) error {
		drops++
		return nil
	}

	err := h.module.DeleteServerDatabase(adminBackupContext(), "mariadb", "appdb", "other")
	if codeOf(err) != CodeConfirmInvalid {
		t.Fatalf("code = %s, want %s (%v)", codeOf(err), CodeConfirmInvalid, err)
	}
	if len(q.submits) != 0 || drops != 0 {
		t.Fatalf("submits = %d, drops = %d", len(q.submits), drops)
	}
}

func TestDeleteServerDatabaseCancellationDoesNotDrop(t *testing.T) {
	h := newHarness(t)
	seedTCPBackupServer(t, h)
	ctx, cancel := context.WithCancel(adminBackupContext())
	q := &serverBackupQueue{status: jobs.StatusQueued}
	q.onSubmit = func(context.Context, jobs.Spec) { cancel() }
	h.module.deps.Jobs = q
	drops := 0
	h.module.dropDatabase = func(context.Context, Server, string) error {
		drops++
		return nil
	}

	err := h.module.DeleteServerDatabase(ctx, "mariadb", "appdb", "appdb")
	if codeOf(err) != CodeDropCanceled {
		t.Fatalf("code = %s, want %s (%v)", codeOf(err), CodeDropCanceled, err)
	}
	if drops != 0 {
		t.Fatalf("DROP ran %d time(s)", drops)
	}
	if _, err := h.module.servers.GetDatabase(context.Background(), serverDatabaseID("mariadb", "appdb")); err != nil {
		t.Fatalf("catalog row was removed: %v", err)
	}
	if len(q.submits) != 1 {
		t.Fatalf("submits = %d", len(q.submits))
	}
}

func TestDeleteServerDatabaseDropFailureKeepsSafetyDump(t *testing.T) {
	h := newHarness(t)
	seedTCPBackupServer(t, h)
	q := &serverBackupQueue{status: jobs.StatusSucceeded}
	var archive string
	q.onSubmit = func(_ context.Context, spec jobs.Spec) {
		archive = spec.Database.Archive
		if err := os.WriteFile(archive, []byte("CREATE TABLE t (id int);\n"), 0o600); err != nil {
			t.Fatalf("write fake safety dump: %v", err)
		}
	}
	h.module.deps.Jobs = q
	h.module.dropDatabase = func(context.Context, Server, string) error {
		return errors.New("drop failed")
	}

	err := h.module.DeleteServerDatabase(adminBackupContext(), "mariadb", "appdb", "appdb")
	if codeOf(err) != CodeInternal {
		t.Fatalf("code = %s, want %s (%v)", codeOf(err), CodeInternal, err)
	}
	if _, err := os.Stat(archive); err != nil {
		t.Fatalf("safety dump was removed: %v", err)
	}
	if _, err := h.module.servers.GetDatabase(context.Background(), serverDatabaseID("mariadb", "appdb")); err != nil {
		t.Fatalf("catalog row was removed: %v", err)
	}
}

func TestDeleteServerDatabaseReusesSameSecondSafetyDump(t *testing.T) {
	fixed := time.Date(2026, 11, 29, 12, 34, 56, 0, time.UTC)
	h := newHarnessAt(t, func() time.Time { return fixed })
	seedTCPBackupServer(t, h)
	name := preDropBackupName(fixed)
	seedBackupArtifact(t, h, "mariadb", "appdb", name, "CREATE TABLE t (id int);\n")
	q := &serverBackupQueue{status: jobs.StatusQueued}
	h.module.deps.Jobs = q
	drops := 0
	h.module.dropDatabase = func(context.Context, Server, string) error {
		drops++
		return nil
	}

	if err := h.module.DeleteServerDatabase(adminBackupContext(), "mariadb", "appdb", "appdb"); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if len(q.submits) != 0 || drops != 1 {
		t.Fatalf("submits = %d, drops = %d", len(q.submits), drops)
	}
}

func TestCleanupPreDropBackupsRetention(t *testing.T) {
	fixed := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	h := newHarnessAt(t, func() time.Time { return fixed })
	seedTCPBackupServer(t, h)
	h.module.deps.Jobs = &serverBackupQueue{status: jobs.StatusRunning}
	ctx := context.Background()
	dir, err := h.module.serverBackupDir("mariadb", "appdb")
	if err != nil {
		t.Fatal(err)
	}
	if err := ensureServerBackupDir(dir); err != nil {
		t.Fatal(err)
	}
	seedRetentionBackups(t, h, dir, fixed)

	if err := h.module.cleanupPreDropBackups(ctx, "mariadb", "appdb"); err != nil {
		t.Fatalf("cleanup: %v", err)
	}
	for _, name := range []string{"pre-drop-old.sql", "pre-drop-orphan.sql"} {
		if _, err := os.Stat(filepath.Join(dir, name)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("%s still exists: %v", name, err)
		}
	}
	if _, err := h.module.servers.GetServerBackup(ctx, "mariadb", "appdb", "pre-drop-old.sql"); codeOf(err) != CodeBackupNotFound {
		t.Fatalf("old row still exists: %v", err)
	}
	for _, name := range []string{"pre-drop-recent.sql", "backup-old.sql", "pre-drop-active.sql"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Fatalf("%s was removed: %v", name, err)
		}
	}
	if _, err := h.module.servers.GetServerBackup(ctx, "mariadb", "appdb", "pre-drop-recent.sql"); err != nil {
		t.Fatalf("recent row: %v", err)
	}
	if _, err := h.module.servers.GetServerBackup(ctx, "mariadb", "appdb", "backup-old.sql"); err != nil {
		t.Fatalf("ordinary row: %v", err)
	}
}

func seedRetentionBackups(t *testing.T, h *harness, dir string, fixed time.Time) {
	t.Helper()
	ctx := context.Background()
	writeBackup := func(name, body string, created time.Time, state string) {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := h.module.servers.InsertServerBackup(ctx, ServerBackup{
			ServerID: "mariadb", DatabaseName: "appdb", BackupName: name,
			SizeBytes: int64(len(body)), State: state, CreatedAt: created,
		}); err != nil {
			t.Fatal(err)
		}
	}
	old := fixed.Add(-8 * 24 * time.Hour)
	recent := fixed.Add(-1 * 24 * time.Hour)
	writeBackup("pre-drop-old.sql", "old\n", old, serverBackupStateReady)
	writeBackup("pre-drop-recent.sql", "recent\n", recent, serverBackupStateReady)
	writeBackup("backup-old.sql", "ordinary\n", old, serverBackupStateReady)
	if err := h.module.servers.InsertServerBackup(ctx, ServerBackup{
		ServerID: "mariadb", DatabaseName: "appdb", BackupName: "pre-drop-active.sql",
		JobID: "job-active", SizeBytes: int64(len("active\n")),
		State: serverBackupStateQueued, CreatedAt: old,
	}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "pre-drop-active.sql"), []byte("active\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "pre-drop-orphan.sql"), []byte("orphan\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(filepath.Join(dir, "pre-drop-orphan.sql"), old, old); err != nil {
		t.Fatal(err)
	}
}
