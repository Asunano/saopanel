package agentcore

// P4d-6c tests for the database half of POST /v1/sites/{id}/backups/{id}/restore.
// No test starts a real scope child: siteRestoreDBRun is the seam, so every
// assertion reads the payload the production planner built while the registry,
// bindings, manifest parser and HTTP route stay production code.
//
// The happy path starts from a real include_db backup (P4d-6b) and unbinds the
// links before restoring, so the rows afterwards prove the restore wrote them.
// The refusals are the order the route promises: a missing database row, a
// missing dump and an unsafe manifest path are 409 with the site untouched; a
// refused import is a 500 that never reached the root copy, Apply or the commit.

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"saopanel/pkg/agentapi"
	"saopanel/pkg/protocol"
)

// siteRestoreDBStub records the import payloads and can fail one of them.
type siteRestoreDBStub struct {
	mu       sync.Mutex
	runs     []protocol.DatabaseRun
	contents []string
	failAt   int
	failMsg  string
}

func (st *siteRestoreDBStub) called() bool {
	st.mu.Lock()
	defer st.mu.Unlock()
	return len(st.runs) > 0
}

func (st *siteRestoreDBStub) payloads() []protocol.DatabaseRun {
	st.mu.Lock()
	defer st.mu.Unlock()
	return append([]protocol.DatabaseRun(nil), st.runs...)
}

func (st *siteRestoreDBStub) archiveContents() []string {
	st.mu.Lock()
	defer st.mu.Unlock()
	return append([]string(nil), st.contents...)
}

// stubSiteRestoreDBRuns replaces the scope start for database_import. failAt is
// the 1-based call that fails; 0 never fails. The archive is read while the
// staging tree still exists, so a test can assert the real staged bytes.
func stubSiteRestoreDBRuns(t *testing.T, failAt int, failMsg string) *siteRestoreDBStub {
	t.Helper()
	st := &siteRestoreDBStub{failAt: failAt, failMsg: failMsg}
	old := siteRestoreDBRun
	siteRestoreDBRun = func(_ *Agent, _ context.Context, _ chan<- protocol.Frame,
		run protocol.JobRun) protocol.JobResult {
		if run.Kind != string(KindDatabaseImport) || run.Database == nil {
			return protocol.JobResult{ID: run.ID, Msg: "unexpected scope payload"}
		}
		body, readErr := os.ReadFile(run.Database.Archive)
		st.mu.Lock()
		st.runs = append(st.runs, *run.Database)
		if readErr == nil {
			st.contents = append(st.contents, string(body))
		}
		n := len(st.runs)
		st.mu.Unlock()
		if readErr != nil {
			return protocol.JobResult{ID: run.ID, Msg: readErr.Error()}
		}
		if st.failAt > 0 && n == st.failAt {
			return protocol.JobResult{ID: run.ID, Msg: st.failMsg}
		}
		return protocol.JobResult{ID: run.ID, OK: true}
	}
	t.Cleanup(func() { siteRestoreDBRun = old })
	return st
}

// seedSiteRestoreDBs registers one sqlite server with two databases and binds
// both to the fixture's blog. The ids sort alpha-db, zeta-db, which is the
// import order the manifest and backup preserve.
func seedSiteRestoreDBs(t *testing.T, fx *siteBackupRestoreFixture) (string, []string) {
	t.Helper()
	source := filepath.Join(fx.base, "data", "site-restore.sqlite")
	srv := fx.addSQLiteServer(t, "sqlite-restore", source, "")
	ids := []string{"alpha-db", "zeta-db"}
	for _, id := range ids {
		fx.addDatabase(t, id, srv.ID, id)
		fx.bindDatabase(t, "blog", id, srv.ID)
	}
	return srv.ID, ids
}

// createSiteRestoreDBBackup runs the real include_db POST with a dump stub, so
// the archive carries the real manifest and one file per binding.
func createSiteRestoreDBBackup(t *testing.T, fx *siteBackupRestoreFixture) agentapi.SiteBackup {
	t.Helper()
	stubSiteDumps(t, []byte("site database dump"), "")
	rec := fx.doBackupBody(t, "blog", map[string]any{"include_db": true})
	if rec.Code != http.StatusCreated {
		t.Fatalf("seed include_db backup status = %d, want 201 (%s)", rec.Code, rec.Body)
	}
	return dataAs[siteBackupCreateResult](t, envelopeOf(t, rec)).Backup
}

func unbindSiteRestoreDBs(t *testing.T, fx *siteBackupRestoreFixture, ids []string) {
	t.Helper()
	for _, id := range ids {
		if err := fx.s.siteDatabaseRepo().UnbindSiteDatabase(
			context.Background(), "blog", id); err != nil {
			t.Fatalf("unbind %s: %v", id, err)
		}
	}
}

// siteRestoreDBBinding is one stored link, in query order.
type siteRestoreDBBinding struct {
	databaseID, serverID, purpose string
}

func siteRestoreDBBindings(t *testing.T, fx *siteBackupRestoreFixture,
	siteID string) []siteRestoreDBBinding {
	t.Helper()
	rows, err := fx.db.SQL().Query(`SELECT database_id, server_id, purpose
		FROM sp_site_databases WHERE site_id = ? ORDER BY database_id`, siteID)
	if err != nil {
		t.Fatalf("read bindings: %v", err)
	}
	defer rows.Close()
	out := make([]siteRestoreDBBinding, 0, 2)
	for rows.Next() {
		var row siteRestoreDBBinding
		if err := rows.Scan(&row.databaseID, &row.serverID, &row.purpose); err != nil {
			t.Fatalf("scan binding: %v", err)
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("read bindings: %v", err)
	}
	return out
}

// writeSiteRestoreDBArchive rewrites a backup path with the given entries. The
// tests use it to remove a dump or put an unsafe path in the manifest while the
// catalogue row stays ready.
func writeSiteRestoreDBArchive(t *testing.T, path string, entries map[string]string) {
	t.Helper()
	names := make([]string, 0, len(entries))
	for name := range entries {
		names = append(names, name)
	}
	sort.Strings(names)
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, name := range names {
		// tarGzEntries strips the trailing slash, so a key that is a prefix of
		// another entry is restored as the directory it was.
		if siteRestoreDBArchiveDir(entries, name) {
			hdr := &tar.Header{
				Name: name + "/", Mode: 0o755, Typeflag: tar.TypeDir,
				ModTime: time.Unix(0, 0),
			}
			if err := tw.WriteHeader(hdr); err != nil {
				t.Fatalf("write tar dir %s: %v", name, err)
			}
			continue
		}
		body := []byte(entries[name])
		hdr := &tar.Header{
			Name: name, Mode: 0o600, Size: int64(len(body)),
			Typeflag: tar.TypeReg, ModTime: time.Unix(0, 0),
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatalf("write tar header %s: %v", name, err)
		}
		if _, err := tw.Write(body); err != nil {
			t.Fatalf("write tar entry %s: %v", name, err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatalf("close tar: %v", err)
	}
	if err := gz.Close(); err != nil {
		t.Fatalf("close gzip: %v", err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o600); err != nil {
		t.Fatalf("write archive: %v", err)
	}
}

// siteRestoreDBArchiveDir reports whether name is a directory key: another
// entry lives under it.
func siteRestoreDBArchiveDir(entries map[string]string, name string) bool {
	prefix := name + "/"
	for other := range entries {
		if strings.HasPrefix(other, prefix) {
			return true
		}
	}
	return false
}

// putSiteRestoreDBManifest replaces the JSON manifest in an entry map.
func putSiteRestoreDBManifest(t *testing.T, entries map[string]string,
	manifest siteBackupDBManifest) {
	t.Helper()
	raw, err := json.Marshal(manifest)
	if err != nil {
		t.Fatalf("marshal manifest: %v", err)
	}
	entries[siteBackupDBSourceName+"/"+siteBackupDBManifestName] = string(raw)
}

// assertSiteRestoreDBRuns checks the import payloads: manifest order, a
// restore verb, the staged dump under databases/, a safety path next to it and
// no dump-only option carried over.
func assertSiteRestoreDBRuns(t *testing.T, runs []protocol.DatabaseRun,
	contents []string, ids []string) {
	t.Helper()
	if len(runs) != len(ids) || len(contents) != len(ids) {
		t.Fatalf("import runs/contents = %d/%d, want %d", len(runs), len(contents), len(ids))
	}
	for i, id := range ids {
		run := runs[i]
		if run.Database != id {
			t.Fatalf("run %d database = %q, want %q", i, run.Database, id)
		}
		if run.Operation != databaseRestoreOperation {
			t.Fatalf("run %d operation = %q, want %q", i, run.Operation, databaseRestoreOperation)
		}
		if run.Engine != databaseDumpEngineSQLite || run.SQLite == "" {
			t.Fatalf("run %d engine/sqlite = %q/%q", i, run.Engine, run.SQLite)
		}
		if filepath.Base(run.Archive) != id+".sql" {
			t.Fatalf("run %d archive = %q, want %s.sql", i, run.Archive, id)
		}
		if filepath.Base(filepath.Dir(run.Archive)) != siteBackupDBSourceName {
			t.Fatalf("run %d archive is not under databases/: %q", i, run.Archive)
		}
		if run.Staging != run.Archive+databaseSafetySuffix {
			t.Fatalf("run %d staging = %q, want archive+.safety", i, run.Staging)
		}
		if run.ImportBin != "" {
			t.Fatalf("run %d import bin = %q, want empty for sqlite", i, run.ImportBin)
		}
		if run.Prefix != "" || run.PublishUser != "" || run.Keep != 0 {
			t.Fatalf("run %d kept dump-only options: %+v", i, run)
		}
		if contents[i] != "site database dump" {
			t.Fatalf("run %d archive bytes = %q, want the dump", i, contents[i])
		}
	}
}

// TestAPISiteBackupRestoreDBNoManifest is the P3c bundle: without databases/
// the restore is exactly the old one, no registry read and no import.
func TestAPISiteBackupRestoreDBNoManifest(t *testing.T) {
	fx := newSiteBackupRestoreFixture(t)
	fx.createBlog(t)
	backup := fx.createBackup(t, "blog")
	stub := stubSiteRestoreDBRuns(t, 0, "")

	rec := fx.doRestore(t, "blog", backup.ID, confirmBody(backup.ID))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (%s)", rec.Code, rec.Body)
	}
	if stub.called() {
		t.Fatalf("an import ran for a bundle without databases/: %+v", stub.payloads())
	}
	if config, resource := fx.siteVersions(t, "blog"); config != 2 || resource != 2 {
		t.Fatalf("site versions = %d/%d, want 2/2", config, resource)
	}
	if rows := siteRestoreDBBindings(t, fx, "blog"); len(rows) != 0 {
		t.Fatalf("bindings = %+v, want none", rows)
	}
}

// TestAPISiteBackupRestoreDBImportsAndBinds is the happy path: the manifest's
// two dumps import in binding order before the root/apply, and the commit is
// followed by the two sp_site_databases rows.
func TestAPISiteBackupRestoreDBImportsAndBinds(t *testing.T) {
	fx := newSiteBackupRestoreFixture(t)
	fx.createBlog(t)
	serverID, ids := seedSiteRestoreDBs(t, fx)
	backup := createSiteRestoreDBBackup(t, fx)
	unbindSiteRestoreDBs(t, fx, ids)
	stub := stubSiteRestoreDBRuns(t, 0, "")

	rec := fx.doRestore(t, "blog", backup.ID, confirmBody(backup.ID))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (%s)", rec.Code, rec.Body)
	}
	if config, resource := fx.siteVersions(t, "blog"); config != 2 || resource != 2 {
		t.Fatalf("site versions = %d/%d, want 2/2", config, resource)
	}
	assertSiteRestoreDBRuns(t, stub.payloads(), stub.archiveContents(), ids)
	bindings := siteRestoreDBBindings(t, fx, "blog")
	if len(bindings) != len(ids) {
		t.Fatalf("bindings = %+v, want %d", bindings, len(ids))
	}
	for i, id := range ids {
		if bindings[i].databaseID != id || bindings[i].serverID != serverID ||
			bindings[i].purpose != "" {
			t.Fatalf("binding %d = %+v, want %s/%s/empty", i, bindings[i], id, serverID)
		}
	}
}
