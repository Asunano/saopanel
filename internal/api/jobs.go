package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"

	"saopanel/internal/core/audit"
	"saopanel/internal/jobs"
	"saopanel/pkg/tool"
)

// JobService is the jobs surface the transport needs. Keeping it an interface
// means the handler holds no queue logic (the boundary 05 §M1-A draws).
type JobService interface {
	Submit(ctx context.Context, spec jobs.Spec) (jobs.Job, bool, error)
	Get(ctx context.Context, id string) (jobs.Job, error)
	List(ctx context.Context, limit int) ([]jobs.Job, error)
	Cancel(ctx context.Context, id string) (jobs.Job, error)
	Retry(ctx context.Context, id string) (jobs.Job, error)
	Logs(ctx context.Context, id string, afterSeq int64, limit int) (jobs.LogPage, error)
}

type jobListResponse struct {
	Jobs  []jobs.Job `json:"jobs"`
	Count int        `json:"count"`
}

type jobCreateResponse struct {
	Job jobs.Job `json:"job"`
	// Created is false when an idempotency key matched an existing job; the
	// client should then show "already queued" rather than a second toast.
	Created bool `json:"created"`
}

const maxJobBody = 64 << 10

func (o Options) handleJobsList(w http.ResponseWriter, r *http.Request) {
	if o.Jobs == nil {
		writeError(w, http.StatusServiceUnavailable, "internal", "job runtime is not wired")
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	list, err := o.Jobs.List(r.Context(), limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, jobListResponse{Jobs: list, Count: len(list)})
}

func (o Options) handleJobsCreate(w http.ResponseWriter, r *http.Request) {
	if o.Jobs == nil {
		writeError(w, http.StatusServiceUnavailable, "internal", "job runtime is not wired")
		return
	}
	if !o.allowRisk(w, r, tool.RiskWrite) {
		return
	}
	if !o.allowAPIKeyWrite(w, r) {
		return
	}
	var spec jobs.Spec
	body := http.MaxBytesReader(w, r.Body, maxJobBody)
	if err := json.NewDecoder(body).Decode(&spec); err != nil {
		writeError(w, http.StatusUnprocessableEntity, "args_invalid", "invalid JSON body: "+err.Error())
		return
	}
	job, created, err := o.Jobs.Submit(r.Context(), spec)
	if err != nil {
		writeJobError(w, err)
		return
	}
	actor, _ := UserFrom(r.Context())
	audit.Emit(r.Context(), audit.Event{
		Event: "job.submit", Actor: actor.Username, Module: "jobs",
		Extra: map[string]any{
			"job_id": job.ID, "node_id": job.Node, "kind": string(job.Kind),
			"created": created,
		},
	})
	status := http.StatusOK
	if created {
		status = http.StatusAccepted
	}
	writeJSON(w, status, jobCreateResponse{Job: job, Created: created})
}

func (o Options) handleJobGet(w http.ResponseWriter, r *http.Request) {
	if o.Jobs == nil {
		writeError(w, http.StatusServiceUnavailable, "internal", "job runtime is not wired")
		return
	}
	job, err := o.Jobs.Get(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		writeJobError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, job)
}

// handleJobLogs serves GET /api/jobs/{id}/logs?after_seq=&limit=.
//
// Polling, not SSE: this endpoint answers "what did it print since I last
// looked", which is a query, and the front end polls it. A stream is a different
// feature and lands in M3.
func (o Options) handleJobLogs(w http.ResponseWriter, r *http.Request) {
	if o.Jobs == nil {
		writeError(w, http.StatusServiceUnavailable, "internal", "job runtime is not wired")
		return
	}
	after, _ := strconv.ParseInt(r.URL.Query().Get("after_seq"), 10, 64)
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	page, err := o.Jobs.Logs(r.Context(), chi.URLParam(r, "id"), after, limit)
	if err != nil {
		writeJobError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, page)
}

func (o Options) handleJobCancel(w http.ResponseWriter, r *http.Request) {
	if o.Jobs == nil {
		writeError(w, http.StatusServiceUnavailable, "internal", "job runtime is not wired")
		return
	}
	if !o.allowRisk(w, r, tool.RiskWrite) {
		return
	}
	if !o.allowAPIKeyWrite(w, r) {
		return
	}
	job, err := o.Jobs.Cancel(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		writeJobError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, job)
}

func (o Options) handleJobRetry(w http.ResponseWriter, r *http.Request) {
	if o.Jobs == nil {
		writeError(w, http.StatusServiceUnavailable, "internal", "job runtime is not wired")
		return
	}
	if !o.allowRisk(w, r, tool.RiskWrite) {
		return
	}
	if !o.allowAPIKeyWrite(w, r) {
		return
	}
	job, err := o.Jobs.Retry(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		writeJobError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, job)
}

func writeJobError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, jobs.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, jobs.ErrBadSpec):
		writeError(w, http.StatusUnprocessableEntity, "args_invalid", err.Error())
	case errors.Is(err, jobs.ErrNotCancelable), errors.Is(err, jobs.ErrNotRetryable):
		writeError(w, http.StatusConflict, "job_conflict", err.Error())
	default:
		writeError(w, http.StatusInternalServerError, "internal", err.Error())
	}
}

// mountJobs keeps the job routes together.
func mountJobs(r chi.Router, o Options) {
	r.Route("/jobs", func(r chi.Router) {
		r.Get("/", o.handleJobsList)
		r.Post("/", o.handleJobsCreate)
		r.Get("/{id}", o.handleJobGet)
		r.Post("/{id}/cancel", o.handleJobCancel)
		r.Post("/{id}/retry", o.handleJobRetry)
		r.Get("/{id}/logs", o.handleJobLogs)
	})
}
