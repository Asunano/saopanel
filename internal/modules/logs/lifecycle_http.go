package logs

// HTTP surface for log rotation. The manager owns validation and persistence;
// these handlers only translate JSON and audit the operator's intent.

import (
	"encoding/json"
	"errors"
	"net/http"

	"saopanel/internal/config"
	"saopanel/internal/core/approval"
	"saopanel/internal/core/audit"
	"saopanel/internal/loglife"
)

func (m *Module) handleLifecycleGet(w http.ResponseWriter, _ *http.Request) {
	mgr := m.lifecycle()
	if mgr == nil {
		writeLogError(w, &logErr{code: "lifecycle_unavailable", msg: "log lifecycle is not configured"})
		return
	}
	writeJSON(w, http.StatusOK, mgr.Status())
}

func (m *Module) handleLifecyclePut(w http.ResponseWriter, r *http.Request) {
	mgr := m.lifecycle()
	if mgr == nil {
		writeLogError(w, &logErr{code: "lifecycle_unavailable", msg: "log lifecycle is not configured"})
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	var in config.LogLifecycleSettings
	if err := dec.Decode(&in); err != nil {
		writeLogError(w, &logErr{code: "args_invalid", msg: "invalid lifecycle policy: " + err.Error()})
		return
	}
	if err := mgr.Update(in); err != nil {
		writeLogError(w, &logErr{code: "args_invalid", msg: err.Error()})
		return
	}
	audit.Emit(r.Context(), audit.Event{
		Actor: approval.ActorFrom(r.Context()), Event: "logs.lifecycle_update", Module: Name,
		Extra: map[string]any{"schedule": in.Schedule, "keep_files": in.KeepFiles},
	})
	writeJSON(w, http.StatusOK, mgr.Status())
}

func (m *Module) handleLifecycleRun(w http.ResponseWriter, r *http.Request) {
	mgr := m.lifecycle()
	if mgr == nil {
		writeLogError(w, &logErr{code: "lifecycle_unavailable", msg: "log lifecycle is not configured"})
		return
	}
	report, err := mgr.Run(r.Context())
	if err != nil {
		if errors.Is(err, loglife.ErrBusy) {
			writeLogError(w, &logErr{code: "args_invalid", msg: "a rotation run is already in progress"})
			return
		}
		writeLogError(w, &logErr{code: "internal", msg: err.Error()})
		return
	}
	audit.Emit(r.Context(), audit.Event{
		Actor: approval.ActorFrom(r.Context()), Event: "logs.lifecycle_run", Module: Name,
		Extra: map[string]any{"rotated": report.Rotated, "deleted": report.Deleted, "errors": report.Errors},
	})
	writeJSON(w, http.StatusOK, report)
}
