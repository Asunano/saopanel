package agentcore

// P4d-3 tests for the backup catalogue writes: queueing one dump and retiring a
// catalogue row. They share the databaseWriteFixture from
// api_database_write_test.go.

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"saopanel/internal/core/databaserepo"
	"saopanel/internal/core/jobrepo"
)

func TestAPIDatabaseBackupCreateEndpoint(t *testing.T) {
	fx, jobs, path := newBackupQueueFixture(t)
	rec := fx.call(t, apiToolDatabaseBackup, http.MethodPost, path, []byte(`{}`), nil)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("queue backup = %d (%s)", rec.Code, rec.Body)
	}
	accepted := dataAs[databaseBackupAccepted](t, envelopeOf(t, rec))
	// A queued backup is a long task: Location is the job, as for every 202.
	if loc := rec.Header().Get("Location"); loc != apiPathJobs+"/"+accepted.JobID {
		t.Fatalf("Location = %q", loc)
	}
	// A dump has no resource_version, so the response carries no ETag.
	if etag := rec.Header().Get("ETag"); etag != "" {
		t.Fatalf("backup ETag = %q, want none", etag)
	}
	assertQueuedDump(t, fx, jobs, accepted, "")
}

func TestAPIDatabaseBackupQueueConflictAndRepeat(t *testing.T) {
	fx, jobs, path := newBackupQueueFixture(t)
	accepted := postDatabaseBackup(t, fx, path, []byte(`{}`))
	assertQueuedDump(t, fx, jobs, accepted, "")

	// A second request while the first dump is queued is refused, not queued.
	errBody := wantAPIError(t, fx.call(t, apiToolDatabaseBackup, http.MethodPost, path,
		jsonBytes(t, databaseBackupBody{Name: "nightly"}), nil),
		http.StatusConflict, "database_busy")
	if errBody.Details["job_id"] != accepted.JobID {
		t.Fatalf("busy details = %v, want job %s", errBody.Details, accepted.JobID)
	}

	// Once the job is terminal the database is free again, and a named row
	// keeps its display name. No body at all is the same request as {}.
	job, err := jobs.Get(context.Background(), accepted.JobID)
	if err != nil {
		t.Fatalf("get dump job: %v", err)
	}
	finishJob(t, jobs, job.ID)
	named := postDatabaseBackup(t, fx, path, jsonBytes(t, databaseBackupBody{Name: "nightly"}))
	assertQueuedDump(t, fx, jobs, named, "nightly")
	namedJob, err := jobs.Get(context.Background(), named.JobID)
	if err != nil {
		t.Fatalf("get named job: %v", err)
	}
	finishJob(t, jobs, namedJob.ID)
	if rec := fx.call(t, apiToolDatabaseBackup, http.MethodPost, path, nil, nil); rec.Code != http.StatusAccepted {
		t.Fatalf("bodiless backup = %d (%s)", rec.Code, rec.Body)
	}

	wantAPIError(t, fx.call(t, apiToolDatabaseBackup, http.MethodPost,
		apiPathDatabaseDatabases+"/missing/backups", []byte(`{}`), nil),
		http.StatusNotFound, codeDatabaseNotFound)

	// The tool is database.backup; a token for the schema write must not pass.
	wrong := fx.mint(t, apiToolDatabaseWrite, http.MethodPost, path, []byte(`{}`), nil)
	wantAPIError(t, fx.do(t, http.MethodPost, path, []byte(`{}`), wrong),
		http.StatusForbidden, codeApprovalToolMismatch)
}

// newBackupQueueFixture seeds one schema on one server and returns the job
// repository the queue is inspected through.
func newBackupQueueFixture(t *testing.T) (*databaseWriteFixture, *jobrepo.Repo, string) {
	t.Helper()
	fx := newDatabaseWriteFixture(t)
	fx.addServer(t, "pg-main")
	fx.addDatabase(t, "app", "pg-main")
	jobs := jobrepo.New(fx.s.db.SQL(), approvalTestNode, fx.clock.Now)
	return fx, jobs, apiPathDatabaseDatabases + "/app/backups"
}

func postDatabaseBackup(t *testing.T, fx *databaseWriteFixture, path string, body []byte) databaseBackupAccepted {
	t.Helper()
	rec := fx.call(t, apiToolDatabaseBackup, http.MethodPost, path, body, nil)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("queue backup = %d (%s)", rec.Code, rec.Body)
	}
	return dataAs[databaseBackupAccepted](t, envelopeOf(t, rec))
}

func finishJob(t *testing.T, jobs *jobrepo.Repo, id string) {
	t.Helper()
	if err := jobs.Finish(context.Background(), id, jobrepo.StatusSucceeded, nil, ""); err != nil {
		t.Fatalf("finish job %s: %v", id, err)
	}
}

// assertQueuedDump pins the row the 202 named: queued, no path yet, and the
// database_dump job whose spec is the contract's three fields.
func assertQueuedDump(t *testing.T, fx *databaseWriteFixture, jobs *jobrepo.Repo,
	accepted databaseBackupAccepted, name string) {
	t.Helper()
	if !strings.HasPrefix(accepted.BackupID, "bk_") || accepted.JobID == "" {
		t.Fatalf("accepted = %+v, want backup and job ids", accepted)
	}
	row, err := fx.repo.GetBackup(context.Background(), accepted.BackupID)
	if err != nil {
		t.Fatalf("get queued backup: %v", err)
	}
	if row.State != databaserepo.BackupQueued || row.Path != "" ||
		row.DatabaseID != "app" || (name != "" && row.Name != name) {
		t.Fatalf("queued backup = %+v", row)
	}
	job, err := jobs.Get(context.Background(), accepted.JobID)
	if err != nil {
		t.Fatalf("get dump job: %v", err)
	}
	if job.Kind != string(KindDatabaseDump) || job.Target != "app" ||
		job.Priority != databaseBackupJobPriority || job.RuntimeMax != databaseBackupRuntimeMaxSec {
		t.Fatalf("dump job = %+v", job)
	}
	var spec databaseDumpSpec
	if err := json.Unmarshal([]byte(job.SpecJSON), &spec); err != nil {
		t.Fatalf("decode spec %q: %v", job.SpecJSON, err)
	}
	if spec.BackupID != accepted.BackupID || spec.DatabaseID != "app" ||
		spec.Operation != databaseDumpOperation {
		t.Fatalf("job spec = %+v", spec)
	}
}

func TestAPIDatabaseBackupDeleteEndpoint(t *testing.T) {
	fx := newDatabaseWriteFixture(t)
	fx.addServer(t, "pg-main")
	fx.addDatabase(t, "app", "pg-main")
	fx.addBackup(t, "bk_01", "app")
	path := apiPathDatabaseBackups + "/bk_01?confirm=bk_01"

	noConfirm := apiPathDatabaseBackups + "/bk_01"
	token := fx.approve(t, apiToolDatabaseBackupDelete, http.MethodDelete, noConfirm, nil)
	wantAPIError(t, fx.do(t, http.MethodDelete, noConfirm, nil, token),
		http.StatusUnprocessableEntity, codeArgsInvalid)
	mismatch := apiPathDatabaseBackups + "/bk_01?confirm=other"
	token = fx.approve(t, apiToolDatabaseBackupDelete, http.MethodDelete, mismatch, nil)
	wantAPIError(t, fx.do(t, http.MethodDelete, mismatch, nil, token),
		http.StatusUnprocessableEntity, codeArgsInvalid)

	writeRisk := fx.mint(t, apiToolDatabaseBackupDelete, http.MethodDelete, path, nil, nil)
	wantAPIError(t, fx.do(t, http.MethodDelete, path, nil, writeRisk),
		http.StatusForbidden, codeApprovalRiskMismatch)

	rec := fx.call(t, apiToolDatabaseBackupDelete, http.MethodDelete, path, nil, nil)
	if rec.Code != http.StatusNoContent || rec.Body.Len() != 0 {
		t.Fatalf("delete backup = %d, body %q", rec.Code, rec.Body)
	}
	wantAPIError(t, fx.do(t, http.MethodGet, apiPathDatabaseBackups+"/bk_01", nil, ""),
		http.StatusNotFound, codeDatabaseBackupNotFound)
	wantAPIError(t, fx.call(t, apiToolDatabaseBackupDelete, http.MethodDelete, path, nil, nil),
		http.StatusNotFound, codeDatabaseBackupNotFound)
}
