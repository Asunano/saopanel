package agentcore

// P4c-3 tests for the cron write surface: If-Match preconditions, version
// bumps, enable/disable, manual run 202, busy 409 and run history.

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"saopanel/internal/core/jobrepo"
	"saopanel/pkg/agentapi"
)

func intPtr(v int) *int { return &v }

func TestAPICronUpdatePreconditions(t *testing.T) {
	fx := newCronFixture(t)
	fx.create(t, "edit")
	path := apiPathCronTasks + "/edit"
	body := func() []byte {
		in := cronTaskBody("edit")
		in.Name = "Edited"
		return jsonBytes(t, in)
	}

	rec := fx.do(t, http.MethodPut, path, body(), nil)
	wantAPIError(t, rec, http.StatusPreconditionRequired, codePreconditionRequired)

	rec = fx.do(t, http.MethodPut, path, body(), map[string]string{"If-Match": `"cron:edit:2"`})
	wantAPIError(t, rec, http.StatusConflict, codeVersionConflict)
	task := dataAs[agentapi.CronTask](t, envelopeOf(t, fx.do(t, http.MethodGet, path, nil, nil)))
	if task.Version != 1 || task.Name != "Nightly" {
		t.Fatalf("a stale PUT changed the row: %+v", task)
	}

	rec = fx.do(t, http.MethodPut, path, body(), map[string]string{"If-Match": `"cron:edit:1"`})
	if rec.Code != http.StatusOK {
		t.Fatalf("conditional PUT = %d (%s)", rec.Code, rec.Body)
	}
	if got := rec.Header().Get("ETag"); got != `"cron:edit:2"` {
		t.Fatalf("updated ETag = %q", got)
	}
	task = dataAs[agentapi.CronTask](t, envelopeOf(t, rec))
	if task.Version != 2 || task.Name != "Edited" {
		t.Fatalf("updated task = %+v", task)
	}

	in := cronTaskBody("edit")
	in.ExpectedVersion = intPtr(2)
	rec = fx.do(t, http.MethodPut, path, jsonBytes(t, in), nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected_version PUT = %d (%s)", rec.Code, rec.Body)
	}
	if task = dataAs[agentapi.CronTask](t, envelopeOf(t, rec)); task.Version != 3 {
		t.Fatalf("version after expected_version PUT = %d, want 3", task.Version)
	}
}

func TestAPICronUpdateRejectsBadPreconditions(t *testing.T) {
	fx := newCronFixture(t)
	fx.create(t, "bad")
	path := apiPathCronTasks + "/bad"

	in := cronTaskBody("bad")
	in.ExpectedVersion = intPtr(1)
	rec := fx.do(t, http.MethodPut, path, jsonBytes(t, in),
		map[string]string{"If-Match": `"cron:bad:2"`})
	wantAPIError(t, rec, http.StatusUnprocessableEntity, codeArgsInvalid)

	rec = fx.do(t, http.MethodPut, path, jsonBytes(t, in),
		map[string]string{"If-Match": `"cron:other:1"`})
	wantAPIError(t, rec, http.StatusUnprocessableEntity, codeArgsInvalid)

	in.ID = "other"
	rec = fx.do(t, http.MethodPut, path, jsonBytes(t, in),
		map[string]string{"If-Match": `"cron:bad:1"`})
	wantAPIError(t, rec, http.StatusUnprocessableEntity, codeArgsInvalid)

	in = cronTaskBody("bad")
	in.Expr = ""
	rec = fx.do(t, http.MethodPut, path, jsonBytes(t, in),
		map[string]string{"If-Match": `"cron:bad:1"`})
	wantAPIError(t, rec, http.StatusUnprocessableEntity, codeArgsInvalid)
}

func TestAPICronDelete(t *testing.T) {
	fx := newCronFixture(t)
	fx.create(t, "del")
	path := apiPathCronTasks + "/del"

	rec := fx.do(t, http.MethodDelete, path, nil, nil)
	wantAPIError(t, rec, http.StatusPreconditionRequired, codePreconditionRequired)
	rec = fx.do(t, http.MethodDelete, path, nil, map[string]string{"If-Match": `"cron:del:2"`})
	wantAPIError(t, rec, http.StatusConflict, codeVersionConflict)

	rec = fx.do(t, http.MethodDelete, path, nil, map[string]string{"If-Match": `"cron:del:1"`})
	if rec.Code != http.StatusNoContent || rec.Body.Len() != 0 {
		t.Fatalf("delete = %d, body %q", rec.Code, rec.Body)
	}
	rec = fx.do(t, http.MethodGet, path, nil, nil)
	wantAPIError(t, rec, http.StatusNotFound, codeCronTaskNotFound)
}

func TestAPICronEnableDisable(t *testing.T) {
	fx := newCronFixture(t)
	fx.create(t, "toggle")
	base := apiPathCronTasks + "/toggle/"

	rec := fx.do(t, http.MethodPost, base+"disable", nil, nil)
	wantAPIError(t, rec, http.StatusPreconditionRequired, codePreconditionRequired)
	rec = fx.do(t, http.MethodPost, base+"disable", nil, map[string]string{"If-Match": `"cron:toggle:9"`})
	wantAPIError(t, rec, http.StatusConflict, codeVersionConflict)

	rec = fx.do(t, http.MethodPost, base+"disable", nil, map[string]string{"If-Match": `"cron:toggle:1"`})
	if rec.Code != http.StatusOK {
		t.Fatalf("disable = %d (%s)", rec.Code, rec.Body)
	}
	task := dataAs[agentapi.CronTask](t, envelopeOf(t, rec))
	if task.Enabled || task.Version != 2 || task.ETag != `"cron:toggle:2"` {
		t.Fatalf("disabled task = %+v", task)
	}

	rec = fx.do(t, http.MethodPost, base+"enable", nil, map[string]string{"If-Match": `"cron:toggle:2"`})
	if rec.Code != http.StatusOK {
		t.Fatalf("enable = %d (%s)", rec.Code, rec.Body)
	}
	if task = dataAs[agentapi.CronTask](t, envelopeOf(t, rec)); !task.Enabled || task.Version != 3 {
		t.Fatalf("enabled task = %+v", task)
	}

	rec = fx.do(t, http.MethodGet, base+"enable", nil, nil)
	wantAPIError(t, rec, http.StatusMethodNotAllowed, "method_not_allowed")
	rec = fx.do(t, http.MethodPost, base+"nope", nil, nil)
	wantAPIError(t, rec, http.StatusNotFound, "not_found")
}

func TestAPICronRunAndBusy(t *testing.T) {
	fx := newCronFixture(t)
	fx.create(t, "manual")
	path := apiPathCronTasks + "/manual/run"

	rec := fx.do(t, http.MethodPost, path, nil, nil)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("run = %d (%s)", rec.Code, rec.Body)
	}
	accepted := dataAs[agentapi.CronRunAccepted](t, envelopeOf(t, rec))
	if !strings.HasPrefix(accepted.JobID, "job_") {
		t.Fatalf("job_id = %q", accepted.JobID)
	}
	if got := rec.Header().Get("Location"); got != apiPathJobs+"/"+accepted.JobID {
		t.Fatalf("Location = %q", got)
	}
	job, err := fx.jobs.Get(context.Background(), accepted.JobID)
	if err != nil {
		t.Fatalf("job row: %v", err)
	}
	if job.Kind != cronJobKind || job.Target != "manual" || job.Status != jobrepo.StatusQueued {
		t.Fatalf("job = %+v", job)
	}

	rec = fx.do(t, http.MethodPost, path, nil, nil)
	if err := wantAPIError(t, rec, http.StatusConflict, codeCronBusy); err == nil ||
		err.Details["job_id"] != accepted.JobID {
		t.Fatalf("busy details = %+v", err)
	}

	rec = fx.do(t, http.MethodPost, apiPathCronTasks+"/missing/run", nil, nil)
	wantAPIError(t, rec, http.StatusNotFound, codeCronTaskNotFound)
}

func TestAPICronRuns(t *testing.T) {
	fx := newCronFixture(t)
	fx.create(t, "one")
	rec := fx.do(t, http.MethodPost, apiPathCronTasks+"/one/run", nil, nil)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("run = %d (%s)", rec.Code, rec.Body)
	}
	jobID := dataAs[agentapi.CronRunAccepted](t, envelopeOf(t, rec)).JobID

	for _, path := range []string{apiPathCronRuns, apiPathCronRuns + "?task=one", apiPathCronRuns + "?task=one&limit=1"} {
		rec := fx.do(t, http.MethodGet, path, nil, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: status = %d (%s)", path, rec.Code, rec.Body)
		}
		list := dataAs[agentapi.CronRunList](t, envelopeOf(t, rec))
		if len(list.Items) != 1 || list.Items[0].JobID != jobID ||
			list.Items[0].TaskID != "one" || list.Items[0].Status != string(jobrepo.StatusQueued) {
			t.Fatalf("%s: items = %+v", path, list.Items)
		}
	}

	rec = fx.do(t, http.MethodGet, apiPathCronRuns+"?task=other", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("filtered runs = %d", rec.Code)
	}
	if list := dataAs[agentapi.CronRunList](t, envelopeOf(t, rec)); len(list.Items) != 0 || list.Items == nil {
		t.Fatalf("filtered runs = %+v, want []", list.Items)
	}
}

func TestAPICronRunSystemBackendUnsupported(t *testing.T) {
	fx := newCronFixture(t)
	in := cronTaskBody("system")
	in.Backend = "system"
	rec := fx.do(t, http.MethodPost, apiPathCronTasks, jsonBytes(t, in), nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create system task = %d (%s)", rec.Code, rec.Body)
	}
	rec = fx.do(t, http.MethodPost, apiPathCronTasks+"/system/run", nil, nil)
	wantAPIError(t, rec, http.StatusConflict, codeCronBackendUnsupported)
}

func TestAPICronToolRisk(t *testing.T) {
	for _, tool := range []string{apiToolCronWrite, apiToolCronRun} {
		if got := toolRisk(tool); got != apiApprovalRiskWrite {
			t.Fatalf("toolRisk(%q) = %q, want write", tool, got)
		}
	}
}
