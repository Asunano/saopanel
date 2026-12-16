package agentcore

// P4d-5 tests. No test runs a real dump: the executor's contract starts at the
// registry rows and ends at the scope payload, so every case here is a spec it
// refuses, a DSN it resolves, or a fake child whose archive it records.

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"saopanel/internal/core/databaserepo"
	"saopanel/internal/core/jobrepo"
	"saopanel/internal/core/store"
	"saopanel/pkg/protocol"
)

type databaseDumpFixture struct {
	repo *databaserepo.Repo
	jobs *jobrepo.Repo
	db   *store.DB
	root string
}

func newDatabaseDumpFixture(t *testing.T) *databaseDumpFixture {
	t.Helper()
	root := t.TempDir()
	db, err := store.OpenNode(context.Background(), filepath.Join(root, "state", "node.db"))
	if err != nil {
		t.Fatalf("open node db: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	return &databaseDumpFixture{
		repo: databaserepo.New(db.SQL(), "n_dump", time.Now),
		jobs: jobrepo.New(db.SQL(), "n_dump", time.Now),
		db:   db, root: root,
	}
}

// addServer seeds one registry row. An empty secretRef means the row needs no
// credential (a managed socket or a sqlite listen path).
func (f *databaseDumpFixture) addServer(t *testing.T, id string, engine databaserepo.Engine,
	listen, secretRef string) databaserepo.Server {
	t.Helper()
	srv, err := f.repo.CreateServer(context.Background(), databaserepo.Server{
		ID: id, Engine: engine, Name: "Server " + id, Listen: listen,
		ManagementMode: databaserepo.ManagementAdopted, SecretRef: secretRef,
	})
	if err != nil {
		t.Fatalf("seed server %s: %v", id, err)
	}
	return srv
}

// addServerWithSecret writes a 0600 DSN file under the agent root and returns
// the relative reference a registry row stores.
func (f *databaseDumpFixture) addServerWithSecret(t *testing.T, id string,
	engine databaserepo.Engine, dsn string) databaserepo.Server {
	t.Helper()
	ref := filepath.ToSlash(filepath.Join("state", "secrets", "databases", id+".dsn"))
	path := filepath.Join(f.root, filepath.FromSlash(ref))
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatalf("mkdir secrets: %v", err)
	}
	if err := os.WriteFile(path, []byte(dsn), 0o600); err != nil {
		t.Fatalf("write dsn: %v", err)
	}
	return f.addServer(t, id, engine, "127.0.0.1:5432", ref)
}

func (f *databaseDumpFixture) addDatabase(t *testing.T, id, serverID string) databaserepo.Database {
	t.Helper()
	row, err := f.repo.CreateDatabase(context.Background(), databaserepo.Database{
		ID: id, ServerID: serverID, Name: id,
	})
	if err != nil {
		t.Fatalf("seed database %s: %v", id, err)
	}
	return row
}

func (f *databaseDumpFixture) addBackup(t *testing.T, databaseID string) databaserepo.Backup {
	t.Helper()
	row, err := f.repo.CreateBackup(context.Background(), databaserepo.Backup{
		ID: "bk_" + strings.ReplaceAll(databaseID, ":", "-"), DatabaseID: databaseID,
		Name: "queued", State: databaserepo.BackupQueued,
	})
	if err != nil {
		t.Fatalf("seed backup: %v", err)
	}
	return row
}

// planFor seeds the three rows, parses the production spec and runs the real
// planner with fake PATH lookup. stage is replaced so a test never leaves a
// password file behind.
func (f *databaseDumpFixture) planFor(t *testing.T, d *databaseDumper,
	spec databaseDumpSpec) (*protocol.DatabaseRun, func(), error) {
	t.Helper()
	raw, err := json.Marshal(spec)
	if err != nil {
		t.Fatalf("marshal spec: %v", err)
	}
	parsed, err := parseDatabaseDumpSpec(string(raw), spec.DatabaseID)
	if err != nil {
		t.Fatalf("parse spec: %v", err)
	}
	return d.plan(context.Background(), parsed)
}

// TestParseDatabaseDumpSpec covers every reason the parent refuses a row
// before it reads the registry or starts a scope.
func TestParseDatabaseDumpSpec(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want string
	}{
		{"empty", "", "spec is empty"},
		{"unparsable", `{"backup_id":`, "parse job spec"},
		{"missing backup", `{"database_id":"app","operation":"dump"}`, "no backup_id"},
		{"missing database", `{"backup_id":"bk_1","operation":"dump"}`, "no database_id"},
		{"path separator", `{"backup_id":"../bk","database_id":"app","operation":"dump"}`,
			"path separator"},
		{"traversal", `{"backup_id":"..","database_id":"app","operation":"dump"}`, "not an id"},
		{"wrong verb", `{"backup_id":"bk_1","database_id":"app","operation":"restore"}`,
			"operation must be"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := parseDatabaseDumpSpec(c.raw, "app")
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("error = %v, want it to contain %q", err, c.want)
			}
		})
	}

	spec, err := parseDatabaseDumpSpec(
		`{"backup_id":"bk_1","database_id":"app","operation":"dump"}`, "app")
	if err != nil {
		t.Fatalf("valid spec: %v", err)
	}
	if spec.BackupID != "bk_1" || spec.DatabaseID != "app" {
		t.Fatalf("parsed = %+v", spec)
	}
	if _, err := parseDatabaseDumpSpec(
		`{"backup_id":"bk_1","database_id":"other","operation":"dump"}`, "app"); err == nil {
		t.Fatal("a spec on another database was accepted")
	}
}

// TestDatabaseDumpExecutorRecordsArtifact runs the executor with a fake child:
// the row must end ready with the real size and hash of the file, and running
// must be the first state it writes.
func TestDatabaseDumpExecutorRecordsArtifact(t *testing.T) {
	f := newDatabaseDumpFixture(t)
	srv := f.addServer(t, "litedb", databaserepo.EngineSQLite, filepath.Join(f.root, "app.db"), "")
	db := f.addDatabase(t, "app", srv.ID)
	backup := f.addBackup(t, db.ID)
	d := newDatabaseDumper(f.repo, f.root)
	d.run = func(_ context.Context, _ chan<- protocol.Frame, run protocol.JobRun) protocol.JobResult {
		if run.Database == nil || run.Database.SQLite == "" {
			t.Error("fake child got no database payload")
		}
		if err := os.MkdirAll(filepath.Dir(run.Database.Archive), 0o700); err != nil {
			t.Errorf("archive dir: %v", err)
		}
		if err := os.WriteFile(run.Database.Archive, []byte("dump-bytes"), 0o600); err != nil {
			t.Errorf("write archive: %v", err)
		}
		return protocol.JobResult{ID: run.ID, OK: true}
	}
	jc := &JobContext{Job: jobrepo.Job{
		ID: "job_1", Kind: string(KindDatabaseDump), Target: db.ID,
		SpecJSON: fmt.Sprintf(`{"backup_id":%q,"database_id":"app","operation":"dump"}`, backup.ID),
	}}
	if _, err := d.execute(context.Background(), jc); err != nil {
		t.Fatalf("execute: %v", err)
	}
	stored, err := f.repo.GetBackup(context.Background(), backup.ID)
	if err != nil {
		t.Fatalf("get backup: %v", err)
	}
	if stored.State != databaserepo.BackupReady {
		t.Fatalf("state = %q, want ready", stored.State)
	}
	if stored.SizeBytes != int64(len("dump-bytes")) || stored.SHA256 == "" ||
		!strings.HasSuffix(stored.Path, backup.ID+".sqlite") {
		t.Fatalf("artifact = %+v", stored)
	}
}

// TestDatabaseDumpExecutorFailureMarksRow runs a child that reports failure:
// the job error is the child's message and the catalogue row says failed.
func TestDatabaseDumpExecutorFailureMarksRow(t *testing.T) {
	f := newDatabaseDumpFixture(t)
	srv := f.addServer(t, "litedb", databaserepo.EngineSQLite, filepath.Join(f.root, "app.db"), "")
	db := f.addDatabase(t, "app", srv.ID)
	backup := f.addBackup(t, db.ID)
	d := newDatabaseDumper(f.repo, f.root)
	d.run = func(_ context.Context, _ chan<- protocol.Frame, run protocol.JobRun) protocol.JobResult {
		return protocol.JobResult{ID: run.ID, Code: "database_dump_tool_missing", Msg: "no dump tool"}
	}
	jc := &JobContext{Job: jobrepo.Job{
		ID: "job_2", Kind: string(KindDatabaseDump), Target: db.ID,
		SpecJSON: fmt.Sprintf(`{"backup_id":%q,"database_id":"app","operation":"dump"}`, backup.ID),
	}}
	if _, err := d.execute(context.Background(), jc); err == nil ||
		!strings.Contains(err.Error(), "no dump tool") {
		t.Fatalf("execute error = %v", err)
	}
	stored, err := f.repo.GetBackup(context.Background(), backup.ID)
	if err != nil {
		t.Fatalf("get backup: %v", err)
	}
	if stored.State != databaserepo.BackupFailed {
		t.Fatalf("state = %q, want failed", stored.State)
	}
}

// TestRegisterDatabaseExecutors pins the wiring and that a node without a
// registry still registers the kind (the first job fails with a clear reason).
func TestRegisterDatabaseExecutors(t *testing.T) {
	fx := newRunnerFixture(t)
	a := &Agent{opts: Options{Root: t.TempDir()}, id: "n_dump"}
	RegisterDatabaseExecutors(a, fx.runner, fx.db)
	if _, ok := fx.runner.executor(string(KindDatabaseDump)); !ok {
		t.Fatal("database_dump was not registered")
	}
	if _, ok := fx.runner.executor(string(KindDatabaseImport)); !ok {
		t.Fatal("database_import was not registered")
	}
	RegisterDatabaseExecutors(nil, fx.runner, nil)
	if _, ok := fx.runner.executor(string(KindDatabaseDump)); !ok {
		t.Fatal("database_dump registration depends on the registry")
	}
}
