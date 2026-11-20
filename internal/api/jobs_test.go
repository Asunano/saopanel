package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"saopanel/internal/jobs"
)

type fakeJobs struct {
	logs     jobs.LogPage
	byID     map[string]jobs.Job
	last     jobs.Spec
	nextID   int
	failWith error
}

func newFakeJobs() *fakeJobs { return &fakeJobs{byID: make(map[string]jobs.Job)} }

func (f *fakeJobs) Submit(_ context.Context, spec jobs.Spec) (jobs.Job, bool, error) {
	f.last = spec
	if f.failWith != nil {
		return jobs.Job{}, false, f.failWith
	}
	if spec.IdempotencyKey != "" {
		for _, j := range f.byID {
			if j.IdempotencyKey == spec.IdempotencyKey {
				return j, false, nil
			}
		}
	}
	f.nextID++
	j := jobs.Job{ID: fmt.Sprintf("j%d", f.nextID), Kind: spec.Kind, Status: jobs.StatusQueued,
		Priority: spec.Priority, IdempotencyKey: spec.IdempotencyKey}
	f.byID[j.ID] = j
	return j, true, nil
}

func (f *fakeJobs) Get(_ context.Context, id string) (jobs.Job, error) {
	j, ok := f.byID[id]
	if !ok {
		return jobs.Job{}, jobs.ErrNotFound
	}
	return j, nil
}

func (f *fakeJobs) List(context.Context, int) ([]jobs.Job, error) {
	out := make([]jobs.Job, 0, len(f.byID))
	for _, j := range f.byID {
		out = append(out, j)
	}
	return out, nil
}

func (f *fakeJobs) Cancel(_ context.Context, id string) (jobs.Job, error) {
	j, ok := f.byID[id]
	if !ok {
		return jobs.Job{}, jobs.ErrNotFound
	}
	if j.Status.Terminal() {
		return j, jobs.ErrNotCancelable
	}
	j.Status = jobs.StatusCanceled
	f.byID[id] = j
	return j, nil
}

func (f *fakeJobs) Retry(_ context.Context, id string) (jobs.Job, error) {
	j, ok := f.byID[id]
	if !ok {
		return jobs.Job{}, jobs.ErrNotFound
	}
	if !j.Status.Terminal() {
		return j, jobs.ErrNotRetryable
	}
	j.Status = jobs.StatusQueued
	f.byID[id] = j
	return j, nil
}

func jobsRouter(f *fakeJobs) http.Handler {
	return New(Options{DevMode: true, Logger: slog.Default(), Jobs: f})
}

func postJSON(t *testing.T, h http.Handler, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, path, bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestJobCreateAndIdempotentReplay(t *testing.T) {
	f := newFakeJobs()
	h := jobsRouter(f)

	rec := postJSON(t, h, "/api/jobs", `{"kind":"probe","priority":2,"idempotency_key":"k1"}`)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("create status = %d, body %s", rec.Code, rec.Body)
	}
	var first jobCreateResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &first); err != nil {
		t.Fatal(err)
	}
	if !first.Created || first.Job.ID == "" {
		t.Fatalf("create body = %+v", first)
	}

	rec = postJSON(t, h, "/api/jobs", `{"kind":"probe","priority":2,"idempotency_key":"k1"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("replay status = %d, want 200", rec.Code)
	}
	var second jobCreateResponse
	json.Unmarshal(rec.Body.Bytes(), &second)
	if second.Created || second.Job.ID != first.Job.ID {
		t.Fatalf("replay = %+v, first id %s", second, first.Job.ID)
	}
}

func TestJobCreateRejectsBadSpec(t *testing.T) {
	f := newFakeJobs()
	f.failWith = fmt.Errorf("%w: target is required", jobs.ErrBadSpec)
	rec := postJSON(t, jobsRouter(f), "/api/jobs", `{"kind":"backup"}`)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422", rec.Code)
	}
}

func TestJobCancelMapsErrors(t *testing.T) {
	f := newFakeJobs()
	h := jobsRouter(f)
	rec := postJSON(t, h, "/api/jobs/missing/cancel", "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("missing status = %d, want 404", rec.Code)
	}
	f.byID["done"] = jobs.Job{ID: "done", Status: jobs.StatusSucceeded}
	rec = postJSON(t, h, "/api/jobs/done/cancel", "")
	if rec.Code != http.StatusConflict {
		t.Fatalf("finished status = %d, want 409", rec.Code)
	}
}

func TestJobGetAndList(t *testing.T) {
	f := newFakeJobs()
	h := jobsRouter(f)
	f.byID["a"] = jobs.Job{ID: "a", Kind: jobs.KindProbe, Status: jobs.StatusQueued}

	req := httptest.NewRequest(http.MethodGet, "/api/jobs/a", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("get status = %d", rec.Code)
	}

	req = httptest.NewRequest(http.MethodGet, "/api/jobs?limit=10", nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	var list jobListResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	if list.Count != 1 || list.Jobs[0].ID != "a" {
		t.Fatalf("list = %+v", list)
	}
}

func (f *fakeJobs) Logs(_ context.Context, id string, _ int64, _ int) (jobs.LogPage, error) {
	page := f.logs
	page.JobID = id
	return page, nil
}

// TestJobLogsEndpointIsMounted: /api/jobs/{id}/logs has to be a route, not just a
// handler. It was written and then never mounted, which the acceptance run found
// as "no such endpoint: /api/jobs/<id>/logs".
func TestJobLogsEndpointIsMounted(t *testing.T) {
	f := &fakeJobs{logs: jobs.LogPage{JobID: "j1", Lines: []jobs.LogLine{{Seq: 1, Line: "hi"}}}}
	h := New(Options{DevMode: true, Logger: slog.Default(), Jobs: f})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/jobs/j1/logs?after_seq=0&limit=5", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"line":"hi"`) {
		t.Fatalf("body = %s", rec.Body.String())
	}
}
