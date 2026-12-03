package database

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"saopanel/internal/jobs"
)

func TestServerBackupManagedSocketMariaDBUsesPackageTools(t *testing.T) {
	h := newHarness(t)
	socket := seedSocketBackupServer(t, h)
	installFakeServerBackupFS(t, h)
	q := &serverBackupQueue{status: jobs.StatusQueued}
	h.module.deps.Jobs = q
	h.module.resolveBackupTools = func(Server, string) (serverBackupBins, error) {
		return serverBackupBins{
			DumpBin:   "/opt/saopanel/apps/mariadb/current/rootfs/usr/bin/mariadb-dump",
			ImportBin: "/opt/saopanel/apps/mariadb/current/rootfs/usr/bin/mariadb",
		}, nil
	}
	ctx := adminBackupContext()

	job, _, err := h.module.CreateServerBackup(ctx, "managed", "appdb", CreateServerBackupInput{})
	if err != nil {
		t.Fatalf("socket create = %v", err)
	}
	if job.ID == "" || len(q.submits) != 1 {
		t.Fatalf("socket create job = %+v, submits = %d", job, len(q.submits))
	}
	if q.submits[0].RunAs != jobs.RunAsService {
		t.Fatalf("socket create run_as = %q", q.submits[0].RunAs)
	}
	run := q.submits[0].Database
	if run == nil ||
		run.Socket != socket ||
		run.User != "saopanel" ||
		run.Host != "" || run.Port != "" || run.Secret != "" ||
		run.DumpBin != "/opt/saopanel/apps/mariadb/current/rootfs/usr/bin/mariadb-dump" ||
		run.ImportBin != "/opt/saopanel/apps/mariadb/current/rootfs/usr/bin/mariadb" {
		t.Fatalf("socket backup payload = %+v", run)
	}
	jobDir := filepath.Join(h.dataDir, "tmp", "db-jobs")
	if entries, err := os.ReadDir(jobDir); err == nil && len(entries) != 0 {
		t.Fatalf("socket backup wrote a password file: %v", entries)
	}

	seedBackupArtifact(t, h, "managed", "appdb", "backup-test", "select 1;\n")
	q2 := &serverBackupQueue{status: jobs.StatusSucceeded}
	h.module.deps.Jobs = q2
	if _, err := h.module.RestoreServerBackup(ctx, "managed", "appdb", "backup-test", "appdb"); err != nil {
		t.Fatalf("socket restore = %v", err)
	}
	if len(q2.submits) != 1 {
		t.Fatalf("socket restore submits = %d", len(q2.submits))
	}
	if q2.submits[0].RunAs != jobs.RunAsService {
		t.Fatalf("socket restore run_as = %q", q2.submits[0].RunAs)
	}
	restoreRun := q2.submits[0].Database
	if restoreRun == nil || restoreRun.Socket != socket ||
		restoreRun.Secret != "" || restoreRun.Operation != "restore" {
		t.Fatalf("socket restore payload = %+v", restoreRun)
	}
}

func TestServerBackupAdoptedSecretSocketKeepsAgentIdentity(t *testing.T) {
	h := newHarness(t)
	socket := seedAdoptedSocketBackupServer(t, h)
	fs := installFakeServerBackupFS(t, h)
	q := &serverBackupQueue{status: jobs.StatusQueued}
	h.module.deps.Jobs = q

	_, _, err := h.module.CreateServerBackup(adminBackupContext(), "adopted", "appdb",
		CreateServerBackupInput{})
	if err != nil {
		t.Fatalf("adopted socket create: %v", err)
	}
	if len(q.submits) != 1 {
		t.Fatalf("adopted socket submits = %d", len(q.submits))
	}
	spec := q.submits[0]
	run := spec.Database
	// The adopted socket DSN authenticates as root, so the dump has to run as
	// root; that is also the agent's own identity, but it must stay root rather
	// than dropping to the packaged saopanel account (2e13d2c).
	if spec.RunAs != jobs.RunAsRoot {
		t.Fatalf("adopted socket run_as = %q, want %q (the DSN user)", spec.RunAs, jobs.RunAsRoot)
	}
	if run == nil || run.Socket != socket || run.Secret != "" || run.User != "root" {
		t.Fatalf("adopted socket payload = %+v", run)
	}
	if len(fs.chowns) != 0 || len(fs.chmods) != 0 {
		t.Fatalf("adopted socket touched ownership: chowns=%v chmods=%v", fs.chowns, fs.chmods)
	}
}

func TestServerBackupManagedSocketHandsDirectoryToServiceUser(t *testing.T) {
	h, q, fs := newManagedSocketBackup(t)
	dir, err := h.module.serverBackupDir("managed", "appdb")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := h.module.CreateServerBackup(adminBackupContext(), "managed", "appdb",
		CreateServerBackupInput{}); err != nil {
		t.Fatalf("managed socket create: %v", err)
	}
	if len(q.submits) != 1 || q.submits[0].RunAs != jobs.RunAsService {
		t.Fatalf("managed socket submit = %+v", q.submits)
	}
	if len(fs.chowns) == 0 {
		t.Fatal("managed socket did not chown the backup directory")
	}
	leaf := fs.chowns[len(fs.chowns)-1]
	if leaf.path != dir || leaf.uid != fs.owner.UID || leaf.gid != fs.owner.GID {
		t.Fatalf("leaf handoff = %+v, want %s %d:%d", leaf, dir, fs.owner.UID, fs.owner.GID)
	}
	foundLeaf := false
	for _, call := range fs.chmods {
		if call.path == dir {
			foundLeaf = call.mode.Perm() == 0o700
		}
	}
	if !foundLeaf {
		t.Fatalf("handoff modes = %+v, want leaf 0700", fs.chmods)
	}
	chain, err := serverBackupDirChain(h.dataDir, dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, parent := range chain[:len(chain)-1] {
		if !serverBackupParentTraversable(parent, fs) {
			t.Fatalf("backup parent %s is not traversable: chmods=%+v", parent, fs.chmods)
		}
	}
}

func serverBackupParentTraversable(path string, fs *fakeServerBackupFS) bool {
	if info, err := os.Stat(path); err == nil && info.Mode().Perm()&0o001 != 0 {
		return true
	}
	for _, call := range fs.chmods {
		if call.path == path && call.mode.Perm()&0o010 != 0 {
			return true
		}
	}
	return false
}

func TestServerBackupHandoffFailureLeavesNoRecord(t *testing.T) {
	h, q, fs := newManagedSocketBackup(t)
	dir, err := h.module.serverBackupDir("managed", "appdb")
	if err != nil {
		t.Fatal(err)
	}
	fs.chownErr = errors.New("permission denied")
	fs.failChownPath = dir
	_, _, err = h.module.CreateServerBackup(adminBackupContext(), "managed", "appdb",
		CreateServerBackupInput{})
	if codeOf(err) != CodeBackupInvalid || !strings.Contains(err.Error(), "backup directory") {
		t.Fatalf("handoff failure = %s (%v)", codeOf(err), err)
	}
	if len(q.submits) != 0 {
		t.Fatalf("handoff failure submitted %+v", q.submits)
	}
	rows, err := h.module.servers.ListServerBackups(adminBackupContext(), "managed", "appdb")
	if err != nil || len(rows) != 0 {
		t.Fatalf("handoff failure rows = %+v, err=%v", rows, err)
	}
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("handoff failure left directory: %v", err)
	}
}

func TestServerBackupHandoffNonRootFallbacks(t *testing.T) {
	t.Run("same service user", func(t *testing.T) {
		h, q, fs := newManagedSocketBackup(t)
		fs.euid = fs.owner.UID
		if _, _, err := h.module.CreateServerBackup(adminBackupContext(), "managed", "appdb",
			CreateServerBackupInput{}); err != nil {
			t.Fatalf("same-user create: %v", err)
		}
		if len(q.submits) != 1 || len(fs.chowns) != 0 {
			t.Fatalf("same-user submits=%d chowns=%v", len(q.submits), fs.chowns)
		}
	})
	t.Run("different non-root user", func(t *testing.T) {
		h, q, fs := newManagedSocketBackup(t)
		fs.euid = fs.owner.UID + 1
		_, _, err := h.module.CreateServerBackup(adminBackupContext(), "managed", "appdb",
			CreateServerBackupInput{})
		if codeOf(err) != CodeBackupInvalid || !strings.Contains(err.Error(), "not root") {
			t.Fatalf("different-user create = %s (%v)", codeOf(err), err)
		}
		if len(q.submits) != 0 {
			t.Fatalf("different-user submitted %+v", q.submits)
		}
	})
}

func newManagedSocketBackup(t *testing.T) (*harness, *serverBackupQueue, *fakeServerBackupFS) {
	t.Helper()
	h := newHarness(t)
	seedSocketBackupServer(t, h)
	q := &serverBackupQueue{status: jobs.StatusQueued}
	h.module.deps.Jobs = q
	h.module.resolveBackupTools = func(Server, string) (serverBackupBins, error) {
		return serverBackupBins{
			DumpBin:   "/opt/saopanel/apps/mariadb/current/rootfs/usr/bin/mariadb-dump",
			ImportBin: "/opt/saopanel/apps/mariadb/current/rootfs/usr/bin/mariadb",
		}, nil
	}
	return h, q, installFakeServerBackupFS(t, h)
}

func TestServerBackupManagedSocketPostgresNeedsPgDump(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	runDir := t.TempDir()
	t.Setenv("SAOPANEL_RUN_DIR", runDir)
	socket := filepath.Join(runDir, "postgresql")
	h.module.deps.AppsRoot = t.TempDir()
	h.module.lookPath = fakeLookPath() // no package tool on the test host
	if err := h.module.servers.UpsertServer(ctx, Server{
		ID: "pgmanaged", Engine: enginePostgres, Listen: socket,
		ManagementMode: managementManaged, AppID: "postgresql", AuthMode: authModeSocket,
		State: serverStateRunning,
	}); err != nil {
		t.Fatalf("insert postgres socket server: %v", err)
	}
	if _, err := h.module.servers.UpsertDatabase(ctx, Database{
		ID: serverDatabaseID("pgmanaged", "appdb"), ServerID: "pgmanaged",
		Name: "appdb", State: databaseStateReady,
	}); err != nil {
		t.Fatalf("insert postgres socket database: %v", err)
	}
	q := &serverBackupQueue{status: jobs.StatusQueued}
	h.module.deps.Jobs = q
	_, _, err := h.module.CreateServerBackup(adminBackupContext(), "pgmanaged", "appdb",
		CreateServerBackupInput{})
	if codeOf(err) != CodeBackupUnsupported || !strings.Contains(err.Error(), "pg_dump") {
		t.Fatalf("postgres socket missing pg_dump = %s (%v)", codeOf(err), err)
	}
	if len(q.submits) != 0 {
		t.Fatalf("postgres socket submitted %+v", q.submits)
	}
}
