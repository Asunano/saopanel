package agentcore

// P4c-3: the scheduled-task HTTP surface (agent-api §9.5). This file routes the
// whole /v1/cron surface and serves the reads; api_cron_write.go owns the
// mutations. Reads go straight to cronrepo; every write runs the shared method
// -> idempotency -> approval -> handler pipeline.
//
// database/sql stays absent (lint-arch rule 10): the repository is built from
// s.db, which api_server.go wires once.

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"saopanel/internal/core/cronrepo"
	"saopanel/internal/core/jobrepo"
	"saopanel/internal/core/store"
	"saopanel/pkg/agentapi"
)

const (
	apiPathCronTasks  = "/v1/cron/tasks"
	apiPathCronRuns   = "/v1/cron/runs"
	apiPathCronPrefix = "/v1/cron/"

	cronRouteTasks   = "tasks"
	cronRouteRuns    = "runs"
	cronRouteEnable  = "enable"
	cronRouteDisable = "disable"
	cronRouteRun     = "run"

	// cronJobKind is the node job kind of a run; target is the task id, the
	// contract's ownership link between a task and its history.
	cronJobKind = "cron_run"
	// cronRunPriority is the panel's manual tier: a click must not sort below an
	// automatic snapshot in jobrepo's priority DESC queue.
	cronRunPriority = 2

	codeCronUnavailable        = "cron_unavailable"
	codeCronTaskNotFound       = "cron_task_not_found"
	codeCronConflict           = "cron_conflict"
	codeCronBusy               = "cron_busy"
	codeCronBackendUnsupported = "unsupported_for_backend"
)

// newCronRepo wires the scheduled-task repository from the agent database. A
// nil database means no cron surface at all: the field stays nil and every cron
// route answers 503 cron_unavailable.
func newCronRepo(db *store.DB, nodeID string, now func() time.Time) *cronrepo.Repo {
	if db == nil {
		return nil
	}
	return cronrepo.New(db.SQL(), nodeID, now)
}

// routeCron owns every path under /v1/cron/. A malformed path is this
// surface's 404, and a path outside the prefix is not claimed.
func (s *APIServer) routeCron(w http.ResponseWriter, r *http.Request, rid string) bool {
	rest, ok := strings.CutPrefix(r.URL.Path, apiPathCronPrefix)
	if !ok {
		return false
	}
	segs := strings.Split(rest, "/")
	switch {
	case len(segs) == 1 && segs[0] == cronRouteTasks:
		s.routeCronTasks(w, r, rid)
	case len(segs) == 1 && segs[0] == cronRouteRuns:
		if requireGET(w, r, rid) {
			s.handleCronRuns(w, r, rid)
		}
	case len(segs) == 2 && segs[0] == cronRouteTasks && segs[1] != "":
		s.routeCronTask(w, r, rid, segs[1])
	case len(segs) == 3 && segs[0] == cronRouteTasks && segs[1] != "":
		s.routeCronTaskAction(w, r, rid, segs[1], segs[2])
	default:
		writeAPIError(w, http.StatusNotFound, "not_found", "no such endpoint", rid)
	}
	return true
}

// routeCronTasks splits GET (list) and POST (create). The readiness gate runs
// before runWrite so a node without the agent database answers cron_unavailable
// instead of an approval dependency error.
func (s *APIServer) routeCronTasks(w http.ResponseWriter, r *http.Request, rid string) {
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		s.handleCronTaskList(w, r, rid)
	case http.MethodPost:
		if s.cronReady(w, rid) {
			s.runCronWrite(w, r, apiToolCronWrite, http.MethodPost, rid, s.handleCronTaskCreate)
		}
	default:
		writeMethodNotAllowed(w, rid, "GET, HEAD, POST")
	}
}

// routeCronTask handles one task: GET is the read, PUT the conditional replace,
// DELETE the conditional removal.
func (s *APIServer) routeCronTask(w http.ResponseWriter, r *http.Request, rid, id string) {
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		s.handleCronTaskGet(w, r, rid, id)
	case http.MethodPut:
		if s.cronReady(w, rid) {
			s.runCronWrite(w, r, apiToolCronWrite, http.MethodPut, rid,
				func(w http.ResponseWriter, r *http.Request, rid string) {
					s.handleCronTaskUpdate(w, r, rid, id)
				})
		}
	case http.MethodDelete:
		if s.cronReady(w, rid) {
			s.runCronWrite(w, r, apiToolCronWrite, http.MethodDelete, rid,
				func(w http.ResponseWriter, r *http.Request, rid string) {
					s.handleCronTaskDelete(w, r, rid, id)
				})
		}
	default:
		writeMethodNotAllowed(w, rid, "GET, HEAD, PUT, DELETE")
	}
}

// routeCronTaskAction handles POST .../{id}/enable|disable|run. Enable and
// disable are cron.write; a manual run is cron.run because it starts work.
func (s *APIServer) routeCronTaskAction(w http.ResponseWriter, r *http.Request, rid, id, action string) {
	switch action {
	case cronRouteEnable, cronRouteDisable, cronRouteRun:
	default:
		writeAPIError(w, http.StatusNotFound, "not_found", "no such endpoint", rid)
		return
	}
	if r.Method != http.MethodPost {
		writeMethodNotAllowed(w, rid, http.MethodPost)
		return
	}
	if !s.cronReady(w, rid) {
		return
	}
	if action == cronRouteRun {
		s.runCronWrite(w, r, apiToolCronRun, http.MethodPost, rid,
			func(w http.ResponseWriter, r *http.Request, rid string) {
				s.handleCronRun(w, r, rid, id)
			})
		return
	}
	enabled := action == cronRouteEnable
	s.runCronWrite(w, r, apiToolCronWrite, http.MethodPost, rid,
		func(w http.ResponseWriter, r *http.Request, rid string) {
			s.handleCronEnabled(w, r, rid, id, enabled)
		})
}

// cronRootConfirm enforces the second factor for a root task. The approval
// token already names cron.write/run; repeating the task name prevents a
// token minted for one harmless task from being replayed onto a root command.
func cronRootConfirm(w http.ResponseWriter, r *http.Request, rid, taskName, bodyConfirm string) bool {
	if bodyConfirm == "" {
		bodyConfirm = strings.TrimSpace(r.URL.Query().Get("confirm"))
	}
	if strings.TrimSpace(bodyConfirm) != strings.TrimSpace(taskName) {
		writeCronArgs(w, rid, `a root task must repeat its name in "confirm" or ?confirm=`)
		return false
	}
	return true
}

// cronReady is the fail-closed gate for every cron route.
func (s *APIServer) cronReady(w http.ResponseWriter, rid string) bool {
	if s.cron != nil {
		return true
	}
	writeAPIError(w, http.StatusServiceUnavailable, codeCronUnavailable,
		"the scheduled-task store is not configured on this agent", rid)
	return false
}

// handleCronTaskList answers GET /v1/cron/tasks.
func (s *APIServer) handleCronTaskList(w http.ResponseWriter, r *http.Request, rid string) {
	if !s.cronReady(w, rid) {
		return
	}
	rows, err := s.cron.List(r.Context())
	if err != nil {
		s.writeCronStoreError(w, rid, "list cron tasks", err)
		return
	}
	items := make([]agentapi.CronTask, 0, len(rows))
	for _, row := range rows {
		items = append(items, apiCronTask(row))
	}
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{
		OK: true, Data: agentapi.CronTaskList{Items: items}, RequestID: rid,
	})
}

// handleCronTaskGet answers GET /v1/cron/tasks/{id} with the row's ETag and a
// bodyless 304 on a matching If-None-Match.
func (s *APIServer) handleCronTaskGet(w http.ResponseWriter, r *http.Request, rid, id string) {
	if !s.cronReady(w, rid) {
		return
	}
	row, err := s.cron.Get(r.Context(), id)
	if err != nil {
		s.writeCronError(w, rid, err)
		return
	}
	etag := row.ETag()
	w.Header().Set("ETag", etag)
	if etagMatches(r.Header.Get("If-None-Match"), etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{OK: true, Data: apiCronTask(row), RequestID: rid})
}

// handleCronRuns answers GET /v1/cron/runs?task=&limit=. The run history is the
// node job table: rows of kind cron_run, newest first, optionally one task.
func (s *APIServer) handleCronRuns(w http.ResponseWriter, r *http.Request, rid string) {
	if !s.cronReady(w, rid) {
		return
	}
	jobs, ok := s.jobsRepo(w, rid)
	if !ok {
		return
	}
	taskID := strings.TrimSpace(r.URL.Query().Get("task"))
	limit := jobLimitArg(r.URL.Query().Get("limit"), jobListDefaultLimit, jobListMaxLimit)
	rows, err := jobs.List(r.Context(), jobListMaxLimit)
	if err != nil {
		s.writeJobStoreError(w, rid, "list cron runs", err)
		return
	}
	items := make([]agentapi.CronRun, 0, limit)
	for _, job := range rows {
		if job.Kind != cronJobKind || (taskID != "" && job.Target != taskID) {
			continue
		}
		items = append(items, apiCronRun(job))
		if len(items) == limit {
			break
		}
	}
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{
		OK: true, Data: agentapi.CronRunList{Items: items}, RequestID: rid,
	})
}

// apiCronTask maps one row to the wire DTO. Zero run stamps are omitted rather
// than sent as year-one dates.
func apiCronTask(t cronrepo.Task) agentapi.CronTask {
	out := agentapi.CronTask{
		ID: t.ID, Name: t.Name, Expr: t.Expr, Command: t.Command,
		Backend: string(t.Backend), Overlap: string(t.Overlap), TimeoutSec: t.TimeoutSec,
		Enabled: t.Enabled, Type: t.Type, Params: json.RawMessage(t.Params),
		CatchUp: t.CatchUp, RunAs: t.RunAs, LastStatus: t.LastStatus,
		LastJobID: t.LastJobID, Version: t.ResourceVersion, ETag: t.ETag(),
		CreatedAt: t.CreatedAt, UpdatedAt: t.UpdatedAt,
		NextRunAt: cronTime(t.NextRunAt), LastRunAt: cronTime(t.LastRunAt),
	}
	return out
}

// cronTime returns nil for the row's "not set" zero stamp.
func cronTime(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}

// apiCronRun maps one node job row to a run-history item.
func apiCronRun(j jobrepo.Job) agentapi.CronRun {
	out := agentapi.CronRun{
		JobID: j.ID, TaskID: j.Target, Status: string(j.Status),
		Message: j.Message, CreatedAt: j.CreatedAt,
		StartedAt: cronTime(j.StartedAt), FinishedAt: cronTime(j.FinishedAt),
	}
	if j.ExitCode != nil {
		v := *j.ExitCode
		out.ExitCode = &v
	}
	return out
}

// writeCronStoreError is the one 500 path: stable code to the client, detail
// only in the agent log.
func (s *APIServer) writeCronStoreError(w http.ResponseWriter, rid, what string, err error) {
	s.log.Error("agent api: "+what+" failed", "err", err, "request_id", rid)
	writeAPIError(w, http.StatusInternalServerError, "internal",
		"cannot read or write the scheduled-task store", rid)
}
