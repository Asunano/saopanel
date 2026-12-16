package agentcore

// P9-2 M-4 tests for the export/import routes: one schema export, one
// full-instance export, the instance catalogue, the staging directory read and
// the uploaded-file import. Every case runs against the real approval gate, so
// the destructive import's confirm is checked exactly as production checks it.

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"saopanel/internal/core/databaserepo"
	"saopanel/internal/core/jobrepo"
	"saopanel/pkg/agentapi"
)

func TestAPIDatabaseSchemaExportEndpoint(t *testing.T) {
	fx := newDatabaseWriteFixture(t)
	fx.addServer(t, "pg-main")
	fx.addDatabase(t, "app", "pg-main")
	jobs := jobrepo.New(fx.s.db.SQL(), approvalTestNode, fx.clock.Now)
	path := apiPathDatabaseDatabases + "/app/export"

	rec := fx.call(t, apiToolDatabaseExport, http.MethodPost, path, []byte(`{}`), nil)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("export = %d (%s)", rec.Code, rec.Body)
	}
	out := dataAs[databaseExportAccepted](t, envelopeOf(t, rec))
	if out.JobID == "" || out.BackupID == "" ||
		out.DownloadPath != apiPathDatabaseBackups+"/"+out.BackupID+"/download" {
		t.Fatalf("accepted = %+v", out)
	}
	row, err := fx.repo.GetBackup(context.Background(), out.BackupID)
	if err != nil {
		t.Fatalf("get exported backup: %v", err)
	}
	if row.DatabaseID != "app" || row.Scope != databaserepo.BackupScopeDatabase ||
		row.State != databaserepo.BackupQueued {
		t.Fatalf("export row = %+v", row)
	}
	job, err := jobs.Get(context.Background(), out.JobID)
	if err != nil {
		t.Fatalf("get export job: %v", err)
	}
	var spec databaseDumpSpec
	if err := json.Unmarshal([]byte(job.SpecJSON), &spec); err != nil {
		t.Fatalf("spec: %v", err)
	}
	if spec.Operation != databaseDumpOperation || spec.DatabaseID != "app" {
		t.Fatalf("job spec = %+v", spec)
	}
}

func TestAPIDatabaseInstanceExportEndpoint(t *testing.T) {
	fx := newDatabaseWriteFixture(t)
	fx.addServer(t, "pg-main")
	jobs := jobrepo.New(fx.s.db.SQL(), approvalTestNode, fx.clock.Now)
	path := apiPathDatabaseServers + "/pg-main/export"

	rec := fx.call(t, apiToolDatabaseExport, http.MethodPost, path,
		[]byte(`{"name":"nightly-instance"}`), nil)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("instance export = %d (%s)", rec.Code, rec.Body)
	}
	out := dataAs[databaseExportAccepted](t, envelopeOf(t, rec))
	row, err := fx.repo.GetBackup(context.Background(), out.BackupID)
	if err != nil {
		t.Fatalf("get instance backup: %v", err)
	}
	if row.Scope != databaserepo.BackupScopeInstance || row.ServerID != "pg-main" ||
		row.DatabaseID != "" || row.Name != "nightly-instance" {
		t.Fatalf("instance row = %+v", row)
	}
	job, err := jobs.Get(context.Background(), out.JobID)
	if err != nil {
		t.Fatalf("get instance job: %v", err)
	}
	var spec databaseDumpSpec
	if err := json.Unmarshal([]byte(job.SpecJSON), &spec); err != nil {
		t.Fatalf("spec: %v", err)
	}
	if spec.Operation != databaseExportOperation || spec.ServerID != "pg-main" ||
		spec.DatabaseID != "" || job.Target != "pg-main" {
		t.Fatalf("instance job spec = %+v target=%q", spec, job.Target)
	}

	// The busy check is per server: while the export is queued a second one is
	// 409 database_busy, not a second archive.
	rec = fx.call(t, apiToolDatabaseExport, http.MethodPost, path, []byte(`{}`), nil)
	if rec.Code != http.StatusConflict {
		t.Fatalf("second instance export = %d (%s)", rec.Code, rec.Body)
	}
	if !strings.Contains(rec.Body.String(), "database_busy") {
		t.Fatalf("conflict body = %s", rec.Body)
	}
}

func TestAPIDatabaseInstanceExportRefusesSQLite(t *testing.T) {
	fx := newDatabaseWriteFixture(t)
	fx.clock.at = fx.clock.at.Add(time.Minute)
	if _, err := fx.repo.CreateServer(context.Background(), databaserepo.Server{
		ID: "lite", Engine: databaserepo.EngineSQLite, Name: "sqlite",
		Listen: "/srv/app.db", ManagementMode: databaserepo.ManagementAdopted,
	}); err != nil {
		t.Fatalf("seed sqlite: %v", err)
	}
	rec := fx.call(t, apiToolDatabaseExport, http.MethodPost,
		apiPathDatabaseServers+"/lite/export", []byte(`{}`), nil)
	wantAPIError(t, rec, http.StatusConflict, codeDatabaseExportUnsupported)
}

func TestAPIDatabaseInstanceBackupList(t *testing.T) {
	fx := newDatabaseWriteFixture(t)
	fx.addServer(t, "pg-main")
	fx.addDatabase(t, "app", "pg-main")
	fx.addBackup(t, "bk_app", "app")
	fx.clock.at = fx.clock.at.Add(time.Minute)
	if _, err := fx.repo.CreateBackup(context.Background(), databaserepo.Backup{
		ID: "bk_inst", ServerID: "pg-main", Name: "instance",
		Scope: databaserepo.BackupScopeInstance, State: databaserepo.BackupReady,
	}); err != nil {
		t.Fatalf("seed instance backup: %v", err)
	}

	rec := apiDo(t, fx.s, http.MethodGet, apiPathDatabaseServers+"/pg-main/backups", apiTestToken, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("list = %d (%s)", rec.Code, rec.Body)
	}
	list := dataAs[agentapi.DatabaseBackupList](t, envelopeOf(t, rec))
	if len(list.Items) != 1 || list.Items[0].ID != "bk_inst" ||
		list.Items[0].ServerID != "pg-main" || list.Items[0].DatabaseID != "" ||
		list.Items[0].Scope != string(databaserepo.BackupScopeInstance) {
		t.Fatalf("instance list = %+v", list.Items)
	}

	rec = apiDo(t, fx.s, http.MethodGet, apiPathDatabaseServers+"/absent/backups", apiTestToken, "")
	wantAPIError(t, rec, http.StatusNotFound, codeDatabaseServerNotFound)

	// The schema catalogue must not include an instance row.
	rec = apiDo(t, fx.s, http.MethodGet, apiPathDatabaseDatabases+"/app/backups", apiTestToken, "")
	list = dataAs[agentapi.DatabaseBackupList](t, envelopeOf(t, rec))
	if len(list.Items) != 1 || list.Items[0].ID != "bk_app" {
		t.Fatalf("schema list picked up an instance row: %+v", list.Items)
	}
}

func TestAPIDatabaseImportEndpoint(t *testing.T) {
	fx := newDatabaseWriteFixture(t)
	fx.addServer(t, "pg-main")
	fx.addDatabase(t, "app", "pg-main")
	jobs := jobrepo.New(fx.s.db.SQL(), approvalTestNode, fx.clock.Now)
	dir, err := databaseImportDir(fx.root)
	if err != nil {
		t.Fatalf("import dir: %v", err)
	}
	staged := filepath.Join(dir, "upload.sql")
	if err := os.WriteFile(staged, []byte("CREATE TABLE t (id int);\n"), 0o600); err != nil {
		t.Fatalf("write staged file: %v", err)
	}
	body := jsonBytes(t, map[string]any{"path": staged, "confirm": "app"})
	path := apiPathDatabaseDatabases + "/app/import"

	rec := fx.call(t, apiToolDatabaseImport, http.MethodPost, path, body, nil)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("import = %d (%s)", rec.Code, rec.Body)
	}
	out := dataAs[databaseImportAccepted](t, envelopeOf(t, rec))
	job, err := jobs.Get(context.Background(), out.JobID)
	if err != nil {
		t.Fatalf("get import job: %v", err)
	}
	if job.Kind != string(KindDatabaseImport) || job.Target != "app" {
		t.Fatalf("import job = %+v", job)
	}
	var spec databaseImportSpec
	if err := json.Unmarshal([]byte(job.SpecJSON), &spec); err != nil {
		t.Fatalf("import spec: %v", err)
	}
	if spec.DatabaseID != "app" || spec.Path != staged ||
		spec.Operation != databaseImportOperation {
		t.Fatalf("import spec = %+v", spec)
	}
}

func TestAPIDatabaseImportRefusals(t *testing.T) {
	fx := newDatabaseWriteFixture(t)
	fx.addServer(t, "pg-main")
	fx.addDatabase(t, "app", "pg-main")
	dir, err := databaseImportDir(fx.root)
	if err != nil {
		t.Fatalf("import dir: %v", err)
	}
	staged := filepath.Join(dir, "upload.sql")
	if err := os.WriteFile(staged, []byte("select 1;\n"), 0o600); err != nil {
		t.Fatalf("write staged: %v", err)
	}
	path := apiPathDatabaseDatabases + "/app/import"

	// The destructive confirm is the approval layer's check: absent and
	// mismatching values are both 422, and no job is queued.
	wantAPIError(t, fx.call(t, apiToolDatabaseImport, http.MethodPost, path,
		jsonBytes(t, map[string]any{"path": staged}), nil), http.StatusUnprocessableEntity, codeArgsInvalid)
	wantAPIError(t, fx.call(t, apiToolDatabaseImport, http.MethodPost, path,
		jsonBytes(t, map[string]any{"path": staged, "confirm": "other"}), nil),
		http.StatusUnprocessableEntity, codeArgsInvalid)

	// A file outside the import directory is refused even when it exists.
	outside := filepath.Join(fx.root, "state", "secrets", "dump.sql")
	if err := os.MkdirAll(filepath.Dir(outside), 0o700); err != nil {
		t.Fatalf("mkdir secrets: %v", err)
	}
	if err := os.WriteFile(outside, []byte("secret"), 0o600); err != nil {
		t.Fatalf("write outside: %v", err)
	}
	wantAPIError(t, fx.call(t, apiToolDatabaseImport, http.MethodPost, path,
		jsonBytes(t, map[string]any{"path": outside, "confirm": "app"}), nil),
		http.StatusConflict, codeDatabaseImportFileMissing)

	// A missing file is the same refusal.
	wantAPIError(t, fx.call(t, apiToolDatabaseImport, http.MethodPost, path,
		jsonBytes(t, map[string]any{"path": filepath.Join(dir, "gone.sql"), "confirm": "app"}), nil),
		http.StatusConflict, codeDatabaseImportFileMissing)

	// The import tool is destructive; a write token must not pass.
	wrong := fx.mint(t, apiToolDatabaseExport, http.MethodPost, path,
		jsonBytes(t, map[string]any{"path": staged, "confirm": "app"}), nil)
	rec := fx.do(t, http.MethodPost, path,
		jsonBytes(t, map[string]any{"path": staged, "confirm": "app"}), wrong)
	wantAPIError(t, rec, http.StatusForbidden, codeApprovalToolMismatch)
}
