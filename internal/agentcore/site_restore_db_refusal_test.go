package agentcore

// P4d-6c refusal tests for the database half of the site backup restore. The
// fixtures and the fake scope seam live in site_restore_db_p4d6c_test.go; these
// cases prove each refusal happens before the site's root, configuration or
// version move.

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestAPISiteBackupRestoreDBDatabaseMissing is the first 409: a manifest entry
// whose registry row is gone refuses the restore before any import and leaves
// the site's configuration and root as they were.
func TestAPISiteBackupRestoreDBDatabaseMissing(t *testing.T) {
	fx := newSiteBackupRestoreFixture(t)
	fx.createBlog(t)
	_, ids := seedSiteRestoreDBs(t, fx)
	backup := createSiteRestoreDBBackup(t, fx)
	if err := fx.s.dbrepo.DeleteDatabase(context.Background(), ids[0]); err != nil {
		t.Fatalf("delete database %s: %v", ids[0], err)
	}
	assertSiteRestoreDBUntouched(t, fx, "broken root")
	stub := stubSiteRestoreDBRuns(t, 0, "")

	rec := fx.doRestore(t, "blog", backup.ID, confirmBody(backup.ID))
	err := wantAPIError(t, rec, http.StatusConflict, codeSiteBackupDatabaseMissing)
	if got := err.Details["database"]; got != ids[0] {
		t.Fatalf("details.database = %v, want %q", got, ids[0])
	}
	if stub.called() {
		t.Fatalf("an import ran after the database row was gone")
	}
	assertSiteRestoreDBUnchanged(t, fx, "broken root")
}

// TestAPISiteBackupRestoreDBArchiveMissing is the other 409: the manifest is
// readable but names a dump the archive does not contain.
func TestAPISiteBackupRestoreDBArchiveMissing(t *testing.T) {
	fx := newSiteBackupRestoreFixture(t)
	fx.createBlog(t)
	_, ids := seedSiteRestoreDBs(t, fx)
	backup := createSiteRestoreDBBackup(t, fx)
	entries := tarGzEntries(t, backup.Path)
	delete(entries, siteBackupDBSourceName+"/"+ids[0]+".sql")
	writeSiteRestoreDBArchive(t, backup.Path, entries)
	assertSiteRestoreDBUntouched(t, fx, "broken root")
	stub := stubSiteRestoreDBRuns(t, 0, "")

	rec := fx.doRestore(t, "blog", backup.ID, confirmBody(backup.ID))
	wantAPIError(t, rec, http.StatusConflict, codeSiteBackupDatabaseMissing)
	if stub.called() {
		t.Fatalf("an import ran for a dump the archive does not carry")
	}
	assertSiteRestoreDBUnchanged(t, fx, "broken root")
}

// TestAPISiteBackupRestoreDBManifestPathEscape refuses every manifest shape
// that is not databases/<basename>: traversal, absolute paths and a nested
// name. The site is untouched each time.
func TestAPISiteBackupRestoreDBManifestPathEscape(t *testing.T) {
	fx := newSiteBackupRestoreFixture(t)
	fx.createBlog(t)
	_, ids := seedSiteRestoreDBs(t, fx)
	backup := createSiteRestoreDBBackup(t, fx)
	stub := stubSiteRestoreDBRuns(t, 0, "")

	for _, file := range []string{
		"../" + ids[0] + ".sql",
		siteBackupDBSourceName + "/../" + ids[0] + ".sql",
		"/etc/passwd",
		siteBackupDBSourceName + "/nested/" + ids[0] + ".sql",
	} {
		t.Run(file, func(t *testing.T) {
			entries := tarGzEntries(t, backup.Path)
			manifest := backupManifest(t, entries)
			manifest.Databases[0].File = file
			putSiteRestoreDBManifest(t, entries, manifest)
			writeSiteRestoreDBArchive(t, backup.Path, entries)

			rec := fx.doRestore(t, "blog", backup.ID, confirmBody(backup.ID))
			wantAPIError(t, rec, http.StatusConflict, codeSiteBackupDatabaseMissing)
			if stub.called() {
				t.Fatalf("an import ran for manifest path %q", file)
			}
			if config, resource := fx.siteVersions(t, "blog"); config != 1 || resource != 1 {
				t.Fatalf("site versions = %d/%d, want 1/1", config, resource)
			}
		})
	}
}

// TestAPISiteBackupRestoreDBImportFailed is the 500 before Apply: the first
// import is refused, so the root is not copied, no pending version exists and
// the site still serves the bytes it served before the request.
func TestAPISiteBackupRestoreDBImportFailed(t *testing.T) {
	fx := newSiteBackupRestoreFixture(t)
	fx.createBlog(t)
	_, ids := seedSiteRestoreDBs(t, fx)
	backup := createSiteRestoreDBBackup(t, fx)
	unbindSiteRestoreDBs(t, fx, ids)
	assertSiteRestoreDBUntouched(t, fx, "broken root")
	stub := stubSiteRestoreDBRuns(t, 1, "simulated import failure")

	rec := fx.doRestore(t, "blog", backup.ID, confirmBody(backup.ID))
	wantAPIError(t, rec, http.StatusInternalServerError, codeSiteBackupDBFailed)
	if strings.Contains(rec.Body.String(), "simulated") {
		t.Fatalf("response leaked the child message: %s", rec.Body)
	}
	if !stub.called() {
		t.Fatalf("the import seam was not called")
	}
	if got := len(stub.payloads()); got != 1 {
		t.Fatalf("import attempts = %d, want the failed first one only", got)
	}
	assertSiteRestoreDBUnchanged(t, fx, "broken root")
	if rows := siteRestoreDBBindings(t, fx, "blog"); len(rows) != 0 {
		t.Fatalf("bindings = %+v, want none after a failed import", rows)
	}
}

// TestAPISiteBackupRestoreDBBindingFailed is the post-commit failure: the site
// is restored and version 2, and the 500 says only the links are missing.
func TestAPISiteBackupRestoreDBBindingFailed(t *testing.T) {
	fx := newSiteBackupRestoreFixture(t)
	fx.createBlog(t)
	_, ids := seedSiteRestoreDBs(t, fx)
	index := filepath.Join(fx.web, "blog", "index.html")
	if err := os.WriteFile(index, []byte("hello v1"), 0o644); err != nil {
		t.Fatalf("write index: %v", err)
	}
	backup := createSiteRestoreDBBackup(t, fx)
	unbindSiteRestoreDBs(t, fx, ids)
	assertSiteRestoreDBUntouched(t, fx, "broken root")
	if _, err := fx.db.SQL().Exec(`DROP TABLE sp_site_databases`); err != nil {
		t.Fatalf("drop bindings table: %v", err)
	}
	stubSiteRestoreDBRuns(t, 0, "")

	rec := fx.doRestore(t, "blog", backup.ID, confirmBody(backup.ID))
	wantAPIError(t, rec, http.StatusInternalServerError, "internal")
	if !strings.Contains(rec.Body.String(), "restored") {
		t.Fatalf("binding failure does not say the site was restored: %s", rec.Body)
	}
	if config, resource := fx.siteVersions(t, "blog"); config != 2 || resource != 2 {
		t.Fatalf("site versions = %d/%d, want 2/2", config, resource)
	}
	if got, err := os.ReadFile(index); err != nil || string(got) != "hello v1" {
		t.Fatalf("root after a binding failure = %q/%v, want the archived bytes", got, err)
	}
}

// TestAPISiteBackupRestoreDBKeepsExistingBinding pins the duplicate rule: a
// link that still exists is left exactly as it was, not overwritten by the
// backup's empty purpose.
func TestAPISiteBackupRestoreDBKeepsExistingBinding(t *testing.T) {
	fx := newSiteBackupRestoreFixture(t)
	fx.createBlog(t)
	_, ids := seedSiteRestoreDBs(t, fx)
	backup := createSiteRestoreDBBackup(t, fx)
	if _, err := fx.db.SQL().Exec(
		`UPDATE sp_site_databases SET purpose = 'operator edit'
		  WHERE site_id = 'blog' AND database_id = ?`, ids[0]); err != nil {
		t.Fatalf("edit binding purpose: %v", err)
	}
	if err := fx.s.siteDatabaseRepo().UnbindSiteDatabase(
		context.Background(), "blog", ids[1]); err != nil {
		t.Fatalf("unbind %s: %v", ids[1], err)
	}
	stubSiteRestoreDBRuns(t, 0, "")

	rec := fx.doRestore(t, "blog", backup.ID, confirmBody(backup.ID))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (%s)", rec.Code, rec.Body)
	}
	rows := siteRestoreDBBindings(t, fx, "blog")
	if len(rows) != 2 {
		t.Fatalf("bindings = %+v, want both", rows)
	}
	if rows[0].databaseID != ids[0] || rows[0].purpose != "operator edit" {
		t.Fatalf("existing binding = %+v, want its purpose kept", rows[0])
	}
	if rows[1].databaseID != ids[1] || rows[1].purpose != "" {
		t.Fatalf("restored binding = %+v, want %s/empty", rows[1], ids[1])
	}
}

// assertSiteRestoreDBUntouched makes the live site visibly different from the
// backup before the restore, so "unchanged" is a real assertion.
func assertSiteRestoreDBUntouched(t *testing.T, fx *siteBackupRestoreFixture, root string) {
	t.Helper()
	conf := filepath.Join(fx.conf, "blog.conf")
	if err := os.WriteFile(conf, []byte("# live before the restore\n"), 0o644); err != nil {
		t.Fatalf("rewrite conf: %v", err)
	}
	index := filepath.Join(fx.web, "blog", "index.html")
	if err := os.WriteFile(index, []byte(root), 0o644); err != nil {
		t.Fatalf("rewrite index: %v", err)
	}
}

// assertSiteRestoreDBUnchanged checks the two files and the counters a refused
// restore must not move.
func assertSiteRestoreDBUnchanged(t *testing.T, fx *siteBackupRestoreFixture, root string) {
	t.Helper()
	if config, resource := fx.siteVersions(t, "blog"); config != 1 || resource != 1 {
		t.Fatalf("site versions = %d/%d, want 1/1", config, resource)
	}
	conf, err := os.ReadFile(filepath.Join(fx.conf, "blog.conf"))
	if err != nil || string(conf) != "# live before the restore\n" {
		t.Fatalf("conf = %q/%v, want the live bytes", conf, err)
	}
	index, err := os.ReadFile(filepath.Join(fx.web, "blog", "index.html"))
	if err != nil || string(index) != root {
		t.Fatalf("index = %q/%v, want %q", index, err, root)
	}
}
