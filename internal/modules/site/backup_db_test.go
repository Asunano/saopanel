package site

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"saopanel/internal/backup"
	"saopanel/internal/jobs"
	sitemodel "saopanel/internal/site"
	"saopanel/pkg/protocol"
)

type fakeBackupCatalog struct {
	*fakeStore
	backups map[string]sitemodel.Backup
}

func newFakeBackupCatalog() *fakeBackupCatalog {
	return &fakeBackupCatalog{
		fakeStore: newFakeStore(),
		backups:   map[string]sitemodel.Backup{},
	}
}

func (f *fakeBackupCatalog) InsertBackup(_ context.Context, b sitemodel.Backup) error {
	f.backups[b.ID] = b
	return nil
}

func (f *fakeBackupCatalog) GetBackup(_ context.Context, id string) (sitemodel.Backup, error) {
	b, ok := f.backups[id]
	if !ok {
		return sitemodel.Backup{}, sitemodel.ErrBackupNotFound
	}
	return b, nil
}

func (f *fakeBackupCatalog) ListBackups(_ context.Context, siteID string) ([]sitemodel.BackupMeta, error) {
	out := make([]sitemodel.BackupMeta, 0, len(f.backups))
	for _, b := range f.backups {
		if b.SiteID == siteID && b.State != sitemodel.BackupDeleted {
			out = append(out, b.Meta())
		}
	}
	return out, nil
}

func (f *fakeBackupCatalog) SetBackupJob(_ context.Context, id, jobID string) error {
	b := f.backups[id]
	b.JobID = jobID
	f.backups[id] = b
	return nil
}

func (f *fakeBackupCatalog) MarkBackupReady(_ context.Context, id string, size int64,
	sha, configSHA, filesSHA string, files int64, now time.Time) error {
	b := f.backups[id]
	b.State, b.SizeBytes, b.SHA256 = sitemodel.BackupReady, size, sha
	b.ConfigSHA256, b.FilesSHA256, b.FilesCount = configSHA, filesSHA, files
	b.FinishedAt = &now
	f.backups[id] = b
	return nil
}

func (f *fakeBackupCatalog) SetBackupDBIncluded(_ context.Context, id string, included bool) error {
	b := f.backups[id]
	b.DBIncluded = included
	f.backups[id] = b
	return nil
}

func (f *fakeBackupCatalog) MarkBackupFailed(_ context.Context, id, msg string, now time.Time) error {
	b := f.backups[id]
	b.State, b.Message, b.FinishedAt = sitemodel.BackupFailed, msg, &now
	f.backups[id] = b
	return nil
}

func (f *fakeBackupCatalog) MarkBackupDeleted(_ context.Context, id string, now time.Time) error {
	b := f.backups[id]
	b.State, b.DeletedAt = sitemodel.BackupDeleted, &now
	f.backups[id] = b
	return nil
}

func (f *fakeBackupCatalog) ReadyBackups(_ context.Context, siteID string) ([]sitemodel.BackupMeta, error) {
	out := make([]sitemodel.BackupMeta, 0, len(f.backups))
	for _, b := range f.backups {
		if b.SiteID == siteID && b.State == sitemodel.BackupReady {
			out = append(out, b.Meta())
		}
	}
	return out, nil
}

type fakeDatabaseBackups struct {
	dumps     map[string]backup.DatabaseSource
	dumpErr   map[string]error
	restore   []backup.DatabaseRestoreResult
	discarded []string
}

func (f *fakeDatabaseBackups) DumpSiteDatabase(_ context.Context, serverID, database, backupName string) (backup.DatabaseSource, error) {
	key := serverID + ":" + database
	if err := f.dumpErr[key]; err != nil {
		return backup.DatabaseSource{}, err
	}
	source := f.dumps[key]
	source.ServerID, source.Database, source.BackupName = serverID, database, backupName
	return source, nil
}

func (f *fakeDatabaseBackups) RestoreSiteDatabase(_ context.Context, serverID, database, _ string,
	_ string, _ int64, _ string) (backup.DatabaseRestoreResult, error) {
	for i, result := range f.restore {
		if result.ServerID == serverID && result.Database == database {
			f.restore = append(f.restore[:i], f.restore[i+1:]...)
			return result, nil
		}
	}
	return backup.DatabaseRestoreResult{
		ServerID: serverID, Database: database, OK: true, State: "restored",
	}, nil
}

func (f *fakeDatabaseBackups) DiscardSiteDatabaseDump(_ context.Context, serverID, database, backupName string) error {
	f.discarded = append(f.discarded, serverID+":"+database+":"+backupName)
	return nil
}

type fakeBackupQueue struct {
	spec      jobs.Spec
	submitErr error
}

func (f *fakeBackupQueue) Submit(ctx context.Context, spec jobs.Spec) (jobs.Job, bool, error) {
	f.spec = spec
	if f.submitErr != nil {
		return jobs.Job{}, false, f.submitErr
	}
	if spec.Backup != nil {
		switch spec.Kind {
		case jobs.KindSiteBackup:
			req := backup.CreateRequest{
				BackupID: spec.Backup.ID, SiteID: spec.Backup.SiteID,
				SiteJSON: spec.Backup.SiteJSON, Conf: spec.Backup.Conf,
				Root: spec.Backup.Root, Archive: spec.Backup.Archive,
				CreatedAt: time.Now().UTC(),
			}
			req.Databases = protocolDatabaseSources(spec.Backup.Databases)
			if _, err := backup.CreateArchive(ctx, req); err != nil {
				return jobs.Job{}, false, err
			}
		case jobs.KindSiteRestore, jobs.KindSiteClone:
			if _, err := backup.StageArchive(ctx, backup.StageRequest{
				Archive: spec.Backup.Archive, Dir: spec.Backup.Staging,
				ExpectedSiteID: spec.Backup.SiteID,
			}); err != nil {
				return jobs.Job{}, false, err
			}
		}
	}
	return jobs.Job{ID: "j1", Status: jobs.StatusSucceeded}, false, nil
}

func (f *fakeBackupQueue) Get(_ context.Context, id string) (jobs.Job, error) {
	return jobs.Job{ID: id, Status: jobs.StatusSucceeded}, nil
}

func protocolDatabaseSources(dumps []protocol.BackupDatabase) []backup.DatabaseSource {
	out := make([]backup.DatabaseSource, 0, len(dumps))
	for _, dump := range dumps {
		out = append(out, backup.DatabaseSource{
			ServerID: dump.ServerID, Database: dump.Database, Engine: dump.Engine,
			Tool: dump.Tool, Charset: dump.Charset, BackupName: dump.BackupName,
			SourcePath: dump.SourcePath, SizeBytes: dump.SizeBytes,
			SHA256: dump.SHA256, CreatedAt: dump.CreatedAt,
		})
	}
	return out
}

func TestCreateBackupWithTwoDatabaseDumps(t *testing.T) {
	dir := t.TempDir()
	st := newFakeBackupCatalog()
	site := sitemodel.Site{
		ID: "blog", Name: "Blog", Domains: []string{"blog.test"},
		Root: filepath.Join(dir, "www", "blog"), Runtime: sitemodel.RuntimeStatic,
	}
	st.rows["blog"] = site
	confDir := filepath.Join(dir, "site-conf")
	if err := os.MkdirAll(confDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(confDir, "blog.conf"), []byte("server { listen 80; }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	dumps := &fakeDatabaseBackups{
		dumps: map[string]backup.DatabaseSource{
			"mariadb:app":   dumpSourceFromBody(t, dir, "app.sql", "app"),
			"postgres:shop": dumpSourceFromBody(t, dir, "shop.sql", "shop"),
		},
		dumpErr: map[string]error{},
	}
	bindings := &fakeBindings{rows: []sitemodel.SiteDatabase{
		{SiteID: "blog", ServerID: "postgres", DatabaseID: "postgres:shop", DatabaseName: "shop"},
		{SiteID: "blog", ServerID: "mariadb", DatabaseID: "mariadb:app", DatabaseName: "app"},
	}}
	m := New(Deps{
		Store: st, Backups: st, Bindings: bindings, Databases: dumps,
		ConfDir: confDir, WebRoot: filepath.Join(dir, "www"),
		BackupDir: filepath.Join(dir, "backups"), Node: "local", Logger: testLogger(),
	})
	queue := &fakeBackupQueue{}
	m.jobs = queue
	res, err := m.CreateBackup(adminContext(), "blog", "admin", "site.backup", "", true)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Backup.DBIncluded || len(res.Backup.Databases) != 2 {
		t.Fatalf("backup = %+v", res.Backup)
	}
	if len(queue.spec.Backup.Databases) != 2 {
		t.Fatalf("job databases = %+v", queue.spec.Backup.Databases)
	}
	if queue.spec.Backup.Databases[0].ServerID != "mariadb" {
		t.Fatalf("dump order = %+v", queue.spec.Backup.Databases)
	}
	side, err := backup.ReadSidecar(res.Backup.Path)
	if err != nil {
		t.Fatal(err)
	}
	if len(side.Databases) != 2 || side.DatabaseBytes == 0 {
		t.Fatalf("sidecar = %+v", side)
	}
	if len(dumps.discarded) != 2 {
		t.Fatalf("discarded = %+v", dumps.discarded)
	}
}

func TestCreateBackupDatabaseDumpFailureDoesNotSubmitArchive(t *testing.T) {
	dir := t.TempDir()
	st := newFakeBackupCatalog()
	st.rows["blog"] = sitemodel.Site{
		ID: "blog", Name: "Blog", Domains: []string{"blog.test"},
		Root: filepath.Join(dir, "www", "blog"), Runtime: sitemodel.RuntimeStatic,
	}
	confDir := filepath.Join(dir, "site-conf")
	if err := os.MkdirAll(confDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(confDir, "blog.conf"), []byte("server { listen 80; }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	dumps := &fakeDatabaseBackups{
		dumps: map[string]backup.DatabaseSource{
			"mariadb:app": dumpSourceFromBody(t, dir, "app.sql", "app"),
		},
		dumpErr: map[string]error{"postgres:shop": errors.New("dump failed")},
	}
	bindings := &fakeBindings{rows: []sitemodel.SiteDatabase{
		{SiteID: "blog", ServerID: "mariadb", DatabaseID: "mariadb:app", DatabaseName: "app"},
		{SiteID: "blog", ServerID: "postgres", DatabaseID: "postgres:shop", DatabaseName: "shop"},
	}}
	m := New(Deps{
		Store: st, Backups: st, Bindings: bindings, Databases: dumps,
		ConfDir: confDir, WebRoot: filepath.Join(dir, "www"),
		BackupDir: filepath.Join(dir, "backups"), Node: "local", Logger: testLogger(),
	})
	queue := &fakeBackupQueue{}
	m.jobs = queue
	if _, err := m.CreateBackup(adminContext(), "blog", "admin", "site.backup", "", true); codeOf(err) != CodeBackupDBFailed {
		t.Fatalf("error = %v", err)
	}
	if queue.spec.Kind != "" {
		t.Fatalf("archive job was submitted: %+v", queue.spec)
	}
	if len(dumps.discarded) != 1 {
		t.Fatalf("discarded = %+v", dumps.discarded)
	}
	for _, b := range st.backups {
		if b.State != sitemodel.BackupFailed {
			t.Fatalf("backup state = %s", b.State)
		}
	}
}

func TestRestoreBackupDatabasesReportsPartialFailure(t *testing.T) {
	m := New(Deps{Databases: &fakeDatabaseBackups{
		restore: []backup.DatabaseRestoreResult{
			{ServerID: "mariadb", Database: "app", OK: true, State: "restored"},
			{ServerID: "postgres", Database: "shop", State: "failed", Message: "import failed"},
		},
	}, Logger: testLogger()})
	manifest := backup.Manifest{
		DBIncluded: true,
		Databases: []backup.DatabaseDump{
			{ServerID: "mariadb", Database: "app", Engine: "mysql", Entry: "databases/0001.sql", SizeBytes: 1, SHA256: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},
			{ServerID: "postgres", Database: "shop", Engine: "postgres", Entry: "databases/0002.sql", SizeBytes: 2, SHA256: "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"},
		},
	}
	out := m.restoreBackupDatabases(context.Background(), "blog", t.TempDir(), manifest)
	if out.Err == nil || !out.AnyRestored || len(out.Results) != 2 {
		t.Fatalf("outcome = %+v", out)
	}
	if !out.Results[0].OK || out.Results[1].OK || out.Results[1].State != "failed" {
		t.Fatalf("results = %+v", out.Results)
	}
}

func dumpSourceFromBody(t *testing.T, dir, name, body string) backup.DatabaseSource {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	size, sha, err := backup.FileDigest(path)
	if err != nil {
		t.Fatal(err)
	}
	return backup.DatabaseSource{
		Engine: "mysql", Tool: "mariadb-dump", SourcePath: path,
		SizeBytes: size, SHA256: sha, CreatedAt: time.Now().UTC(),
	}
}
