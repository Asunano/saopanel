package database

import (
	"context"
	"strings"
	"testing"

	"saopanel/internal/jobs"
)

type missingToolCase struct {
	name     string
	serverID string
	seed     func(*testing.T, *harness)
	artifact bool
	restore  bool
	tools    []string
	want     string
}

func TestServerBackupMissingToolsIsUnsupported(t *testing.T) {
	cases := []missingToolCase{
		{"mysql backup needs mysqldump", "mariadb", seedTCPBackupServer, false, false, []string{"mysql"}, "mysqldump"},
		{"mysql restore needs mysql", "mariadb", seedTCPBackupServer, true, true, []string{"mysqldump"}, "mysql"},
		{"postgres backup needs pg_dump", "postgres", seedPostgresBackupServer, false, false, []string{"psql"}, "pg_dump"},
		{"postgres restore needs pg_dump", "postgres", seedPostgresBackupServer, true, true, []string{"psql"}, "pg_dump"},
		{"postgres restore needs psql", "postgres", seedPostgresBackupServer, true, true, []string{"pg_dump"}, "psql"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) { runMissingToolCase(t, tc) })
	}
}

func runMissingToolCase(t *testing.T, tc missingToolCase) {
	t.Helper()
	h := newHarness(t)
	tc.seed(t, h)
	if tc.artifact {
		seedBackupArtifact(t, h, tc.serverID, "appdb", "backup-test", "select 1;\n")
	}
	status := jobs.StatusQueued
	if tc.restore {
		status = jobs.StatusSucceeded
	}
	q := &serverBackupQueue{status: status}
	h.module.deps.Jobs = q
	h.module.lookPath = fakeLookPath(tc.tools...)
	ctx := adminBackupContext()

	var err error
	if tc.restore {
		_, err = h.module.RestoreServerBackup(ctx, tc.serverID, "appdb", "backup-test", "appdb")
	} else {
		_, _, err = h.module.CreateServerBackup(ctx, tc.serverID, "appdb", CreateServerBackupInput{})
	}
	if codeOf(err) != CodeBackupUnsupported {
		t.Fatalf("missing %s = %s (%v)", tc.want, codeOf(err), err)
	}
	if !strings.Contains(err.Error(), tc.want) {
		t.Fatalf("missing %s message = %q", tc.want, err)
	}
	if len(q.submits) != 0 {
		t.Fatalf("missing %s submitted %+v", tc.want, q.submits)
	}
}

func TestServerBackupRefusalsAuthAndConfirm(t *testing.T) {
	h := newHarness(t)
	seedTCPBackupServer(t, h)
	h.module.deps.Jobs = &serverBackupQueue{status: jobs.StatusQueued}
	seedBackupArtifact(t, h, "mariadb", "appdb", "backup-test", "select 1;\n")
	ctx := adminBackupContext()

	if _, err := h.module.ListServerBackups(context.Background(), "mariadb", "appdb"); codeOf(err) != CodeAdminRequired {
		t.Fatalf("anonymous list = %s", codeOf(err))
	}
	if _, _, err := h.module.CreateServerBackup(context.Background(), "mariadb", "appdb", CreateServerBackupInput{}); codeOf(err) != CodeAdminRequired {
		t.Fatalf("anonymous create = %s", codeOf(err))
	}
	if err := h.module.DeleteServerBackup(context.Background(), "mariadb", "appdb", "backup-test", "backup-test"); codeOf(err) != CodeAdminRequired {
		t.Fatalf("anonymous delete = %s", codeOf(err))
	}
	if _, err := h.module.RestoreServerBackup(context.Background(), "mariadb", "appdb", "backup-test", "appdb"); codeOf(err) != CodeAdminRequired {
		t.Fatalf("anonymous restore = %s", codeOf(err))
	}

	if err := h.module.DeleteServerBackup(ctx, "mariadb", "appdb", "backup-test", "other"); codeOf(err) != CodeConfirmInvalid {
		t.Fatalf("delete confirm = %s", codeOf(err))
	}
	if _, err := h.module.RestoreServerBackup(ctx, "mariadb", "appdb", "backup-test", "other"); codeOf(err) != CodeConfirmInvalid {
		t.Fatalf("restore confirm = %s", codeOf(err))
	}
}

func TestServerBackupRefusalsNamesStateAndSystemCatalog(t *testing.T) {
	h := newHarness(t)
	seedTCPBackupServer(t, h)
	h.module.deps.Jobs = &serverBackupQueue{status: jobs.StatusQueued}
	seedBackupArtifact(t, h, "mariadb", "appdb", "backup-test", "select 1;\n")
	ctx := adminBackupContext()

	if _, err := h.module.ListServerBackups(ctx, "mariadb", "mysql"); codeOf(err) != CodeCatalogInvalid {
		t.Fatalf("system list = %s", codeOf(err))
	}
	if _, _, err := h.module.CreateServerBackup(ctx, "mariadb", "mysql", CreateServerBackupInput{}); codeOf(err) != CodeCatalogInvalid {
		t.Fatalf("system create = %s", codeOf(err))
	}
	if err := h.module.DeleteServerBackup(ctx, "mariadb", "mysql", "backup-test", "backup-test"); codeOf(err) != CodeCatalogInvalid {
		t.Fatalf("system delete = %s", codeOf(err))
	}
	if _, err := h.module.RestoreServerBackup(ctx, "mariadb", "mysql", "backup-test", "mysql"); codeOf(err) != CodeCatalogInvalid {
		t.Fatalf("system restore = %s", codeOf(err))
	}

	for _, name := range []string{"../escape", "..", "a/b", `a\b`, "backup.tmp", "/etc/passwd"} {
		if err := h.module.DeleteServerBackup(ctx, "mariadb", "appdb", name, name); codeOf(err) != CodeBackupInvalid {
			t.Fatalf("delete %q = %s", name, codeOf(err))
		}
		if _, err := h.module.RestoreServerBackup(ctx, "mariadb", "appdb", name, "appdb"); codeOf(err) != CodeBackupInvalid {
			t.Fatalf("restore %q = %s", name, codeOf(err))
		}
	}
	if _, _, err := h.module.CreateServerBackup(ctx, "mariadb", "appdb", CreateServerBackupInput{Name: "bad/name"}); codeOf(err) != CodeBackupInvalid {
		t.Fatalf("bad create name = %s", codeOf(err))
	}
	if err := h.module.DeleteServerBackup(ctx, "mariadb", "appdb", "missing-backup", "missing-backup"); codeOf(err) != CodeBackupNotFound {
		t.Fatalf("missing delete = %s", codeOf(err))
	}
	if err := h.module.servers.InsertServerBackup(ctx, ServerBackup{
		ServerID: "mariadb", DatabaseName: "appdb", BackupName: "queued-backup",
		State: serverBackupStateQueued,
	}); err != nil {
		t.Fatal(err)
	}
	if err := h.module.DeleteServerBackup(ctx, "mariadb", "appdb", "queued-backup", "queued-backup"); codeOf(err) != CodeBackupInvalid {
		t.Fatalf("queued delete = %s", codeOf(err))
	}
}

func TestServerBackupRefusalsReadonly(t *testing.T) {
	h := newHarness(t)
	seedTCPBackupServer(t, h)
	h.module.deps.Jobs = &serverBackupQueue{status: jobs.StatusQueued}
	seedBackupArtifact(t, h, "mariadb", "appdb", "backup-test", "select 1;\n")
	ctx := adminBackupContext()

	insertManagementServer(t, h, "readonly", engineMySQL, managementReadonly)
	if _, err := h.module.servers.UpsertDatabase(ctx, Database{
		ID: serverDatabaseID("readonly", "appdb"), ServerID: "readonly",
		Name: "appdb", State: databaseStateReady,
	}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := h.module.CreateServerBackup(ctx, "readonly", "appdb", CreateServerBackupInput{}); codeOf(err) != CodeServerMode {
		t.Fatalf("readonly create = %s", codeOf(err))
	}
	if _, err := h.module.RestoreServerBackup(ctx, "readonly", "appdb", "backup-test", "appdb"); codeOf(err) != CodeServerMode {
		t.Fatalf("readonly restore = %s", codeOf(err))
	}
}
