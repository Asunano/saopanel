package agentcore

// P4c-3 tests for the cron read surface and create. Every test runs against a
// real node database created by store.OpenNode and rows written through
// cronrepo, because the endpoints are a projection over that schema.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"saopanel/internal/core/cronrepo"
	"saopanel/internal/core/jobrepo"
	"saopanel/internal/core/store"
	"saopanel/pkg/agentapi"
)

type cronFixture struct {
	s     *APIServer
	cron  *cronrepo.Repo
	jobs  *jobrepo.Repo
	clock *apiTestClock
}

func newCronFixture(t *testing.T) *cronFixture {
	t.Helper()
	db, err := store.OpenNode(context.Background(), filepath.Join(t.TempDir(), "state", "node.db"))
	if err != nil {
		t.Fatalf("node db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	s, clock := newTestAPIServer(t, APIOptions{DB: db})
	return &cronFixture{
		s: s, cron: cronrepo.New(db.SQL(), "n_test", clock.Now),
		jobs: jobrepo.New(db.SQL(), "n_test", clock.Now), clock: clock,
	}
}

// cronTaskBody is one valid shell task. The id is the only varying part in the
// fixtures that create several rows.
func cronTaskBody(id string) agentapi.CronTask {
	return agentapi.CronTask{
		ID: id, Name: "Nightly", Expr: "0 3 * * *", Command: "/bin/true",
		Backend: "internal", Overlap: "skip", TimeoutSec: 30, Enabled: true,
		Type: "shell", Params: json.RawMessage(`{}`), CatchUp: false, RunAs: "saopanel",
	}
}

func (fx *cronFixture) do(t *testing.T, method, path string, body []byte, hdr map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	return apiWriteBody(t, fx.s, method, path, apiTestToken, body, hdr)
}

// create writes one task over HTTP and returns the decoded row, so a field the
// handler maps wrongly fails here rather than in a later assertion.
func (fx *cronFixture) create(t *testing.T, id string) agentapi.CronTask {
	t.Helper()
	fx.clock.at = fx.clock.at.Add(time.Minute)
	rec := fx.do(t, http.MethodPost, apiPathCronTasks, jsonBytes(t, cronTaskBody(id)), nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create %s: status = %d (%s)", id, rec.Code, rec.Body)
	}
	return dataAs[agentapi.CronTask](t, envelopeOf(t, rec))
}

func TestAPICronCreate(t *testing.T) {
	fx := newCronFixture(t)
	fx.clock.at = fx.clock.at.Add(time.Minute)
	rec := fx.do(t, http.MethodPost, apiPathCronTasks, jsonBytes(t, cronTaskBody("nightly")), nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201 (%s)", rec.Code, rec.Body)
	}
	if got := rec.Header().Get("Location"); got != apiPathCronTasks+"/nightly" {
		t.Fatalf("Location = %q", got)
	}
	if got := rec.Header().Get("ETag"); got != `"cron:nightly:1"` {
		t.Fatalf("ETag = %q", got)
	}
	task := dataAs[agentapi.CronTask](t, envelopeOf(t, rec))
	if task.ID != "nightly" || !task.Enabled || task.Version != 1 || task.ETag != `"cron:nightly:1"` {
		t.Fatalf("task = %+v", task)
	}
	if task.Backend != "internal" || task.Overlap != "skip" || task.TimeoutSec != 30 ||
		task.RunAs != "saopanel" || task.Type != "shell" {
		t.Fatalf("task fields = %+v", task)
	}
}

func TestAPICronListAndGet(t *testing.T) {
	fx := newCronFixture(t)
	fx.create(t, "first")
	fx.create(t, "second")

	rec := fx.do(t, http.MethodGet, apiPathCronTasks, nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("list status = %d (%s)", rec.Code, rec.Body)
	}
	list := dataAs[agentapi.CronTaskList](t, envelopeOf(t, rec))
	if len(list.Items) != 2 || list.Items[0].ID != "second" || list.Items[1].ID != "first" {
		t.Fatalf("list = %+v, want second then first", list.Items)
	}

	rec = fx.do(t, http.MethodGet, apiPathCronTasks+"/first", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("get status = %d (%s)", rec.Code, rec.Body)
	}
	if got := rec.Header().Get("ETag"); got != `"cron:first:1"` {
		t.Fatalf("get ETag = %q", got)
	}

	rec = fx.do(t, http.MethodGet, apiPathCronTasks+"/first", nil,
		map[string]string{"If-None-Match": `"cron:first:1"`})
	if rec.Code != http.StatusNotModified || rec.Body.Len() != 0 {
		t.Fatalf("conditional get = %d, body %q", rec.Code, rec.Body)
	}
	if got := rec.Header().Get("ETag"); got != `"cron:first:1"` {
		t.Fatalf("304 ETag = %q", got)
	}

	rec = fx.do(t, http.MethodGet, apiPathCronTasks+"/missing", nil, nil)
	wantAPIError(t, rec, http.StatusNotFound, codeCronTaskNotFound)
}

func TestAPICronCreateErrors(t *testing.T) {
	fx := newCronFixture(t)
	fx.create(t, "dupe")

	rec := fx.do(t, http.MethodPost, apiPathCronTasks, jsonBytes(t, cronTaskBody("dupe")), nil)
	wantAPIError(t, rec, http.StatusConflict, codeCronConflict)

	bad := cronTaskBody("blank")
	bad.Expr = "  "
	rec = fx.do(t, http.MethodPost, apiPathCronTasks, jsonBytes(t, bad), nil)
	wantAPIError(t, rec, http.StatusUnprocessableEntity, codeArgsInvalid)

	bad = cronTaskBody("bad-expr")
	bad.Expr = "not a cron expression"
	rec = fx.do(t, http.MethodPost, apiPathCronTasks, jsonBytes(t, bad), nil)
	wantAPIError(t, rec, http.StatusUnprocessableEntity, codeArgsInvalid)

	bad = cronTaskBody("bad-type")
	bad.Type = "nope"
	rec = fx.do(t, http.MethodPost, apiPathCronTasks, jsonBytes(t, bad), nil)
	wantAPIError(t, rec, http.StatusUnprocessableEntity, codeArgsInvalid)

	bad = cronTaskBody("no-command")
	bad.Command = ""
	rec = fx.do(t, http.MethodPost, apiPathCronTasks, jsonBytes(t, bad), nil)
	wantAPIError(t, rec, http.StatusUnprocessableEntity, codeArgsInvalid)

	rec = fx.do(t, http.MethodPost, apiPathCronTasks, []byte("{"), nil)
	wantAPIError(t, rec, http.StatusUnprocessableEntity, codeArgsInvalid)

	rec = fx.do(t, http.MethodPatch, apiPathCronTasks, nil, nil)
	wantAPIError(t, rec, http.StatusMethodNotAllowed, "method_not_allowed")

	rec = fx.do(t, http.MethodGet, "/v1/cron/nope", nil, nil)
	wantAPIError(t, rec, http.StatusNotFound, "not_found")

	rec = fx.do(t, http.MethodGet, apiPathCronTasks+"/dupe", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("dupe task disappeared: %d", rec.Code)
	}
}

func TestAPICronAuthAndUnavailable(t *testing.T) {
	fx := newCronFixture(t)
	rec := apiDo(t, fx.s, http.MethodGet, apiPathCronTasks, "", "req_cron_auth")
	wantAPIError(t, rec, http.StatusUnauthorized, "unauthenticated")

	plain, _ := newTestAPIServer(t, APIOptions{})
	rec = apiDo(t, plain, http.MethodGet, apiPathCronTasks, apiTestToken, "req_cron_503")
	wantAPIError(t, rec, http.StatusServiceUnavailable, codeCronUnavailable)
	rec = apiDo(t, plain, http.MethodGet, apiPathCronRuns, apiTestToken, "req_cron_runs_503")
	wantAPIError(t, rec, http.StatusServiceUnavailable, codeCronUnavailable)
	rec = apiDo(t, plain, http.MethodPost, apiPathCronTasks, apiTestToken, "req_cron_post_503")
	wantAPIError(t, rec, http.StatusServiceUnavailable, codeCronUnavailable)
}

func TestAPICronRootTaskNeedsConfirm(t *testing.T) {
	fx := newCronFixture(t)
	body := cronTaskBody("root-task")
	body.RunAs = "root"
	rec := fx.do(t, http.MethodPost, apiPathCronTasks, jsonBytes(t, body), nil)
	wantAPIError(t, rec, http.StatusUnprocessableEntity, codeArgsInvalid)

	body.Confirm = "Nightly"
	rec = fx.do(t, http.MethodPost, apiPathCronTasks, jsonBytes(t, body), nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("confirmed root create = %d (%s)", rec.Code, rec.Body)
	}
}
