package agentcore

// P4b-3 tests for the app lifecycle write surface
// (POST /v1/apps/{id}/{action}). Every test runs against the real node database
// from newAppsFixture: the endpoint's contract is the job row it writes, so a
// fake repository would pin something other than the rows a runner will read.

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"saopanel/internal/core/appstorerepo"
	"saopanel/internal/core/jobrepo"
	"saopanel/pkg/agentapi"
)

// jobs is the repository over the fixture's own database, built the way the
// server builds it (same node id and clock).
func (fx *appsFixture) jobs() *jobrepo.Repo {
	return jobrepo.New(fx.s.db.SQL(), "n_test", fx.clock.Now)
}

// doBody is fx.do with a request body, for the actions whose body carries the
// uninstall confirmation or the data choice.
func (fx *appsFixture) doBody(t *testing.T, method, path string, body []byte) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+apiTestToken)
	rec := httptest.NewRecorder()
	fx.s.ServeHTTP(rec, req)
	return rec
}

// installed writes one ledger row so the non-install actions have a target.
func (fx *appsFixture) installed(t *testing.T, id string) appstorerepo.Record {
	t.Helper()
	return fx.add(t, appstorerepo.Record{
		ID: id, Version: "1.27.0", Build: "b20261201",
		State: appstorerepo.Running,
	})
}

// queue writes one job row directly, the way a previous request would have.
func (fx *appsFixture) queue(t *testing.T, j jobrepo.Job) jobrepo.Job {
	t.Helper()
	if j.Kind == "" {
		j.Kind = "appstore.start"
	}
	if j.Target == "" {
		j.Target = "alpha"
	}
	if j.Status == "" {
		j.Status = jobrepo.StatusQueued
	}
	out, err := fx.jobs().Create(context.Background(), j)
	if err != nil {
		t.Fatalf("create job %s: %v", j.ID, err)
	}
	return out
}

// TestAPIAppActionsQueueJobs is the whole table: each action answers 202, the
// Location points at the job, and the row carries the kind, target and spec the
// runner will execute. install starts from an empty ledger; every other action
// needs the row to exist, which is the §9.3 precondition.
func TestAPIAppActionsQueueJobs(t *testing.T) {
	actions := []string{
		appActionInstall, appActionUpgrade, appActionStart,
		appActionStop, appActionReload, appActionUninstall,
	}
	for _, action := range actions {
		t.Run(action, func(t *testing.T) {
			fx := newAppsFixture(t)
			if action != appActionInstall {
				fx.installed(t, "alpha")
			}
			body := []byte(nil)
			if action == appActionUninstall {
				body = []byte(`{"confirm":"alpha","keep_data":true}`)
			}
			rec := fx.doBody(t, http.MethodPost, apiPathApps+"/alpha/"+action, body)
			if rec.Code != http.StatusAccepted {
				t.Fatalf("status = %d, want 202 (%s)", rec.Code, rec.Body)
			}
			out := dataAs[agentapi.AppAction](t, envelopeOf(t, rec))
			if out.JobID == "" || out.Status != string(jobrepo.StatusQueued) {
				t.Fatalf("accepted = %+v, want a queued job id", out)
			}
			if got, want := rec.Header().Get("Location"), apiPathJobs+"/"+out.JobID; got != want {
				t.Fatalf("Location = %q, want %q", got, want)
			}

			job, err := fx.jobs().Get(context.Background(), out.JobID)
			if err != nil {
				t.Fatalf("get job %s: %v", out.JobID, err)
			}
			if job.Kind != "appstore."+action || job.Target != "alpha" {
				t.Fatalf("job kind/target = %q/%q, want appstore.%s/alpha",
					job.Kind, job.Target, action)
			}
			if job.Status != jobrepo.StatusQueued || job.NodeID != "n_test" {
				t.Fatalf("job status/node = %q/%q, want queued/n_test", job.Status, job.NodeID)
			}
			wantSpec := `{"app_id":"alpha","action":"` + action + `"}`
			if action == appActionUninstall {
				wantSpec = `{"app_id":"alpha","action":"uninstall","keep_data":true}`
			}
			if job.SpecJSON != wantSpec {
				t.Fatalf("spec_json = %s, want %s", job.SpecJSON, wantSpec)
			}
			if job.Priority != 2 {
				t.Fatalf("priority = %d, want the manual tier 2", job.Priority)
			}
		})
	}
}

// TestAPIAppActionBusy: one job per app, not one per action. Every appstore verb
// rewrites the same tree and unit, so a stop requested while a start is queued
// is the same conflict as a second start. The 409 names the holder so a client
// can follow that job instead of polling the app blindly.
func TestAPIAppActionBusy(t *testing.T) {
	fx := newAppsFixture(t)
	fx.installed(t, "alpha")
	fx.installed(t, "beta")
	active := fx.queue(t, jobrepo.Job{ID: "j_active", Status: jobrepo.StatusRunning})

	// The holder's own action, another lifecycle verb and the install-family
	// upgrade are all refused: the family gate matches the app, not the verb.
	for _, action := range []string{appActionStart, appActionStop, appActionUpgrade} {
		rec := fx.do(t, http.MethodPost, apiPathApps+"/alpha/"+action, nil)
		err := wantAPIError(t, rec, http.StatusConflict, "app_busy")
		if got := err.Details["job_id"]; got != active.ID {
			t.Fatalf("%s: details.job_id = %v, want %q", action, got, active.ID)
		}
		if !strings.Contains(err.Message, appActionStart) {
			t.Fatalf("%s: message = %q, want it to name the active start job", action, err.Message)
		}
	}

	// The gate is per app: beta is free while alpha is busy.
	rec := fx.do(t, http.MethodPost, apiPathApps+"/beta/"+appActionStart, nil)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("start of beta while alpha is active: status = %d, want 202 (%s)", rec.Code, rec.Body)
	}
	if total := countJobs(t, fx); total != 2 {
		t.Fatalf("job rows = %d, want 2 (active alpha, new beta)", total)
	}
}

// TestAPIAppActionBusyIgnoresTerminal: a finished row is history, not a holder.
// If it were, the app could never be started after its first install.
func TestAPIAppActionBusyIgnoresTerminal(t *testing.T) {
	fx := newAppsFixture(t)
	fx.installed(t, "alpha")
	fx.queue(t, jobrepo.Job{ID: "j_done", Kind: "appstore.start",
		Status: jobrepo.StatusSucceeded})

	rec := fx.do(t, http.MethodPost, apiPathApps+"/alpha/"+appActionStop, nil)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("stop after a finished start: status = %d, want 202 (%s)", rec.Code, rec.Body)
	}
	if total := countJobs(t, fx); total != 2 {
		t.Fatalf("job rows = %d, want 2 (done, new stop)", total)
	}
}

func countJobs(t *testing.T, fx *appsFixture) int {
	t.Helper()
	var n int
	if err := fx.s.db.SQL().QueryRow(`SELECT COUNT(*) FROM jobs`).Scan(&n); err != nil {
		t.Fatalf("count jobs: %v", err)
	}
	return n
}

// TestAPIAppActionNotFound: every action but install needs a row. install is
// covered by TestAPIAppInstallExists.
func TestAPIAppActionNotFound(t *testing.T) {
	actions := []string{
		appActionUpgrade, appActionStart, appActionStop,
		appActionReload, appActionUninstall,
	}
	for _, action := range actions {
		t.Run(action, func(t *testing.T) {
			fx := newAppsFixture(t)
			rec := fx.do(t, http.MethodPost, apiPathApps+"/ghost/"+action, nil)
			wantAPIError(t, rec, http.StatusNotFound, "app_not_found")
			if total := countJobs(t, fx); total != 0 {
				t.Fatalf("job rows = %d, want 0", total)
			}
		})
	}
}

// TestAPIAppInstallExists: a row that exists means the app is installed, so a
// second install is 409 app_exists rather than a reinstall of an unknown
// version. No job is written.
func TestAPIAppInstallExists(t *testing.T) {
	fx := newAppsFixture(t)
	fx.installed(t, "alpha")
	rec := fx.do(t, http.MethodPost, apiPathApps+"/alpha/"+appActionInstall, nil)
	wantAPIError(t, rec, http.StatusConflict, "app_exists")
	if total := countJobs(t, fx); total != 0 {
		t.Fatalf("job rows = %d, want 0", total)
	}
}

// TestAPIAppActionMethod: the six actions are POST only, and an unknown action
// word is a path that does not exist (404), not a method problem.
func TestAPIAppActionMethod(t *testing.T) {
	fx := newAppsFixture(t)
	fx.installed(t, "alpha")
	path := apiPathApps + "/alpha/" + appActionStart
	for _, method := range []string{http.MethodGet, http.MethodPut, http.MethodDelete} {
		rec := fx.do(t, method, path, nil)
		wantAPIError(t, rec, http.StatusMethodNotAllowed, "method_not_allowed")
		if got := rec.Header().Get("Allow"); got != http.MethodPost {
			t.Fatalf("%s Allow = %q, want POST", method, got)
		}
	}
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		rec := fx.do(t, method, apiPathApps+"/alpha/explode", nil)
		wantAPIError(t, rec, http.StatusNotFound, "not_found")
	}
}

// TestAPIAppActionUnavailable: without a node database there is no ledger to
// check and no jobs table to write, so the route fails closed before approval.
func TestAPIAppActionUnavailable(t *testing.T) {
	s, _ := newTestAPIServer(t, APIOptions{})
	for _, action := range []string{appActionInstall, appActionStart} {
		rec := apiDo(t, s, http.MethodPost, apiPathApps+"/nginx/"+action, apiTestToken, "req_apps_503")
		wantAPIError(t, rec, http.StatusServiceUnavailable, "apps_unavailable")
	}
}

// TestAPIAppActionAuthRequired: the write is behind the static token like every
// other /v1 route.
func TestAPIAppActionAuthRequired(t *testing.T) {
	fx := newAppsFixture(t)
	rec := apiDo(t, fx.s, http.MethodPost, apiPathApps+"/alpha/"+appActionInstall, "",
		"req_apps_auth")
	wantAPIError(t, rec, http.StatusUnauthorized, "unauthenticated")
}

// TestAPIAppActionTool pins the approval tool each action names: the install
// family rewrites the version directory, lifecycle only the unit, and a word
// outside the six is not an action at all.
func TestAPIAppActionTool(t *testing.T) {
	for action, want := range map[string]string{
		appActionInstall:   apiToolAppsInstall,
		appActionUpgrade:   apiToolAppsInstall,
		appActionUninstall: apiToolAppsInstall,
		appActionStart:     apiToolAppsLifecycle,
		appActionStop:      apiToolAppsLifecycle,
		appActionReload:    apiToolAppsLifecycle,
	} {
		got, ok := appActionTool(action)
		if !ok || got != want {
			t.Fatalf("appActionTool(%q) = %q, %v; want %q, true", action, got, ok, want)
		}
	}
	for _, word := range []string{"", "restart", "install ", "index"} {
		if tool, ok := appActionTool(word); ok {
			t.Fatalf("appActionTool(%q) = %q, want not an action", word, tool)
		}
	}
}

// TestAPIAppToolRisk: both app tools are plain writes. uninstall included —
// §9.3 calls it destructive, but the panel cannot mint that token yet, so the
// stricter class lands with the client (P4b-4) rather than ahead of it.
func TestAPIAppToolRisk(t *testing.T) {
	for _, tool := range []string{apiToolAppsInstall, apiToolAppsLifecycle} {
		if got := toolRisk(tool); got != apiApprovalRiskWrite {
			t.Fatalf("toolRisk(%q) = %q, want write", tool, got)
		}
	}
}

// TestAPIAppUninstallRequiresConfirmAndCarriesKeepData is the M-5 contract: the
// uninstall body repeats the app id, keep_data is persisted when given, and the
// child's run carries the data choice. An old body without keep_data keeps the
// safe default.
func TestAPIAppUninstallRequiresConfirmAndCarriesKeepData(t *testing.T) {
	fx := newAppsFixture(t)
	fx.installed(t, "alpha")
	path := apiPathApps + "/alpha/" + appActionUninstall

	rec := fx.doBody(t, http.MethodPost, path, []byte(`{}`))
	apiErr := wantAPIError(t, rec, http.StatusUnprocessableEntity, codeArgsInvalid)
	if apiErr.Details["field"] != "confirm" || apiErr.Details["reason"] != "required" {
		t.Fatalf("missing confirm details = %v", apiErr.Details)
	}
	rec = fx.doBody(t, http.MethodPost, path, []byte(`{"confirm":"beta"}`))
	apiErr = wantAPIError(t, rec, http.StatusUnprocessableEntity, codeArgsInvalid)
	if apiErr.Details["reason"] != "mismatch" {
		t.Fatalf("mismatch details = %v", apiErr.Details)
	}

	rec = fx.doBody(t, http.MethodPost, path, []byte(`{"confirm":"alpha"}`))
	if rec.Code != http.StatusAccepted {
		t.Fatalf("confirmed uninstall = %d (%s)", rec.Code, rec.Body)
	}
	out := dataAs[agentapi.AppAction](t, envelopeOf(t, rec))
	job, jobErr := fx.jobs().Get(context.Background(), out.JobID)
	if jobErr != nil {
		t.Fatalf("get job: %v", jobErr)
	}
	if job.SpecJSON != `{"app_id":"alpha","action":"uninstall"}` {
		t.Fatalf("spec without keep_data = %s", job.SpecJSON)
	}
	if run, err := appstoreRun(job); err != nil || !run.KeepData || run.DeleteData {
		t.Fatalf("default run = %+v, %v; want keep data", run, err)
	}
	if err := fx.jobs().Finish(context.Background(), job.ID, jobrepo.StatusSucceeded, nil, ""); err != nil {
		t.Fatalf("finish first uninstall: %v", err)
	}

	rec = fx.doBody(t, http.MethodPost, path, []byte(`{"confirm":"alpha","keep_data":false}`))
	if rec.Code != http.StatusAccepted {
		t.Fatalf("delete-data uninstall = %d (%s)", rec.Code, rec.Body)
	}
	out = dataAs[agentapi.AppAction](t, envelopeOf(t, rec))
	job, jobErr = fx.jobs().Get(context.Background(), out.JobID)
	if jobErr != nil {
		t.Fatalf("get job: %v", jobErr)
	}
	if job.SpecJSON != `{"app_id":"alpha","action":"uninstall","keep_data":false}` {
		t.Fatalf("delete-data spec = %s", job.SpecJSON)
	}
	if run, err := appstoreRun(job); err != nil || run.KeepData || !run.DeleteData {
		t.Fatalf("delete-data run = %+v, %v", run, err)
	}
}
