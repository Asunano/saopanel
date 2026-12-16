package agentcore

// P4d-5b tests for the backup restore submit. The route is destructive, so the
// cases are the ones the panel's confirmation flow can hit: the queued job and
// its spec, a schema that is busy, a row that cannot be restored, and every way
// the approval gate can refuse the call.

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"testing"

	"saopanel/internal/core/databaserepo"
	"saopanel/internal/core/jobrepo"
)

// databaseRestoreRequest is the body shape the panel sends: the confirm field is
// the only member, and it must name the backup in the path.
type databaseRestoreRequest struct {
	Confirm string `json:"confirm"`
}

func restoreBody(t *testing.T, confirm string) []byte {
	t.Helper()
	return jsonBytes(t, databaseRestoreRequest{Confirm: confirm})
}

// seedActiveJob inserts one queued job on target, the state the busy check reads.
func seedActiveJob(t *testing.T, jobs *jobrepo.Repo, id, kind, target string) jobrepo.Job {
	t.Helper()
	job, err := jobs.Create(context.Background(), jobrepo.Job{
		ID: id, Kind: kind, Target: target, Priority: 2, RuntimeMax: 60,
	})
	if err != nil {
		t.Fatalf("seed active job %s: %v", id, err)
	}
	return job
}

func TestAPIDatabaseBackupRestoreEndpoint(t *testing.T) {
	fx, _ := newBackupByteFixture(t, []byte("dump-bytes"))
	jobs := jobrepo.New(fx.s.db.SQL(), approvalTestNode, fx.clock.Now)
	path := apiPathDatabaseBackups + "/bk_dl/restore"

	rec := fx.call(t, apiToolDatabaseRestore, http.MethodPost, path, restoreBody(t, "bk_dl"), nil)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("restore = %d (%s)", rec.Code, rec.Body)
	}
	accepted := dataAs[databaseRestoreAccepted](t, envelopeOf(t, rec))
	// A restore is a long task: Location is the job, as for every 202.
	if loc := rec.Header().Get("Location"); loc != apiPathJobs+"/"+accepted.JobID {
		t.Fatalf("Location = %q", loc)
	}
	if etag := rec.Header().Get("ETag"); etag != "" {
		t.Fatalf("restore ETag = %q, want none", etag)
	}
	job, err := jobs.Get(context.Background(), accepted.JobID)
	if err != nil {
		t.Fatalf("get restore job: %v", err)
	}
	if job.Kind != string(KindDatabaseImport) || job.Target != "app" ||
		job.Priority != databaseBackupJobPriority || job.RuntimeMax != databaseBackupRuntimeMaxSec {
		t.Fatalf("restore job = %+v", job)
	}
	var spec databaseDumpSpec
	if err := json.Unmarshal([]byte(job.SpecJSON), &spec); err != nil {
		t.Fatalf("decode spec %q: %v", job.SpecJSON, err)
	}
	if spec.BackupID != "bk_dl" || spec.DatabaseID != "app" ||
		spec.Operation != databaseRestoreOperation {
		t.Fatalf("job spec = %+v", spec)
	}
	// A restore reads the archive: the catalogue row keeps its state, so the same
	// backup is still downloadable after it.
	stored, err := fx.repo.GetBackup(context.Background(), "bk_dl")
	if err != nil || stored.State != databaserepo.BackupReady {
		t.Fatalf("catalogue row after restore = %+v, %v", stored, err)
	}
}

func TestAPIDatabaseBackupRestoreBusy(t *testing.T) {
	fx, _ := newBackupByteFixture(t, []byte("dump-bytes"))
	fx.addDatabase(t, "app2", "pg-main")
	jobs := jobrepo.New(fx.s.db.SQL(), approvalTestNode, fx.clock.Now)
	path := apiPathDatabaseBackups + "/bk_dl/restore"

	// A queued dump of the same schema holds it: the import would replace the
	// database the dump is reading.
	dump := seedActiveJob(t, jobs, "job_dump", string(KindDatabaseDump), "app")
	errBody := wantAPIError(t, fx.call(t, apiToolDatabaseRestore, http.MethodPost,
		path, restoreBody(t, "bk_dl"), nil), http.StatusConflict, "database_busy")
	if errBody.Details["job_id"] != dump.ID {
		t.Fatalf("busy details = %v, want job %s", errBody.Details, dump.ID)
	}
	finishJob(t, jobs, dump.ID)

	// A second restore of the same schema is refused the same way.
	running := seedActiveJob(t, jobs, "job_restore", string(KindDatabaseImport), "app")
	wantAPIError(t, fx.call(t, apiToolDatabaseRestore, http.MethodPost,
		path, restoreBody(t, "bk_dl"), nil), http.StatusConflict, "database_busy")
	finishJob(t, jobs, running.ID)

	// The gate is per schema, not per node: an active dump of another database
	// leaves this restore free to queue.
	seedActiveJob(t, jobs, "job_other", string(KindDatabaseDump), "app2")
	rec := fx.call(t, apiToolDatabaseRestore, http.MethodPost, path, restoreBody(t, "bk_dl"), nil)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("restore beside another schema's dump = %d (%s)", rec.Code, rec.Body)
	}
}

func TestAPIDatabaseBackupRestoreRefusals(t *testing.T) {
	fx, archive := newBackupByteFixture(t, []byte("dump-bytes"))
	path := apiPathDatabaseBackups + "/bk_dl/restore"

	wantAPIError(t, fx.call(t, apiToolDatabaseRestore, http.MethodPost,
		apiPathDatabaseBackups+"/missing/restore", restoreBody(t, "missing"), nil),
		http.StatusNotFound, codeDatabaseBackupNotFound)

	// A queued row has no archive to read back.
	fx.addQueuedBackup(t, "bk_queued", "app")
	wantAPIError(t, fx.call(t, apiToolDatabaseRestore, http.MethodPost,
		apiPathDatabaseBackups+"/bk_queued/restore", restoreBody(t, "bk_queued"), nil),
		http.StatusConflict, codeDatabaseBackupNotReady)

	// A ready row whose file is gone is refused before a job is queued.
	if err := os.Remove(archive); err != nil {
		t.Fatalf("remove archive: %v", err)
	}
	wantAPIError(t, fx.call(t, apiToolDatabaseRestore, http.MethodPost,
		path, restoreBody(t, "bk_dl"), nil),
		http.StatusConflict, codeDatabaseBackupArchiveMissing)

	// The path exists, the method does not.
	rec := fx.do(t, http.MethodGet, path, nil, "")
	wantAPIError(t, rec, http.StatusMethodNotAllowed, "method_not_allowed")
	if allow := rec.Header().Get("Allow"); allow != "POST" {
		t.Fatalf("Allow = %q, want POST", allow)
	}

	// A node without the registry answers 503 before the approval gate.
	s, _ := newTestAPIServer(t, APIOptions{})
	wantAPIError(t, apiDo(t, s, http.MethodPost, path, apiTestToken, ""),
		http.StatusServiceUnavailable, codeDatabaseUnavailable)
}

func TestAPIDatabaseBackupRestoreConfirmAndApproval(t *testing.T) {
	fx, _ := newBackupByteFixture(t, []byte("dump-bytes"))
	path := apiPathDatabaseBackups + "/bk_dl/restore"

	// A missing confirm is 422, and the refusal happens before the token is
	// spent: no row in approval_consumed.
	empty := []byte(`{}`)
	token := fx.approve(t, apiToolDatabaseRestore, http.MethodPost, path, empty)
	wantAPIError(t, fx.do(t, http.MethodPost, path, empty, token),
		http.StatusUnprocessableEntity, codeArgsInvalid)

	// A confirm that names another backup is a mismatch, not "any non-empty
	// confirm": the target comes from the route.
	wrong := restoreBody(t, "bk_other")
	token = fx.approve(t, apiToolDatabaseRestore, http.MethodPost, path, wrong)
	wantAPIError(t, fx.do(t, http.MethodPost, path, wrong, token),
		http.StatusUnprocessableEntity, codeArgsInvalid)
	if n := fx.consumedCount(t); n != 0 {
		t.Fatalf("a refused confirm consumed %d approval tokens", n)
	}

	// The token must declare the tool's real risk class.
	good := restoreBody(t, "bk_dl")
	writeRisk := fx.mint(t, apiToolDatabaseRestore, http.MethodPost, path, good, nil)
	wantAPIError(t, fx.do(t, http.MethodPost, path, good, writeRisk),
		http.StatusForbidden, codeApprovalRiskMismatch)

	// Another tool's token does not open this route, even at the right risk.
	otherTool := fx.approve(t, apiToolDatabaseBackup, http.MethodPost, path, good)
	wantAPIError(t, fx.do(t, http.MethodPost, path, good, otherTool),
		http.StatusForbidden, codeApprovalToolMismatch)

	rec := fx.call(t, apiToolDatabaseRestore, http.MethodPost, path, good, nil)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("restore = %d (%s)", rec.Code, rec.Body)
	}
	if n := fx.consumedCount(t); n != 1 {
		t.Fatalf("consumed tokens = %d, want 1", n)
	}
}
