package appstore

// The HTTP surface the store page polls. Install is synchronous: the request
// stays open while the artefact is fetched and unpacked, and the card's
// progress is read from the tracker on the next poll. It is not a job yet —
// that is M2-B, where a cancelled install has to survive the browser closing.

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"saopanel/internal/jobs"
	"saopanel/internal/jobs/appinstall"
	"saopanel/pkg/protocol"
)

type actionRequest struct {
	ID string `json:"id"`
}

func (m *Module) handleList(w http.ResponseWriter, r *http.Request) {
	views, err := m.List(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"apps": views})
}

func (m *Module) handleInstall(w http.ResponseWriter, r *http.Request) {
	m.mutate(w, r, "install")
}

func (m *Module) handleUninstall(w http.ResponseWriter, r *http.Request) {
	m.mutate(w, r, "uninstall")
}

func (m *Module) handleStart(w http.ResponseWriter, r *http.Request) {
	m.mutate(w, r, "start")
}

func (m *Module) handleStop(w http.ResponseWriter, r *http.Request) {
	m.mutate(w, r, "stop")
}

// handleReload re-reads the app's config in place. It goes through the queue
// like start and stop — the panel is not root on a host — so the response
// carries the list as it stands now and the caller watches the job for the
// outcome, exactly as it does after start.
func (m *Module) handleReload(w http.ResponseWriter, r *http.Request) {
	m.mutate(w, r, "reload")
}

// handleCancel stops a running install. It is the same signal a SIGINT gets:
// the child is terminated, then List() reclaims the half-finished directory.
func (m *Module) handleCancel(w http.ResponseWriter, r *http.Request) {
	var body actionRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&body); err != nil || body.ID == "" {
		writeError(w, http.StatusUnprocessableEntity, "args_invalid", "id is required")
		return
	}
	if m.deps.Jobs == nil {
		writeError(w, http.StatusConflict, "not_cancelable", "no job service")
		return
	}
	job, ok := m.jobFor(r.Context(), body.ID)
	if !ok {
		writeError(w, http.StatusNotFound, "job_not_found", "no install for "+body.ID)
		return
	}
	if _, err := m.deps.Jobs.Cancel(r.Context(), job.ID); err != nil {
		writeError(w, http.StatusConflict, "not_cancelable", err.Error())
		return
	}
	views, _ := m.List(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{"apps": views})
}

// mutate decodes {"id": "..."} and runs one operation, mapping installer codes
// onto HTTP statuses.
func (m *Module) mutate(w http.ResponseWriter, r *http.Request, op string) {
	var body actionRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&body); err != nil || body.ID == "" {
		writeError(w, http.StatusUnprocessableEntity, "args_invalid", "id is required")
		return
	}
	mf, ok, err := m.find(body.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal", err.Error())
		return
	}
	if !ok {
		writeError(w, http.StatusNotFound, "app_not_found", "no manifest for "+body.ID)
		return
	}
	ctx := r.Context()
	switch op {
	case "install":
		err = m.install(ctx, mf)
	case "uninstall":
		err = m.uninstall(ctx, mf)
	case "start":
		err = m.lifecycle(ctx, mf, jobs.KindAppStart)
	case "stop":
		err = m.lifecycle(ctx, mf, jobs.KindAppStop)
	case "reload":
		err = m.reload(ctx, mf)
	}
	if err != nil {
		writeInstallerError(w, err)
		return
	}
	out := map[string]any{"apps": mustList(ctx, m)}
	if job, ok := m.jobFor(ctx, mf.ID); ok && op == "install" {
		out["job"] = job
	}
	writeJSON(w, http.StatusOK, out)
}

// mustList is List for a response body: a read failure after a successful
// mutation must not turn a 200 into a 500.
func mustList(ctx context.Context, m *Module) []View {
	views, err := m.List(ctx)
	if err != nil {
		return []View{}
	}
	return views
}

// writeInstallerError maps a coded failure onto a status and a body the UI can
// branch on without parsing prose.
func writeInstallerError(w http.ResponseWriter, err error) {
	var ce *appinstall.Error
	if !errors.As(err, &ce) {
		writeError(w, http.StatusInternalServerError, "internal", err.Error())
		return
	}
	status := http.StatusInternalServerError
	switch ce.Code {
	case appinstall.CodeIncompatible:
		status = http.StatusConflict
	case appinstall.CodeDownload:
		status = http.StatusBadGateway
	case appinstall.CodeChecksum:
		status = http.StatusUnprocessableEntity
	case appinstall.CodeBusy:
		status = http.StatusConflict
	case appinstall.CodeNotInstalled:
		status = http.StatusNotFound
	case "app_up_to_date":
		status = http.StatusConflict
	case "app_not_found":
		status = http.StatusNotFound
	case codeNotAService:
		status = http.StatusConflict
	case protocol.CodeDockerUnavailable, protocol.CodeDockerDisabled:
		status = http.StatusServiceUnavailable
	case protocol.CodeDockerConflict:
		status = http.StatusConflict
	}
	detail := ce.Msg
	if ce.Err != nil {
		detail += ": " + ce.Err.Error()
	}
	writeError(w, status, ce.Code, detail)
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func writeError(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, map[string]any{"error": map[string]string{"code": code, "msg": msg}})
}

var _ = context.Background
