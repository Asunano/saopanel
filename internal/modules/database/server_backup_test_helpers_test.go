package database

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"saopanel/internal/core/approval"
	"saopanel/internal/jobs"
)

type serverBackupQueue struct {
	submits   []jobs.Spec
	status    jobs.Status
	submitErr error
	getErr    error
	onSubmit  func(context.Context, jobs.Spec)
}

func (q *serverBackupQueue) Submit(ctx context.Context, spec jobs.Spec) (jobs.Job, bool, error) {
	if q.submitErr != nil {
		return jobs.Job{}, false, q.submitErr
	}
	q.submits = append(q.submits, spec)
	if q.onSubmit != nil {
		q.onSubmit(ctx, spec)
	}
	return jobs.Job{ID: "job-server", Kind: spec.Kind, Status: jobs.StatusQueued}, true, nil
}

func (q *serverBackupQueue) List(context.Context, int) ([]jobs.Job, error) { return nil, nil }

func (q *serverBackupQueue) Get(_ context.Context, id string) (jobs.Job, error) {
	if q.getErr != nil {
		return jobs.Job{}, q.getErr
	}
	return jobs.Job{ID: id, Status: q.status}, nil
}

func fakeLookPath(tools ...string) func(string) (string, error) {
	available := make(map[string]bool, len(tools))
	for _, tool := range tools {
		available[tool] = true
	}
	return func(name string) (string, error) {
		if available[name] {
			return "/usr/bin/" + name, nil
		}
		return "", errors.New("executable file not found")
	}
}

func seedTCPBackupServer(t *testing.T, h *harness) {
	t.Helper()
	ctx := context.Background()
	dsn := "mysql://backup_admin:secret@127.0.0.1:3306/appdb"
	ref, err := h.module.ensureServerAdminSecret("mariadb", dsn)
	if err != nil {
		t.Fatalf("stage admin secret: %v", err)
	}
	if err := h.module.servers.UpsertServer(ctx, Server{
		ID: "mariadb", Engine: engineMySQL, Listen: "127.0.0.1:3306",
		ManagementMode: managementManaged, AuthMode: authModeSecret,
		AdminSecretRef: ref, State: serverStateRunning,
	}); err != nil {
		t.Fatalf("insert server: %v", err)
	}
	if _, err := h.module.servers.UpsertDatabase(ctx, Database{
		ID: serverDatabaseID("mariadb", "appdb"), ServerID: "mariadb",
		Name: "appdb", State: databaseStateReady, SizeBytes: 8192,
	}); err != nil {
		t.Fatalf("insert database: %v", err)
	}
	h.module.lookPath = fakeLookPath("mysqldump", "mysql")
}

func seedPostgresBackupServer(t *testing.T, h *harness) {
	t.Helper()
	ctx := context.Background()
	dsn := "postgres://backup_admin:secret@127.0.0.1:5432/appdb"
	ref, err := h.module.ensureServerAdminSecret("postgres", dsn)
	if err != nil {
		t.Fatalf("stage postgres admin secret: %v", err)
	}
	if err := h.module.servers.UpsertServer(ctx, Server{
		ID: "postgres", Engine: enginePostgres, Listen: "127.0.0.1:5432",
		ManagementMode: managementManaged, AuthMode: authModeSecret,
		AdminSecretRef: ref, State: serverStateRunning,
	}); err != nil {
		t.Fatalf("insert postgres server: %v", err)
	}
	if _, err := h.module.servers.UpsertDatabase(ctx, Database{
		ID: serverDatabaseID("postgres", "appdb"), ServerID: "postgres",
		Name: "appdb", State: databaseStateReady, SizeBytes: 8192,
	}); err != nil {
		t.Fatalf("insert postgres database: %v", err)
	}
	h.module.lookPath = fakeLookPath("pg_dump", "psql")
}

func seedSocketBackupServer(t *testing.T, h *harness) string {
	t.Helper()
	ctx := context.Background()
	runDir := t.TempDir()
	t.Setenv("SAOPANEL_RUN_DIR", runDir)
	socket := filepath.Join(runDir, "mariadb", "mysqld.sock")
	if err := h.module.servers.UpsertServer(ctx, Server{
		ID: "managed", Engine: engineMySQL, Listen: socket,
		ManagementMode: managementManaged, AppID: "mariadb", AuthMode: authModeSocket,
		State: serverStateRunning,
	}); err != nil {
		t.Fatalf("insert socket server: %v", err)
	}
	if _, err := h.module.servers.UpsertDatabase(ctx, Database{
		ID: serverDatabaseID("managed", "appdb"), ServerID: "managed",
		Name: "appdb", State: databaseStateReady,
	}); err != nil {
		t.Fatalf("insert socket database: %v", err)
	}
	return socket
}

func seedAdoptedSocketBackupServer(t *testing.T, h *harness) string {
	t.Helper()
	runDir := t.TempDir()
	t.Setenv("SAOPANEL_RUN_DIR", runDir)
	socket := filepath.Join(runDir, "mariadb", "mysqld.sock")
	dsn := "mysql://root@unix(" + socket + ")/appdb"
	ref, err := h.module.ensureServerAdminSecret("adopted", dsn)
	if err != nil {
		t.Fatalf("stage adopted socket secret: %v", err)
	}
	ctx := context.Background()
	if err := h.module.servers.UpsertServer(ctx, Server{
		ID: "adopted", Engine: engineMySQL, Listen: socket,
		ManagementMode: managementAdopted, AuthMode: authModeSecret,
		AdminSecretRef: ref, State: serverStateRunning,
	}); err != nil {
		t.Fatalf("insert adopted socket server: %v", err)
	}
	if _, err := h.module.servers.UpsertDatabase(ctx, Database{
		ID: serverDatabaseID("adopted", "appdb"), ServerID: "adopted",
		Name: "appdb", State: databaseStateReady,
	}); err != nil {
		t.Fatalf("insert adopted socket database: %v", err)
	}
	h.module.lookPath = fakeLookPath("mariadb-dump", "mariadb")
	return socket
}

func seedBackupArtifact(t *testing.T, h *harness, serverID, database, name, body string) string {
	t.Helper()
	dir, err := h.module.serverBackupDir(serverID, database)
	if err != nil {
		t.Fatalf("backup dir: %v", err)
	}
	if err := ensureServerBackupDir(dir); err != nil {
		t.Fatalf("ensure backup dir: %v", err)
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("write backup: %v", err)
	}
	if err := h.module.servers.InsertServerBackup(context.Background(), ServerBackup{
		ServerID: serverID, DatabaseName: database, BackupName: name,
		SizeBytes: int64(len(body)), State: serverBackupStateReady,
	}); err != nil {
		t.Fatalf("insert backup row: %v", err)
	}
	return path
}

func adminBackupContext() context.Context {
	return approval.WithRole(context.Background(), "admin")
}

type serverBackupFSCall struct {
	path string
	uid  int
	gid  int
	mode os.FileMode
}

type fakeServerBackupFS struct {
	euid          int
	owner         serverBackupUser
	lookupErr     error
	chownErr      error
	chmodErr      error
	failChownPath string
	chowns        []serverBackupFSCall
	chmods        []serverBackupFSCall
}

func installFakeServerBackupFS(t *testing.T, h *harness) *fakeServerBackupFS {
	t.Helper()
	f := &fakeServerBackupFS{
		euid:  0,
		owner: serverBackupUser{UID: 1001, GID: 1002},
	}
	old := h.module.backupFS
	h.module.backupFS = serverBackupFS{
		lookupUser: func(string) (serverBackupUser, error) {
			if f.lookupErr != nil {
				return serverBackupUser{}, f.lookupErr
			}
			return f.owner, nil
		},
		chown: func(path string, uid, gid int) error {
			f.chowns = append(f.chowns, serverBackupFSCall{path: path, uid: uid, gid: gid})
			if f.chownErr != nil && (f.failChownPath == "" || f.failChownPath == path) {
				return f.chownErr
			}
			return nil
		},
		chmod: func(path string, mode os.FileMode) error {
			f.chmods = append(f.chmods, serverBackupFSCall{path: path, mode: mode})
			if f.chmodErr != nil {
				return f.chmodErr
			}
			return nil
		},
		euid: func() int { return f.euid },
	}
	t.Cleanup(func() { h.module.backupFS = old })
	return f
}

func serverBackupDownloadRequest(h *harness, id, database, backup string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req = req.WithContext(adminBackupContext())
	req.SetPathValue("id", id)
	req.SetPathValue("name", database)
	req.SetPathValue("backup", backup)
	rec := httptest.NewRecorder()
	h.module.handleDownloadServerBackup(rec, req)
	return rec
}
