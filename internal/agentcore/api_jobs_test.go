package agentcore

// P4a-2 tests for the node job read surface and cancel. Every test runs against
// a real node database created by store.OpenNode and real rows written through
// jobrepo, because the endpoints are readers over those tables: a fake repo
// would pin the handlers but not the schema they actually depend on.

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"saopanel/internal/core/jobrepo"
	"saopanel/internal/core/store"
	"saopanel/pkg/agentapi"
)

type jobsFixture struct {
	s     *APIServer
	db    *store.DB
	repo  *jobrepo.Repo
	clock *apiTestClock
}

func newJobsFixture(t *testing.T) *jobsFixture {
	t.Helper()
	db, err := store.OpenNode(context.Background(), filepath.Join(t.TempDir(), "state", "node.db"))
	if err != nil {
		t.Fatalf("node db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	s, clock := newTestAPIServer(t, APIOptions{DB: db})
	return &jobsFixture{
		s: s, db: db, clock: clock,
		repo: jobrepo.New(db.SQL(), "n_test", clock.Now),
	}
}

// add writes one job row one clock minute after the previous one, so the list's
// created_at ordering is deterministic.
func (fx *jobsFixture) add(t *testing.T, id string, status jobrepo.Status) jobrepo.Job {
	t.Helper()
	fx.clock.at = fx.clock.at.Add(time.Minute)
	job, err := fx.repo.Create(context.Background(), jobrepo.Job{
		ID: id, Kind: "site_backup", Target: "site:" + id, Status: status, Priority: 3,
	})
	if err != nil {
		t.Fatalf("create job %s: %v", id, err)
	}
	return job
}

func (fx *jobsFixture) do(t *testing.T, method, path string) *httptest.ResponseRecorder {
	t.Helper()
	return apiDo(t, fx.s, method, path, apiTestToken, "req_jobs_0001")
}

func TestAPIJobsAuthRequired(t *testing.T) {
	fx := newJobsFixture(t)
	rec := apiDo(t, fx.s, http.MethodGet, apiPathJobs, "", "req_jobs_auth")
	wantAPIError(t, rec, http.StatusUnauthorized, "unauthenticated")
}

func TestAPIJobsList(t *testing.T) {
	fx := newJobsFixture(t)
	fx.add(t, "j1", jobrepo.StatusQueued)
	fx.add(t, "j2", jobrepo.StatusRunning)
	fx.add(t, "j3", jobrepo.StatusSucceeded)

	list := jobListOf(t, fx.do(t, http.MethodGet, apiPathJobs))
	if len(list.Items) != 3 || list.HasMore {
		t.Fatalf("list = %+v, want three items and no more", list)
	}
	// Newest first: created_at descending, which is the order the job page reads.
	if got := []string{list.Items[0].ID, list.Items[1].ID, list.Items[2].ID}; !slices.Equal(got, []string{"j3", "j2", "j1"}) {
		t.Fatalf("order = %v, want j3,j2,j1", got)
	}

	list = jobListOf(t, fx.do(t, http.MethodGet, apiPathJobs+"?status=running"))
	if len(list.Items) != 1 || list.Items[0].ID != "j2" || list.HasMore {
		t.Fatalf("status filter = %+v, want only j2", list)
	}

	list = jobListOf(t, fx.do(t, http.MethodGet, apiPathJobs+"?limit=2"))
	if len(list.Items) != 2 || !list.HasMore || list.Items[0].ID != "j3" {
		t.Fatalf("limit page = %+v, want j3,j2 and has_more", list)
	}

	// An undocumented status matches nothing rather than failing the read.
	list = jobListOf(t, fx.do(t, http.MethodGet, apiPathJobs+"?status=nope"))
	if len(list.Items) != 0 || list.HasMore || list.Items == nil {
		t.Fatalf("unknown status = %+v, want an empty non-nil page", list)
	}
}

func jobListOf(t *testing.T, rec *httptest.ResponseRecorder) agentapi.JobList {
	t.Helper()
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (%s)", rec.Code, rec.Body)
	}
	return dataAs[agentapi.JobList](t, envelopeOf(t, rec))
}

func TestAPIJobsGet(t *testing.T) {
	fx := newJobsFixture(t)
	created := fx.add(t, "j1", jobrepo.StatusQueued)

	rec := fx.do(t, http.MethodGet, apiPathJobs+"/j1")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (%s)", rec.Code, rec.Body)
	}
	job := dataAs[agentapi.Job](t, envelopeOf(t, rec))
	if job.ID != "j1" || job.Kind != "site_backup" || job.Target != "site:j1" {
		t.Fatalf("identity = %+v", job)
	}
	if job.Status != string(jobrepo.StatusQueued) || job.Priority != 3 || job.NodeID != "n_test" {
		t.Fatalf("state = %+v", job)
	}
	// A queued job has never run: the optional stamps and exit_code stay absent
	// rather than becoming zero values the panel would render.
	if job.StartedAt != nil || job.FinishedAt != nil || job.ExitCode != nil || job.CancelRequested {
		t.Fatalf("queued job optional fields = %+v", job)
	}
	if !job.CreatedAt.Equal(created.CreatedAt) {
		t.Fatalf("created_at = %v, want %v", job.CreatedAt, created.CreatedAt)
	}

	wantAPIError(t, fx.do(t, http.MethodGet, apiPathJobs+"/missing"), http.StatusNotFound, "job_not_found")
}

func TestAPIJobsLogs(t *testing.T) {
	fx := newJobsFixture(t)
	fx.add(t, "j1", jobrepo.StatusRunning)
	for _, line := range [][3]string{
		{"info", "stdout", "first"},
		{"warn", "stderr", "second"},
		{"error", "install", "third"},
	} {
		if _, err := fx.repo.AppendLog(context.Background(), "j1", line[0], line[1], line[2]); err != nil {
			t.Fatalf("append log: %v", err)
		}
	}

	page := jobLogsOf(t, fx.do(t, http.MethodGet, apiPathJobs+"/j1/logs"))
	if len(page.Items) != 3 || page.FirstSeq != 1 || page.NextSeq != 3 || page.Truncated {
		t.Fatalf("page = %+v, want seq 1..3 and no truncation", page)
	}
	if page.Items[1].Level != "warn" || page.Items[1].Stream != "stderr" || page.Items[1].Line != "second" {
		t.Fatalf("line = %+v", page.Items[1])
	}

	after := jobLogsOf(t, fx.do(t, http.MethodGet, apiPathJobs+"/j1/logs?after_seq=2"))
	if len(after.Items) != 1 || after.Items[0].Seq != 3 || after.FirstSeq != 3 || after.NextSeq != 3 {
		t.Fatalf("after page = %+v, want only seq 3", after)
	}

	empty := jobLogsOf(t, fx.do(t, http.MethodGet, apiPathJobs+"/j1/logs?after_seq=99"))
	if len(empty.Items) != 0 || empty.Items == nil || empty.FirstSeq != 0 || empty.NextSeq != 99 {
		t.Fatalf("empty page = %+v, want [] and next_seq 99", empty)
	}

	wantAPIError(t, fx.do(t, http.MethodGet, apiPathJobs+"/missing/logs"), http.StatusNotFound, "job_not_found")
}

func jobLogsOf(t *testing.T, rec *httptest.ResponseRecorder) agentapi.JobLogs {
	t.Helper()
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (%s)", rec.Code, rec.Body)
	}
	return dataAs[agentapi.JobLogs](t, envelopeOf(t, rec))
}

// TestAPIJobsLogsTruncated simulates the ring having dropped its first four
// lines. after_seq=0 must be told the window is gone; a poll from seq 4 (the
// last dropped one) is next to the retained window and needs no warning.
func TestAPIJobsLogsTruncated(t *testing.T) {
	fx := newJobsFixture(t)
	fx.add(t, "j1", jobrepo.StatusRunning)
	for i := 0; i < 6; i++ {
		if _, err := fx.repo.AppendLog(context.Background(), "j1", "", "", "line"); err != nil {
			t.Fatalf("append log: %v", err)
		}
	}
	if _, err := fx.db.SQL().Exec(`DELETE FROM job_logs WHERE job_id = 'j1' AND seq < 5`); err != nil {
		t.Fatalf("drop old lines: %v", err)
	}
	if _, err := fx.db.SQL().Exec(`UPDATE jobs SET first_seq = 5, log_truncated = 1 WHERE id = 'j1'`); err != nil {
		t.Fatalf("mark truncated: %v", err)
	}

	page := jobLogsOf(t, fx.do(t, http.MethodGet, apiPathJobs+"/j1/logs"))
	if len(page.Items) != 2 || page.FirstSeq != 5 || !page.Truncated {
		t.Fatalf("page = %+v, want seq 5..6 flagged truncated", page)
	}
	contiguous := jobLogsOf(t, fx.do(t, http.MethodGet, apiPathJobs+"/j1/logs?after_seq=4"))
	if contiguous.Truncated {
		t.Fatalf("a poll from the last dropped seq must not report truncation: %+v", contiguous)
	}
}

func TestAPIJobsCancel(t *testing.T) {
	fx := newJobsFixture(t)
	fx.add(t, "j1", jobrepo.StatusRunning)
	fx.add(t, "j2", jobrepo.StatusSucceeded)

	rec := fx.do(t, http.MethodPost, apiPathJobs+"/j1/cancel")
	if rec.Code != http.StatusAccepted {
		t.Fatalf("cancel status = %d, want 202 (%s)", rec.Code, rec.Body)
	}
	job := dataAs[agentapi.Job](t, envelopeOf(t, rec))
	if !job.CancelRequested || job.Status != string(jobrepo.StatusRunning) {
		t.Fatalf("cancel answer = %+v, want a flagged running job", job)
	}
	stored, err := fx.repo.Get(context.Background(), "j1")
	if err != nil || !stored.CancelRequested {
		t.Fatalf("stored job = %+v/%v, want cancel_requested", stored, err)
	}

	// A repeat is idempotent: 200 and the same job, not a second transition.
	rec = fx.do(t, http.MethodPost, apiPathJobs+"/j1/cancel")
	if rec.Code != http.StatusOK {
		t.Fatalf("repeat cancel status = %d, want 200 (%s)", rec.Code, rec.Body)
	}
	if repeat := dataAs[agentapi.Job](t, envelopeOf(t, rec)); !repeat.CancelRequested {
		t.Fatalf("repeat cancel = %+v", repeat)
	}

	wantAPIError(t, fx.do(t, http.MethodPost, apiPathJobs+"/j2/cancel"),
		http.StatusConflict, "job_conflict")
	wantAPIError(t, fx.do(t, http.MethodPost, apiPathJobs+"/missing/cancel"),
		http.StatusNotFound, "job_not_found")
}

func TestAPIJobsMethods(t *testing.T) {
	fx := newJobsFixture(t)
	fx.add(t, "j1", jobrepo.StatusRunning)

	cases := []struct {
		method, path, allow string
	}{
		{http.MethodPost, apiPathJobs, http.MethodGet},
		{http.MethodDelete, apiPathJobs, http.MethodGet},
		{http.MethodPut, apiPathJobs + "/j1", http.MethodGet},
		{http.MethodPost, apiPathJobs + "/j1/logs", http.MethodGet},
		{http.MethodGet, apiPathJobs + "/j1/cancel", http.MethodPost},
		{http.MethodDelete, apiPathJobs + "/j1/cancel", http.MethodPost},
	}
	for _, tc := range cases {
		rec := fx.do(t, tc.method, tc.path)
		wantAPIError(t, rec, http.StatusMethodNotAllowed, "method_not_allowed")
		if got := rec.Header().Get("Allow"); got != tc.allow {
			t.Fatalf("%s %s Allow = %q, want %q", tc.method, tc.path, got, tc.allow)
		}
	}
	// A malformed path under the surface is a 404, not a fall-through.
	for _, path := range []string{apiPathJobs + "/", apiPathJobs + "/j1/bogus"} {
		wantAPIError(t, fx.do(t, http.MethodGet, path), http.StatusNotFound, "not_found")
	}
}

// TestAPIJobsUnavailable pins the fail-closed answer: a server without the node
// database cannot serve jobs, and it must say so instead of returning an empty
// list that looks like "no jobs on this node".
func TestAPIJobsUnavailable(t *testing.T) {
	s, _ := newTestAPIServer(t, APIOptions{})
	cases := []struct{ method, path string }{
		{http.MethodGet, apiPathJobs},
		{http.MethodGet, apiPathJobs + "/j1"},
		{http.MethodGet, apiPathJobs + "/j1/logs"},
		{http.MethodPost, apiPathJobs + "/j1/cancel"},
	}
	for _, tc := range cases {
		rec := apiDo(t, s, tc.method, tc.path, apiTestToken, "req_jobs_503")
		wantAPIError(t, rec, http.StatusServiceUnavailable, "jobs_unavailable")
	}

	// A server without an agent has no node identity to own the store either.
	fx := newJobsFixture(t)
	fx.add(t, "j1", jobrepo.StatusQueued)
	fx.s.agent = nil
	wantAPIError(t, fx.do(t, http.MethodGet, apiPathJobs),
		http.StatusServiceUnavailable, "jobs_unavailable")
}

func TestAPIJobsCapabilities(t *testing.T) {
	caps, _ := fetchCapabilities(t)
	dom, ok := caps.Domains[agentapi.DomainJobs]
	if !ok {
		t.Fatal("the jobs domain is missing from capabilities")
	}
	if !dom.Read || !dom.Write || dom.LongTasks || dom.Approval != agentapi.ApprovalNone {
		t.Fatalf("jobs domain = %+v", dom)
	}
	want := []string{"list", "get", "logs", "cancel"}
	if !slices.Equal(dom.Features, want) {
		t.Fatalf("jobs features = %v, want %v", dom.Features, want)
	}
	// Streaming must be [] on the wire, not null: the SSE events stream is not
	// served by this build.
	if dom.Streaming == nil || len(dom.Streaming) != 0 {
		t.Fatalf("jobs streaming = %v, want []", dom.Streaming)
	}
}
