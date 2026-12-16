package agentcore

// P4c-3: the write half of /v1/cron. One approval tool (cron.write) authorizes
// create, update, delete, enable and disable; cron.run authorizes a manual run.
// Every handler is reached through runCronWrite below, the shared method ->
// idempotency -> approval -> handler pipeline, because the cron.write routes use
// three different methods and runWrite's method table maps one tool to one
// method.

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"sync"

	"saopanel/internal/core/cronrepo"
	"saopanel/internal/core/jobrepo"
	cronpkg "saopanel/internal/cron"
	"saopanel/pkg/agentapi"
	"saopanel/pkg/protocol"
)

// runCronWrite is runWrite with an explicit method. Keeping it here instead of
// widening writeToolMethod avoids changing the shared file-write table for one
// domain.
func (s *APIServer) runCronWrite(w http.ResponseWriter, r *http.Request,
	tool, method, rid string, handler apiWriteHandler) {
	if !requireWriteMethod(w, r, method, rid) {
		return
	}
	pending, ok := s.beginIdempotent(w, r, rid)
	if !ok {
		return
	}
	if !s.requireApproval(w, r, tool, rid) {
		s.abortIdempotent(context.Background(), pending)
		return
	}
	if pending == nil {
		handler(w, r, rid)
		return
	}
	cap := newIdemCapture()
	handler(cap, r, rid)
	s.finishIdempotent(w, cap, pending, rid)
}

// handleCronTaskCreate answers POST /v1/cron/tasks with 201, Location and ETag.
func (s *APIServer) handleCronTaskCreate(w http.ResponseWriter, r *http.Request, rid string) {
	in, ok := decodeCronTask(w, r, rid)
	if !ok {
		return
	}
	id := strings.TrimSpace(in.ID)
	if id == "" {
		id = "cron_" + randomID()
	}
	task, err := cronTaskFromAPI(in, id)
	if err != nil {
		writeCronArgs(w, rid, err.Error())
		return
	}
	if task.RunAs == "root" && !cronRootConfirm(w, r, rid, task.Name, in.Confirm) {
		return
	}
	if !validateSystemCron(w, rid, task) {
		return
	}
	row, err := s.cron.Create(r.Context(), task)
	if err != nil {
		s.writeCronError(w, rid, err)
		return
	}
	if !s.syncSystemCronOrError(w, r, rid) {
		return
	}
	w.Header().Set("Location", apiPathCronTasks+"/"+row.ID)
	w.Header().Set("ETag", row.ETag())
	writeAPIJSON(w, http.StatusCreated, agentapi.Envelope{OK: true, Data: apiCronTask(row), RequestID: rid})
}

// handleCronTaskUpdate answers PUT /v1/cron/tasks/{id}. The request must name
// the version it read through If-Match or body expected_version; a stale one is
// a 409 with the row untouched.
func (s *APIServer) handleCronTaskUpdate(w http.ResponseWriter, r *http.Request, rid, id string) {
	in, ok := decodeCronTask(w, r, rid)
	if !ok {
		return
	}
	if in.ID != "" && in.ID != id {
		writeCronArgs(w, rid, "the id in the body must equal the id in the path")
		return
	}
	rv, ok := cronPutVersion(w, r, id, rid, in.ExpectedVersion)
	if !ok {
		return
	}
	task, err := cronTaskFromAPI(in, id)
	if err != nil {
		writeCronArgs(w, rid, err.Error())
		return
	}
	if task.RunAs == "root" && !cronRootConfirm(w, r, rid, task.Name, in.Confirm) {
		return
	}
	if !validateSystemCron(w, rid, task) {
		return
	}
	row, err := s.cron.UpdateWithVersion(r.Context(), task, rv)
	if err != nil {
		s.writeCronError(w, rid, err)
		return
	}
	if !s.syncSystemCronOrError(w, r, rid) {
		return
	}
	w.Header().Set("ETag", row.ETag())
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{OK: true, Data: apiCronTask(row), RequestID: rid})
}

// handleCronTaskDelete answers DELETE /v1/cron/tasks/{id}. If-Match is
// mandatory and the success answer is an empty 204.
func (s *APIServer) handleCronTaskDelete(w http.ResponseWriter, r *http.Request, rid, id string) {
	rv, ok := requireCronIfMatch(w, r, id, rid)
	if !ok {
		return
	}
	if err := s.cron.DeleteWithVersion(r.Context(), id, rv); err != nil {
		s.writeCronError(w, rid, err)
		return
	}
	if !s.syncSystemCronOrError(w, r, rid) {
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleCronEnabled answers POST .../enable|disable: If-Match is mandatory and
// the answer is the updated task.
func (s *APIServer) handleCronEnabled(w http.ResponseWriter, r *http.Request, rid, id string, enabled bool) {
	rv, ok := requireCronIfMatch(w, r, id, rid)
	if !ok {
		return
	}
	row, err := s.cron.EnabledWithVersion(r.Context(), id, enabled, rv)
	if err != nil {
		s.writeCronError(w, rid, err)
		return
	}
	if !s.syncSystemCronOrError(w, r, rid) {
		return
	}
	w.Header().Set("ETag", row.ETag())
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{OK: true, Data: apiCronTask(row), RequestID: rid})
}

// cronRunLocks serializes the busy check and the job insert for one task, so
// two simultaneous run requests cannot both observe "no active job" and queue
// two rows. The lock is per task and bounded by the task set.
var cronRunLocks = struct {
	mu sync.Mutex
	m  map[string]*sync.Mutex
}{m: make(map[string]*sync.Mutex)}

func lockCronRun(id string) func() {
	cronRunLocks.mu.Lock()
	mu, ok := cronRunLocks.m[id]
	if !ok {
		mu = &sync.Mutex{}
		cronRunLocks.m[id] = mu
	}
	cronRunLocks.mu.Unlock()
	mu.Lock()
	return mu.Unlock
}

// handleCronRun answers POST .../run: one queued cron_run node job, 202 and
// Location /v1/jobs/{job_id}. A second run while one is queued or running is
// 409 cron_busy; only the internal backend is executable here.
func (s *APIServer) handleCronRun(w http.ResponseWriter, r *http.Request, rid, id string) {
	task, err := s.cron.Get(r.Context(), id)
	if err != nil {
		s.writeCronError(w, rid, err)
		return
	}
	if task.RunAs == "root" && !cronRootConfirm(w, r, rid, task.Name, "") {
		return
	}
	if task.Backend != cronrepo.BackendInternal {
		writeAPIErrorDetails(w, http.StatusConflict, codeCronBackendUnsupported,
			"the system cron backend is recorded but not executed by this agent", rid,
			map[string]any{"backend": string(task.Backend)})
		return
	}
	unlock := lockCronRun(id)
	defer unlock()
	jobs, ok := s.jobsRepo(w, rid)
	if !ok {
		return
	}
	active, busy, err := jobs.ActiveForTarget(r.Context(), cronJobKind, id)
	if err != nil {
		s.writeJobStoreError(w, rid, "active cron job lookup", err)
		return
	}
	if busy {
		writeAPIErrorDetails(w, http.StatusConflict, codeCronBusy,
			"a run for task "+id+" is already queued or running", rid,
			map[string]any{"job_id": active.ID})
		return
	}
	job, err := jobs.Create(r.Context(), jobrepo.Job{
		ID: "job_" + randomID(), Kind: cronJobKind, Target: id,
		Priority: cronRunPriority, RuntimeMax: task.TimeoutSec,
	})
	if err != nil {
		s.writeJobStoreError(w, rid, "queue cron run", err)
		return
	}
	w.Header().Set("Location", apiPathJobs+"/"+job.ID)
	writeAPIJSON(w, http.StatusAccepted, agentapi.Envelope{
		OK: true, Data: agentapi.CronRunAccepted{JobID: job.ID}, RequestID: rid,
	})
}

// decodeCronTask reads one bounded JSON body. The path names the target, so a
// body id is only allowed to confirm it.
func decodeCronTask(w http.ResponseWriter, r *http.Request, rid string) (agentapi.CronTask, bool) {
	var in agentapi.CronTask
	if r.Body == nil {
		writeCronArgs(w, rid, "a JSON task body is required")
		return in, false
	}
	r.Body = http.MaxBytesReader(w, r.Body, fileJSONBodyMaxBytes)
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeCronArgs(w, rid, "request body is not a valid task object")
		return in, false
	}
	return in, true
}

// cronTaskFromAPI validates and maps the wire body onto the repository row.
// The expression and the typed payload are checked here, with the same rules
// the scheduler uses, so a definition the node cannot run is a 422 rather than
// a row that fails at fire time.
func cronTaskFromAPI(in agentapi.CronTask, id string) (cronrepo.Task, error) {
	params := strings.TrimSpace(string(in.Params))
	if params == "" {
		params = "{}"
	}
	var payload protocol.CronTask
	if err := json.Unmarshal([]byte(params), &payload); err != nil {
		return cronrepo.Task{}, errors.New("params must be a JSON object")
	}
	payload.Type = in.Type
	norm, err := cronpkg.NormalizeParams(payload)
	if err != nil {
		return cronrepo.Task{}, err
	}
	if _, err := cronpkg.Parse(in.Expr); err != nil {
		return cronrepo.Task{}, err
	}
	raw := "{}"
	command := strings.TrimSpace(in.Command)
	if norm.Type != string(cronpkg.TypeShell) {
		encoded, err := json.Marshal(norm)
		if err != nil {
			return cronrepo.Task{}, err
		}
		raw, command = string(encoded), ""
	} else if command == "" {
		return cronrepo.Task{}, errors.New("command is required for a shell task")
	}
	return cronrepo.Task{
		ID: id, Name: in.Name, Expr: in.Expr, Command: command,
		Type: norm.Type, Params: raw, Backend: cronrepo.Backend(in.Backend),
		Enabled: in.Enabled, Overlap: cronrepo.Overlap(in.Overlap),
		CatchUp: in.CatchUp, TimeoutSec: in.TimeoutSec, RunAs: in.RunAs,
	}, nil
}

// writeCronArgs answers the shared 422 args_invalid.
func writeCronArgs(w http.ResponseWriter, rid, msg string) {
	writeAPIError(w, http.StatusUnprocessableEntity, codeArgsInvalid, msg, rid)
}

// writeCronPreconditionRequired is the 428 of a write that named no version.
func writeCronPreconditionRequired(w http.ResponseWriter, r *http.Request, id, rid string) {
	writeAPIErrorDetails(w, http.StatusPreconditionRequired, codePreconditionRequired,
		"this write must carry If-Match or expected_version", rid,
		map[string]any{"resource": "cron:" + id, "method": r.Method})
}

// requireCronIfMatch parses the mandatory If-Match of DELETE/enable/disable.
func requireCronIfMatch(w http.ResponseWriter, r *http.Request, id, rid string) (int, bool) {
	rv, present, valid := readCronIfMatch(r, id)
	switch {
	case !present:
		writeCronPreconditionRequired(w, r, id, rid)
	case !valid:
		writeCronArgs(w, rid, `If-Match must be one strong cron ETag such as "cron:nightly:1"`)
	default:
		return rv, true
	}
	return 0, false
}

// cronPutVersion enforces the PUT precondition: If-Match or body
// expected_version, and both must name the same version when both are present.
func cronPutVersion(w http.ResponseWriter, r *http.Request, id, rid string,
	expected *int) (int, bool) {
	rv, present, valid := readCronIfMatch(r, id)
	if present && !valid {
		writeCronArgs(w, rid, `If-Match must be one strong cron ETag such as "cron:nightly:1"`)
		return 0, false
	}
	if expected == nil {
		if !present {
			writeCronPreconditionRequired(w, r, id, rid)
			return 0, false
		}
		return rv, true
	}
	if *expected <= 0 {
		writeCronArgs(w, rid, "expected_version must be a positive integer")
		return 0, false
	}
	if present && rv != *expected {
		writeCronArgs(w, rid, "If-Match and expected_version name different versions")
		return 0, false
	}
	if !present {
		return *expected, true
	}
	return rv, true
}

// readCronIfMatch reports absent, present-and-valid and present-but-invalid.
// A blank header is absent; a list, weak validator, wildcard or another
// resource's ETag is invalid, never "no precondition".
func readCronIfMatch(r *http.Request, id string) (rv int, present, valid bool) {
	values := r.Header.Values("If-Match")
	if len(values) == 0 {
		return 0, false, false
	}
	if len(values) > 1 {
		return 0, true, false
	}
	raw := strings.TrimSpace(values[0])
	if raw == "" {
		return 0, false, false
	}
	prefix := `"cron:` + id + `:`
	if !strings.HasPrefix(raw, prefix) || !strings.HasSuffix(raw, `"`) {
		return 0, true, false
	}
	rawRV := raw[len(prefix) : len(raw)-1]
	rv, err := strconv.Atoi(rawRV)
	if err != nil || rv <= 0 || strconv.Itoa(rv) != rawRV {
		return 0, true, false
	}
	return rv, true, true
}

// writeCronError maps repository failures to the API's stable codes.
func (s *APIServer) writeCronError(w http.ResponseWriter, rid string, err error) {
	switch {
	case errors.Is(err, cronrepo.ErrNotFound):
		writeAPIError(w, http.StatusNotFound, codeCronTaskNotFound,
			"no scheduled task with that id exists on this node", rid)
	case errors.Is(err, cronrepo.ErrExists):
		writeAPIError(w, http.StatusConflict, codeCronConflict,
			"a scheduled task with that id already exists", rid)
	case errors.Is(err, cronrepo.ErrVersionConflict):
		writeAPIError(w, http.StatusConflict, codeVersionConflict,
			"the task has changed since the version in this request", rid)
	case strings.Contains(err.Error(), "cronrepo: task"):
		writeCronArgs(w, rid, "the task definition is not valid")
	default:
		s.writeCronStoreError(w, rid, "cron store", err)
	}
}
