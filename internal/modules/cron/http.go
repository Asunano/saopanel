package cron

// The HTTP surface: list, create/update, delete, toggle, run-now, history.
//
// Every route is authenticated like the rest of the panel (the router mounts it
// behind the session), and nothing here takes a path or a shell line from the
// caller: a task is an expression, a command, and a backend.

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/go-chi/chi/v5"

	cronstore "saopanel/internal/cron/store"
	"saopanel/internal/jobs"
)

type taskListResponse struct {
	Tasks []View `json:"tasks"`
	Count int    `json:"count"`
	// Backends says which backends this host can actually run, so the form can
	// grey out the one that will fail rather than letting the user find out on
	// save.
	Backends backends `json:"backends"`
}

type backends struct {
	Internal bool   `json:"internal"`
	System   bool   `json:"system"`
	Reason   string `json:"system_reason,omitempty"`
}

func (m *Module) handleList(w http.ResponseWriter, r *http.Request) {
	list, err := m.List(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal", err.Error())
		return
	}
	// System is experimental and not published in M2: report it unavailable so
	// the form greys it out instead of offering a backend whose write path is
	// unverified under NoNewPrivileges.
	why := "experimental: the crond backend is not published in M2"
	if p := m.systemProblem(); p != "" {
		why = p
	}
	writeJSON(w, http.StatusOK, taskListResponse{
		Tasks: list, Count: len(list),
		Backends: backends{Internal: true, System: false, Reason: why},
	})
}

// taskBody is the create/update payload.
//
// Enabled is a pointer for one reason: a new task defaults to enabled, and a
// plain bool cannot tell "the client said false" from "the client said nothing".
// The first version of this handler used a bool and every task created through the
// API arrived disabled, which the acceptance run caught.
type taskBody struct {
	cronstore.Task
	Enabled *bool `json:"enabled"`
}

func (m *Module) handleSave(w http.ResponseWriter, r *http.Request) {
	var body taskBody
	if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&body); err != nil {
		writeError(w, http.StatusUnprocessableEntity, "args_invalid", "bad json: "+err.Error())
		return
	}
	t := body.Task
	t.Enabled = true
	if body.Enabled != nil {
		t.Enabled = *body.Enabled
	}
	// The id in the path wins, so a rename cannot silently create a second task.
	if id := taskID(r); id != "" {
		t.ID = id
	}
	view, err := m.Save(r.Context(), t)
	if err != nil {
		writeCronError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"task": view})
}

func (m *Module) handleDelete(w http.ResponseWriter, r *http.Request) {
	if err := m.Delete(r.Context(), taskID(r)); err != nil {
		writeCronError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": taskID(r)})
}

func (m *Module) handleToggle(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Enabled bool `json:"enabled"`
	}
	_ = json.NewDecoder(io.LimitReader(r.Body, 1024)).Decode(&body)
	view, err := m.Toggle(r.Context(), taskID(r), body.Enabled)
	if err != nil {
		writeCronError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"task": view})
}

func (m *Module) handleRun(w http.ResponseWriter, r *http.Request) {
	job, err := m.RunNow(r.Context(), taskID(r))
	if err != nil {
		writeCronError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"job": job})
}

func (m *Module) handleHistory(w http.ResponseWriter, r *http.Request) {
	list, err := m.History(r.Context(), taskID(r), 50)
	if err != nil {
		writeCronError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"jobs": list, "count": len(list)})
}

// writeCronError maps the module's errors onto status codes.
func writeCronError(w http.ResponseWriter, err error) {
	var invalid *cronstore.ErrInvalid
	var unavailable *UnavailableError
	switch {
	case errors.Is(err, ErrUnsupportedBackend):
		writeError(w, http.StatusUnprocessableEntity, "unsupported_for_backend", err.Error())
	case errors.As(err, &unavailable):
		writeError(w, http.StatusConflict, CodeCronUnavailable, err.Error())
	case errors.As(err, &invalid):
		writeError(w, http.StatusUnprocessableEntity, "args_invalid", err.Error())
	case errors.Is(err, cronstore.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, jobs.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", err.Error())
	default:
		writeError(w, http.StatusInternalServerError, "internal", err.Error())
	}
}

// taskID reads the {id} wildcard.
//
// This module serves a plain http.ServeMux, so the value lives in PathValue, not
// in chi's route context. Reading it with chi.URLParam silently returned "" and
// every id-scoped endpoint acted on the empty id - the history endpoint returned
// zero rows for a task that had four successful runs.
func taskID(r *http.Request) string {
	if id := r.PathValue("id"); id != "" {
		return id
	}
	return chi.URLParam(r, "id")
}

// writeJSON and writeError mirror the transport's envelope so a client parses one
// shape for every endpoint, without this module importing the api package.
func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func writeError(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, map[string]any{
		"ok":    false,
		"error": map[string]string{"code": code, "message": msg},
	})
}
