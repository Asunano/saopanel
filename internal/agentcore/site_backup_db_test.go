package agentcore

// P4d-6b tests for include_db on POST /v1/sites/{id}/backups. No test starts a
// real scope child: the dump seam (siteBackupDBRun) writes the artifact the
// child would have written, so every assertion reads real archive bytes while
// the registry, bindings, planner and HTTP route stay production code.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"saopanel/internal/core/databaserepo"
	"saopanel/pkg/protocol"
)

// siteDumpStub records the scope payloads and optionally fails.
type siteDumpStub struct {
	mu      sync.Mutex
	runs    []protocol.DatabaseRun
	content []byte
	failMsg string
}

func (st *siteDumpStub) called() bool {
	st.mu.Lock()
	defer st.mu.Unlock()
	return len(st.runs) > 0
}

func (st *siteDumpStub) payloads() []protocol.DatabaseRun {
	st.mu.Lock()
	defer st.mu.Unlock()
	return append([]protocol.DatabaseRun(nil), st.runs...)
}

// stubSiteDumps replaces the scope start. A failure message returns a failed
// JobResult; otherwise the stub writes content to the run's archive path.
func stubSiteDumps(t *testing.T, content []byte, failMsg string) *siteDumpStub {
	t.Helper()
	st := &siteDumpStub{content: content, failMsg: failMsg}
	old := siteBackupDBRun
	siteBackupDBRun = func(_ *Agent, _ context.Context, _ chan<- protocol.Frame,
		run protocol.JobRun) protocol.JobResult {
		if run.Kind != string(KindDatabaseDump) || run.Database == nil {
			return protocol.JobResult{ID: run.ID, Msg: "unexpected scope payload"}
		}
		st.mu.Lock()
		st.runs = append(st.runs, *run.Database)
		st.mu.Unlock()
		if st.failMsg != "" {
			return protocol.JobResult{ID: run.ID, Msg: st.failMsg}
		}
		if err := os.WriteFile(run.Database.Archive, st.content, 0o600); err != nil {
			return protocol.JobResult{ID: run.ID, Msg: err.Error()}
		}
		return protocol.JobResult{ID: run.ID, OK: true}
	}
	t.Cleanup(func() { siteBackupDBRun = old })
	return st
}

// doBackupBody sends the POST with the given JSON body.
func (fx *siteBackupFixture) doBackupBody(t *testing.T, id string,
	body any) *httptest.ResponseRecorder {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("marshal backup body: %v", err)
	}
	req := httptest.NewRequest(http.MethodPost, apiPathSites+"/"+id+"/backups",
		bytes.NewReader(raw))
	req.Header.Set("Authorization", "Bearer "+fx.apiTok)
	req.Header.Set("X-Request-Id", "req_site_backup_db_01")
	rec := httptest.NewRecorder()
	fx.s.ServeHTTP(rec, req)
	return rec
}

func (fx *siteBackupFixture) addSQLiteServer(t *testing.T, id, listen,
	secretRef string) databaserepo.Server {
	t.Helper()
	srv, err := fx.s.dbrepo.CreateServer(context.Background(), databaserepo.Server{
		ID: id, Engine: databaserepo.EngineSQLite, Name: "SQLite " + id,
		Listen: listen, ManagementMode: databaserepo.ManagementAdopted,
		SecretRef: secretRef,
	})
	if err != nil {
		t.Fatalf("seed sqlite server %s: %v", id, err)
	}
	return srv
}

func (fx *siteBackupFixture) addDatabase(t *testing.T, id, serverID, name string) {
	t.Helper()
	if _, err := fx.s.dbrepo.CreateDatabase(context.Background(),
		databaserepo.Database{ID: id, ServerID: serverID, Name: name}); err != nil {
		t.Fatalf("seed database %s: %v", id, err)
	}
}

func (fx *siteBackupFixture) bindDatabase(t *testing.T, siteID, databaseID, serverID string) {
	t.Helper()
	if err := fx.s.siteDatabaseRepo().BindSiteDatabase(context.Background(),
		siteID, databaseID, serverID, ""); err != nil {
		t.Fatalf("bind %s to %s: %v", databaseID, siteID, err)
	}
}

func (fx *siteBackupFixture) siteDBScratchDir(siteID string) string {
	return filepath.Join(fx.base, "state", "work",
		siteBackupDBDirPrefix+siteBackupDBSafeName(siteID))
}

func assertNoScratch(t *testing.T, fx *siteBackupFixture, siteID string) {
	t.Helper()
	if _, err := os.Stat(fx.siteDBScratchDir(siteID)); !os.IsNotExist(err) {
		t.Fatalf("site database scratch dir still exists (err=%v)", err)
	}
}

func (fx *siteBackupFixture) backupCount(t *testing.T, siteID string) int {
	t.Helper()
	var n int
	if err := fx.db.SQL().QueryRow(
		`SELECT COUNT(*) FROM sp_site_backups WHERE site_id = ?`, siteID).Scan(&n); err != nil {
		t.Fatalf("count backups: %v", err)
	}
	return n
}

func backupManifest(t *testing.T, entries map[string]string) siteBackupDBManifest {
	t.Helper()
	raw, ok := entries["databases/"+siteBackupDBManifestName]
	if !ok {
		t.Fatalf("archive has no database manifest: %v", entries)
	}
	var m siteBackupDBManifest
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		t.Fatalf("database manifest is not JSON: %v (%s)", err, raw)
	}
	return m
}

// TestAPISiteBackupIncludeDBNoBindings is the documented degradation: asked
// for databases, none bound, backup still 201 with an empty manifest.
func TestAPISiteBackupIncludeDBNoBindings(t *testing.T) {
	fx := newSiteBackupFixture(t)
	fx.createBlog(t)
	stub := stubSiteDumps(t, nil, "")

	rec := fx.doBackupBody(t, "blog", map[string]any{"include_db": true})
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201 (%s)", rec.Code, rec.Body)
	}
	out := dataAs[siteBackupCreateResult](t, envelopeOf(t, rec)).Backup
	if out.DBIncluded {
		t.Fatalf("db_included = true without a binding")
	}
	if !strings.Contains(out.Message, "no bound databases") {
		t.Fatalf("message = %q, want the no-binding note", out.Message)
	}
	manifest := backupManifest(t, tarGzEntries(t, out.Path))
	if manifest.Format != siteBackupDBManifestFormat || len(manifest.Databases) != 0 {
		t.Fatalf("manifest = %+v, want format 1 and no dumps", manifest)
	}
	if stub.called() {
		t.Fatalf("a dump ran without a binding")
	}
	if row := fx.backupRow(t, out.ID); row.dbIncluded != 0 {
		t.Fatalf("row db_included = %d, want 0", row.dbIncluded)
	}
	assertNoScratch(t, fx, "blog")
}

// TestAPISiteBackupIncludeDBWithSQLite is the happy path: a sqlite binding
// produces databases/<db>.sql plus a manifest describing it.
func TestAPISiteBackupIncludeDBWithSQLite(t *testing.T) {
	fx := newSiteBackupFixture(t)
	fx.createBlog(t)
	source := filepath.Join(fx.base, "data", "app.sqlite")
	srv := fx.addSQLiteServer(t, "sqlite-main", source, "")
	fx.addDatabase(t, "app", srv.ID, "app")
	fx.bindDatabase(t, "blog", "app", srv.ID)
	payload := []byte("SQLite format 3\x00site dump")
	stub := stubSiteDumps(t, payload, "")

	rec := fx.doBackupBody(t, "blog", map[string]any{"include_db": true})
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201 (%s)", rec.Code, rec.Body)
	}
	out := dataAs[siteBackupCreateResult](t, envelopeOf(t, rec)).Backup
	if !out.DBIncluded {
		t.Fatalf("db_included = false with one binding")
	}
	entries := tarGzEntries(t, out.Path)
	if string(entries["databases/app.sql"]) != string(payload) {
		t.Fatalf("databases/app.sql = %q, want the dump bytes", entries["databases/app.sql"])
	}
	manifest := backupManifest(t, entries)
	if len(manifest.Databases) != 1 {
		t.Fatalf("manifest = %+v, want one dump", manifest)
	}
	want := siteBackupDBEntry{
		DatabaseID: "app", ServerID: srv.ID, Name: "app", Engine: "sqlite",
		File: "databases/app.sql", SizeBytes: int64(len(payload)),
		SHA256: siteBackupDBDigest(payload),
	}
	if manifest.Databases[0] != want {
		t.Fatalf("manifest entry = %+v, want %+v", manifest.Databases[0], want)
	}
	runs := stub.payloads()
	if len(runs) != 1 {
		t.Fatalf("dump runs = %d, want 1", len(runs))
	}
	wantArchive := filepath.Join(fx.base, "state", "work", "site-db-blog", "app.sql")
	if runs[0].Engine != "sqlite" || runs[0].Operation != "backup" ||
		runs[0].SQLite != source || runs[0].Archive != wantArchive {
		t.Fatalf("scope payload = %+v", runs[0])
	}
	if row := fx.backupRow(t, out.ID); row.dbIncluded != 1 {
		t.Fatalf("row db_included = %d, want 1", row.dbIncluded)
	}
	assertNoScratch(t, fx, "blog")
}

// TestAPISiteBackupIncludeDBDumpFailure keeps the all-or-nothing rule: a
// failed dump leaves no backup row, no archive and no scratch directory.
func TestAPISiteBackupIncludeDBDumpFailure(t *testing.T) {
	fx := newSiteBackupFixture(t)
	fx.createBlog(t)
	srv := fx.addSQLiteServer(t, "sqlite-main",
		filepath.Join(fx.base, "data", "app.sqlite"), "")
	fx.addDatabase(t, "app", srv.ID, "app")
	fx.bindDatabase(t, "blog", "app", srv.ID)
	stub := stubSiteDumps(t, nil, "simulated dump failure")

	rec := fx.doBackupBody(t, "blog", map[string]any{"include_db": true})
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500 (%s)", rec.Code, rec.Body)
	}
	if env := envelopeOf(t, rec); env.Error == nil || env.Error.Code != codeSiteBackupDBFailed {
		t.Fatalf("envelope = %+v, want %s", env, codeSiteBackupDBFailed)
	}
	if strings.Contains(rec.Body.String(), "simulated") {
		t.Fatalf("response leaked the child message: %s", rec.Body)
	}
	if !stub.called() {
		t.Fatalf("the stub was not called")
	}
	if n := fx.backupCount(t, "blog"); n != 0 {
		t.Fatalf("backup rows = %d, want 0 after a failed dump", n)
	}
	if _, err := os.Stat(fx.backupDir("blog")); !os.IsNotExist(err) {
		t.Fatalf("backup dir exists after a refused backup: %v", err)
	}
	assertNoScratch(t, fx, "blog")
}

// TestAPISiteBackupIncludeDBUnknownDatabase refuses a binding that no longer
// resolves through databaserepo instead of silently skipping its dump.
func TestAPISiteBackupIncludeDBUnknownDatabase(t *testing.T) {
	fx := newSiteBackupFixture(t)
	fx.createBlog(t)
	fx.bindDatabase(t, "blog", "ghost", "sqlite-missing")
	stub := stubSiteDumps(t, nil, "")

	rec := fx.doBackupBody(t, "blog", map[string]any{"include_db": true})
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500 (%s)", rec.Code, rec.Body)
	}
	if stub.called() {
		t.Fatalf("a dump ran for a database outside the registry")
	}
	if n := fx.backupCount(t, "blog"); n != 0 {
		t.Fatalf("backup rows = %d, want 0", n)
	}
	assertNoScratch(t, fx, "blog")
}

// TestAPISiteBackupIncludeDBManifestNoSecret proves the manifest and archive
// carry no credential even when the server needs a DSN file.
func TestAPISiteBackupIncludeDBManifestNoSecret(t *testing.T) {
	fx := newSiteBackupFixture(t)
	fx.createBlog(t)
	source := filepath.Join(fx.base, "data", "secret.sqlite")
	ref := "state/secrets/databases/sqlite.dsn"
	dsnPath := filepath.Join(fx.base, filepath.FromSlash(ref))
	if err := os.MkdirAll(filepath.Dir(dsnPath), 0o700); err != nil {
		t.Fatalf("mkdir secrets: %v", err)
	}
	dsn := "sqlite://" + source + "?password=topsecret"
	if err := os.WriteFile(dsnPath, []byte(dsn), 0o600); err != nil {
		t.Fatalf("write dsn: %v", err)
	}
	srv := fx.addSQLiteServer(t, "sqlite-secret", "", ref)
	fx.addDatabase(t, "app", srv.ID, "app")
	fx.bindDatabase(t, "blog", "app", srv.ID)
	stubSiteDumps(t, []byte("dump-without-credentials"), "")

	rec := fx.doBackupBody(t, "blog", map[string]any{"include_db": true})
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201 (%s)", rec.Code, rec.Body)
	}
	out := dataAs[siteBackupCreateResult](t, envelopeOf(t, rec)).Backup
	for name, body := range tarGzEntries(t, out.Path) {
		lower := strings.ToLower(body)
		if strings.Contains(lower, "topsecret") || strings.Contains(lower, "password") ||
			strings.Contains(body, "sqlite://") {
			t.Fatalf("archive entry %s leaked the DSN: %s", name, body)
		}
	}
	if strings.Contains(rec.Body.String(), "topsecret") {
		t.Fatalf("response leaked the DSN: %s", rec.Body)
	}
	assertNoScratch(t, fx, "blog")
}

// TestAPISiteBackupIncludeDBFalse pins the body decode: an explicit false is
// exactly the empty-body P3c backup.
func TestAPISiteBackupIncludeDBFalse(t *testing.T) {
	fx := newSiteBackupFixture(t)
	fx.createBlog(t)
	stub := stubSiteDumps(t, nil, "")

	rec := fx.doBackupBody(t, "blog", map[string]any{"include_db": false})
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201 (%s)", rec.Code, rec.Body)
	}
	out := dataAs[siteBackupCreateResult](t, envelopeOf(t, rec)).Backup
	if out.DBIncluded {
		t.Fatalf("db_included = true with include_db=false")
	}
	for name := range tarGzEntries(t, out.Path) {
		if strings.HasPrefix(name, "databases/") {
			t.Fatalf("archive has %q with include_db=false", name)
		}
	}
	if stub.called() {
		t.Fatalf("a dump ran with include_db=false")
	}
	assertNoScratch(t, fx, "blog")
}

func siteBackupDBDigest(raw []byte) string {
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}
