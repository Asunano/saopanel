package agentcore

// P4a-2: the read side of the node job store plus cancel (agent-api §9.12,
// §10.3, §10.5). The job tables live in the agent database
// (migrations/node/0006_jobs.sql) and are read through internal/core/jobrepo;
// there is no panel queue behind this surface.
//
// Served here: GET /v1/jobs, GET /v1/jobs/{id}, GET /v1/jobs/{id}/logs and
// POST /v1/jobs/{id}/cancel. The SSE events stream (§10.4) and job creation
// (§10.2) are later milestones, so a POST to the collection is 405 rather than
// a route that pretends to accept a spec.
//
// Cancel is the one write in the whole API that does not verify an approval
// token: stopping work reduces risk, and asking a human to approve a stop-loss
// is the wrong delay (§4.7). It is still a write method, still authenticated,
// and still auditable when the audit chain lands (P4a-3).
//
// database/sql is deliberately absent (lint-arch rule 10 keeps transport and
// SQL apart): the handle comes from s.db.SQL() through jobrepo.New.

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"saopanel/internal/core/jobrepo"
	"saopanel/pkg/agentapi"
)

const (
	apiPathJobs = "/v1/jobs"

	// The route words under /v1/jobs/{id}/. Constants because the dispatcher
	// and the handlers must agree on the exact spelling.
	jobRouteLogs   = "logs"
	jobRouteCancel = "cancel"

	// Job list page bounds (§10.3): 50 by default, 200 at most. They match
	// jobrepo.List's own cap, so the agent never promises a page the store
	// cannot fill.
	jobListDefaultLimit = 50
	jobListMaxLimit     = 200

	// Log page bounds. jobrepo.Logs defaults to 200 and caps at 1000, so the
	// handler publishes the same ceiling instead of inventing a smaller one.
	jobLogsDefaultLimit = 200
	jobLogsMaxLimit     = 1000
)

// routeJobs dispatches the whole job surface. It claims every path under
// /v1/jobs/ (a malformed one is this surface's 404) and reports false only for
// a path outside the prefix, so route can keep answering its own 404.
func (s *APIServer) routeJobs(w http.ResponseWriter, r *http.Request, rid string) bool {
	if r.URL.Path == apiPathJobs {
		if requireGET(w, r, rid) {
			s.handleJobList(w, r, rid)
		}
		return true
	}
	segs, ok := jobPathSegments(r.URL.Path)
	if !ok {
		return false
	}
	switch {
	case len(segs) == 1:
		s.routeJobItem(w, r, rid, segs[0])
	case len(segs) == 2 && segs[1] == jobRouteLogs:
		if requireGET(w, r, rid) {
			s.handleJobLogs(w, r, rid, segs[0])
		}
	case len(segs) == 2 && segs[1] == jobRouteCancel:
		s.routeJobCancel(w, r, rid, segs[0])
	default:
		writeAPIError(w, http.StatusNotFound, "not_found", "no such endpoint", rid)
	}
	return true
}

// jobPathSegments splits what follows /v1/jobs/. The second result is false
// only for a path outside the surface. A trailing slash, an empty segment or a
// deeper path returns a nil segment list with true: the path is still claimed,
// and the caller answers 404.
func jobPathSegments(p string) ([]string, bool) {
	rest, ok := strings.CutPrefix(p, apiPathJobs+"/")
	if !ok {
		return nil, false
	}
	segs := strings.Split(rest, "/")
	if len(segs) > 2 {
		return nil, true
	}
	for _, seg := range segs {
		if seg == "" {
			return nil, true
		}
	}
	return segs, true
}

// routeJobItem is GET /v1/jobs/{id}. The only method is GET: a job is created
// through a domain endpoint or the (not yet implemented) POST collection, never
// by PUT on an id.
func (s *APIServer) routeJobItem(w http.ResponseWriter, r *http.Request, rid, id string) {
	if requireGET(w, r, rid) {
		s.handleJobGet(w, r, rid, id)
	}
}

// routeJobCancel is POST /v1/jobs/{id}/cancel. It runs outside runWrite: no
// approval token, no idempotency placeholder, no approval_consumed row (§4.7).
func (s *APIServer) routeJobCancel(w http.ResponseWriter, r *http.Request, rid, id string) {
	if r.Method != http.MethodPost {
		writeMethodNotAllowed(w, rid, http.MethodPost)
		return
	}
	s.handleJobCancel(w, r, rid, id)
}

// handleJobList answers GET /v1/jobs?limit=&status=.
//
// Status is filtered in memory because jobrepo.List has no status argument in
// P4a-2; a filter therefore scans the full 200-row window and a client without
// one costs limit+1 rows. HasMore means "more matching rows were seen than this
// page kept", which is a hint that the page was cut, not a cursor promise — the
// list has no cursor yet (§10.3).
//
// A status that is not a documented state matches nothing instead of failing
// the read: an unknown state is a client display bug, and an empty page says so
// without hiding jobs that do exist.
func (s *APIServer) handleJobList(w http.ResponseWriter, r *http.Request, rid string) {
	repo, ok := s.jobsRepo(w, rid)
	if !ok {
		return
	}
	limit := jobLimitArg(r.URL.Query().Get("limit"), jobListDefaultLimit, jobListMaxLimit)
	status := strings.TrimSpace(r.URL.Query().Get("status"))
	scan := limit + 1
	if status != "" {
		scan = jobListMaxLimit
	}
	rows, err := repo.List(r.Context(), scan)
	if err != nil {
		s.writeJobStoreError(w, rid, "list jobs", err)
		return
	}
	items := make([]agentapi.Job, 0, limit)
	matched := 0
	for _, j := range rows {
		if status != "" && string(j.Status) != status {
			continue
		}
		matched++
		if len(items) < limit {
			items = append(items, apiJob(j))
		}
	}
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{
		OK: true,
		Data: agentapi.JobList{
			Items:   items,
			HasMore: matched > limit,
		},
		RequestID: rid,
	})
}

// handleJobGet answers GET /v1/jobs/{id}. An unknown id is 404 job_not_found,
// never an empty Job that a caller could read as "still queued".
func (s *APIServer) handleJobGet(w http.ResponseWriter, r *http.Request, rid, id string) {
	repo, ok := s.jobsRepo(w, rid)
	if !ok {
		return
	}
	job, err := repo.Get(r.Context(), id)
	if err != nil {
		s.writeJobLookupError(w, rid, err)
		return
	}
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{OK: true, Data: apiJob(job), RequestID: rid})
}

// handleJobLogs answers GET /v1/jobs/{id}/logs?after_seq=&limit=. It is the
// polling fallback for the SSE stream: lines with seq > after_seq, ascending,
// plus the next after_seq to send.
//
// The job row is read first for two reasons: it proves the id exists before the
// log query (whose ErrNotFound would otherwise be indistinguishable from an
// empty log), and its ring counters are the only way to tell a caller that the
// window it asked for has already been trimmed.
func (s *APIServer) handleJobLogs(w http.ResponseWriter, r *http.Request, rid, id string) {
	repo, ok := s.jobsRepo(w, rid)
	if !ok {
		return
	}
	after := jobLogsAfter(r)
	limit := jobLimitArg(r.URL.Query().Get("limit"), jobLogsDefaultLimit, jobLogsMaxLimit)
	job, err := repo.Get(r.Context(), id)
	if err != nil {
		s.writeJobLookupError(w, rid, err)
		return
	}
	lines, err := repo.Logs(r.Context(), id, after, limit)
	if err != nil {
		s.writeJobLookupError(w, rid, err)
		return
	}
	items := make([]agentapi.JobLog, 0, len(lines))
	for _, l := range lines {
		items = append(items, agentapi.JobLog{
			Seq: l.Seq, TS: l.TS, Level: l.Level, Stream: l.Stream, Line: l.Line,
		})
	}
	page := agentapi.JobLogs{Items: items, NextSeq: after}
	if len(items) > 0 {
		page.FirstSeq = items[0].Seq
		page.NextSeq = items[len(items)-1].Seq
	}
	// The ring starts at FirstSeq once it has dropped line one. A request that
	// asks from before that window lost lines it can no longer fetch here. The
	// comparison is written as after < FirstSeq-1 so a huge after_seq cannot
	// overflow.
	page.Truncated = job.LogTruncated && job.FirstSeq > 0 && after < job.FirstSeq-1
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{OK: true, Data: page, RequestID: rid})
}

// handleJobCancel answers POST /v1/jobs/{id}/cancel.
//
// 202 means the request was accepted and the executor still has to stop the
// job; 200 means the flag was already set and the answer is the same job
// (cancel is idempotent, §10.5). A terminal job is 409 job_conflict: there is
// nothing to stop, and a success would tell a client a finished job stopped
// because of it. An unknown id is 404.
//
// The flag alone is what this endpoint owns. The executor that watches
// cancel_requested and moves the row to canceled lives above jobrepo; P4a-2's
// HTTP surface must not invent a terminal status the runner has not written.
func (s *APIServer) handleJobCancel(w http.ResponseWriter, r *http.Request, rid, id string) {
	repo, ok := s.jobsRepo(w, rid)
	if !ok {
		return
	}
	job, err := repo.Get(r.Context(), id)
	if err != nil {
		s.writeJobLookupError(w, rid, err)
		return
	}
	if job.Status.Terminal() {
		writeAPIError(w, http.StatusConflict, "job_conflict",
			"job "+id+" is already "+string(job.Status), rid)
		return
	}
	if job.CancelRequested {
		writeAPIJSON(w, http.StatusOK, agentapi.Envelope{OK: true, Data: apiJob(job), RequestID: rid})
		return
	}
	if err := repo.RequestCancel(r.Context(), id); err != nil {
		s.writeJobLookupError(w, rid, err)
		return
	}
	job, err = repo.Get(r.Context(), id)
	if err != nil {
		s.writeJobLookupError(w, rid, err)
		return
	}
	writeAPIJSON(w, http.StatusAccepted, agentapi.Envelope{OK: true, Data: apiJob(job), RequestID: rid})
}

// jobsRepo builds the job repository for one request. It fails closed with 503
// jobs_unavailable when the server has no node database (the job tables are in
// it) or no agent (there is no node identity to stamp a future write with).
// The repository is a thin pair of pointers, so building it per request costs
// nothing and no cache can go stale across a database reopen.
func (s *APIServer) jobsRepo(w http.ResponseWriter, rid string) (*jobrepo.Repo, bool) {
	if s.db == nil || s.agent == nil {
		writeAPIError(w, http.StatusServiceUnavailable, "jobs_unavailable",
			"the node job store is not configured on this agent", rid)
		return nil, false
	}
	return jobrepo.New(s.db.SQL(), s.agent.NodeID(), s.now), true
}

// writeJobLookupError maps the repository's typed failures: an unknown id is
// 404 job_not_found, a state conflict during cancel is 409 job_conflict, and
// anything else is a 500 whose detail stays in the agent log (it may name the
// database file).
func (s *APIServer) writeJobLookupError(w http.ResponseWriter, rid string, err error) {
	switch {
	case errors.Is(err, jobrepo.ErrNotFound):
		writeAPIError(w, http.StatusNotFound, "job_not_found",
			"no job with that id exists on this node", rid)
	case errors.Is(err, jobrepo.ErrConflict):
		writeAPIError(w, http.StatusConflict, "job_conflict",
			"the job is not in a state that allows this operation", rid)
	default:
		s.writeJobStoreError(w, rid, "job read", err)
	}
}

// writeJobStoreError is the one 500 path: a stable code for the client, the
// driver's detail only in the agent log.
func (s *APIServer) writeJobStoreError(w http.ResponseWriter, rid, what string, err error) {
	s.log.Error("agent api: "+what+" failed", "err", err)
	writeAPIError(w, http.StatusInternalServerError, "internal",
		"cannot read the job store", rid)
}

// apiJob maps a repository row to the wire DTO. Zero started/finished stamps
// become absent fields rather than year-one dates; exit_code keeps its nil.
func apiJob(j jobrepo.Job) agentapi.Job {
	out := agentapi.Job{
		ID:              j.ID,
		Kind:            j.Kind,
		Target:          j.Target,
		Status:          string(j.Status),
		Priority:        j.Priority,
		Attempt:         j.Attempt,
		Progress:        j.Progress,
		Message:         j.Message,
		ExitCode:        j.ExitCode,
		CreatedAt:       j.CreatedAt,
		CancelRequested: j.CancelRequested,
		NodeID:          j.NodeID,
	}
	if !j.StartedAt.IsZero() {
		started := j.StartedAt
		out.StartedAt = &started
	}
	if !j.FinishedAt.IsZero() {
		finished := j.FinishedAt
		out.FinishedAt = &finished
	}
	return out
}

// jobLimitArg parses a page-size query value with a default and a ceiling. A
// value that is not a positive integer keeps the default: a malformed limit is
// a client bug, not a reason to refuse a read.
func jobLimitArg(raw string, def, max int) int {
	n, err := strconv.Atoi(raw)
	if err != nil || n <= 0 {
		return def
	}
	if n > max {
		return max
	}
	return n
}

// jobLogsAfter parses ?after_seq=. Anything missing, malformed or negative is
// treated as 0 (send the whole retained window) rather than as an error.
func jobLogsAfter(r *http.Request) int64 {
	n, err := strconv.ParseInt(r.URL.Query().Get("after_seq"), 10, 64)
	if err != nil || n < 0 {
		return 0
	}
	return n
}
