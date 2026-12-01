package cron

// The HTTP surface: list, create/update, delete, toggle, run-now, history.
//
// Every route is authenticated like the rest of the panel (the router mounts it
// behind the session), and nothing here takes a path or a shell line from the
// caller: a task is an expression, a command, and a backend.

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"

	"saopanel/internal/core/approval"
	cronstore "saopanel/internal/cron/store"
	"saopanel/internal/jobs"
	"saopanel/internal/paths"
)

type taskListResponse struct {
	Tasks []View `json:"tasks"`
	Count int    `json:"count"`
	// Backends says which backends this host can actually run, so the form can
	// grey out the one that will fail rather than letting the user find out on
	// save.
	Backends backends `json:"backends"`
	// Presets are the panel's own directories, shown as placeholders instead of
	// asking an operator to remember them.
	Presets presets `json:"presets"`
}

type backends struct {
	Internal bool   `json:"internal"`
	System   bool   `json:"system"`
	Reason   string `json:"system_reason,omitempty"`
}

type presets struct {
	WebRoot         string `json:"web_root"`
	Logs            string `json:"logs"`
	Backups         string `json:"backups"`
	DatabaseBackups string `json:"database_backups"`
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
		Presets: presets{
			WebRoot:         paths.Default().WWW(),
			Logs:            paths.Default().Log(),
			Backups:         paths.Default().Backups(),
			DatabaseBackups: paths.Default().DatabaseBackups(""),
		},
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
	// Confirm is the operator typing the task's name; Approval is the nonce of
	// the destructive approval bound to this exact save. Both are required when
	// run_as is root, and ignored otherwise.
	Confirm  string `json:"confirm,omitempty"`
	Approval string `json:"approval,omitempty"`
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
	// Normalize first: the gate is bound to the task that will be stored, not to
	// the half-filled body the browser sent.
	normalized, err := cronstore.Normalize(t)
	if err != nil {
		writeCronError(w, err)
		return
	}
	if normalized.RunAs == cronstore.RunAsRoot {
		if err := checkRootConfirm(normalized, body.Confirm); err != nil {
			writeCronError(w, err)
			return
		}
		if err := m.consumeRootApproval(r.Context(), body.Approval, normalized, "save"); err != nil {
			writeCronError(w, err)
			return
		}
	}
	view, err := m.Save(r.Context(), normalized)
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
		Enabled  bool   `json:"enabled"`
		Confirm  string `json:"confirm,omitempty"`
		Approval string `json:"approval,omitempty"`
	}
	_ = json.NewDecoder(io.LimitReader(r.Body, 1024)).Decode(&body)
	if body.Enabled {
		// Re-enabling a root task is a change to its schedule, so it needs the
		// same name + approval gate as saving it. Turning one off is allowed:
		// stopping a root task cannot make it run unexpectedly.
		t, err := m.deps.Store.Get(r.Context(), taskID(r))
		if err != nil {
			writeCronError(w, err)
			return
		}
		if t.RunAs == cronstore.RunAsRoot {
			if err := checkRootConfirm(t, body.Confirm); err != nil {
				writeCronError(w, err)
				return
			}
			if err := m.consumeRootApproval(r.Context(), body.Approval, t, "save"); err != nil {
				writeCronError(w, err)
				return
			}
		}
	}
	view, err := m.Toggle(r.Context(), taskID(r), body.Enabled)
	if err != nil {
		writeCronError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"task": view})
}

func (m *Module) handleRun(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Confirm  string `json:"confirm,omitempty"`
		Approval string `json:"approval,omitempty"`
	}
	_ = json.NewDecoder(io.LimitReader(r.Body, 4<<10)).Decode(&body)
	t, err := m.deps.Store.Get(r.Context(), taskID(r))
	if err != nil {
		writeCronError(w, err)
		return
	}
	if t.RunAs == cronstore.RunAsRoot {
		if err := checkRootConfirm(t, body.Confirm); err != nil {
			writeCronError(w, err)
			return
		}
		if err := m.consumeRootApproval(r.Context(), body.Approval, t, "run"); err != nil {
			writeCronError(w, err)
			return
		}
	}
	job, err := m.RunNow(r.Context(), t.ID)
	if err != nil {
		writeCronError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"job": job})
}

// handleRootApproval mints the destructive approval a root save or run needs.
//
// It is one call because the panel has one administrator: create + approve is
// the human's click, and the audit trail still records both steps plus the
// consume. What it does not do is skip the name: the operator types it here,
// and the save/run checks it again.
func (m *Module) handleRootApproval(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Action  string `json:"action,omitempty"` // save (default) or run
		Confirm string `json:"confirm,omitempty"`
		cronstore.Task
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&body); err != nil {
		writeError(w, http.StatusUnprocessableEntity, "args_invalid", "bad json: "+err.Error())
		return
	}
	action := body.Action
	if action == "" {
		action = "save"
	}
	if action != "save" && action != "run" {
		writeError(w, http.StatusUnprocessableEntity, "args_invalid", "action must be save or run")
		return
	}
	var t cronstore.Task
	if action == "run" {
		var err error
		t, err = m.deps.Store.Get(r.Context(), body.ID)
		if err != nil {
			writeCronError(w, err)
			return
		}
	} else {
		var err error
		t, err = cronstore.Normalize(body.Task)
		if err != nil {
			writeCronError(w, err)
			return
		}
	}
	if t.RunAs != cronstore.RunAsRoot {
		writeError(w, http.StatusUnprocessableEntity, "args_invalid", "this task does not run as root")
		return
	}
	if err := checkRootConfirm(t, body.Confirm); err != nil {
		writeCronError(w, err)
		return
	}
	actor := actorFrom(r.Context())
	a, err := m.mintRootApproval(r.Context(), t, action, actor)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal", err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"approval": a, "nonce": a.Nonce, "action": action,
	})
}

func (m *Module) handleHistory(w http.ResponseWriter, r *http.Request) {
	list, err := m.History(r.Context(), taskID(r), 50)
	if err != nil {
		writeCronError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"jobs": list, "count": len(list)})
}

// handleRuns lists recent runs across every task. The per-task history answers
// "what did this one do"; this answers "what has the scheduler done".
func (m *Module) handleRuns(w http.ResponseWriter, r *http.Request) {
	limit := 50
	if raw := r.URL.Query().Get("limit"); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 && n <= 200 {
			limit = n
		}
	}
	list, err := m.Runs(r.Context(), limit)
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
	case errors.Is(err, ErrRootNeedsHuman):
		writeError(w, http.StatusForbidden, "root_requires_human", err.Error())
	case isCoded(err):
		var c interface{ Code() string }
		errors.As(err, &c)
		code := c.Code()
		status := http.StatusUnprocessableEntity
		if code == "root_requires_human" {
			status = http.StatusForbidden
		}
		writeError(w, status, code, err.Error())
	case errors.Is(err, cronstore.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, jobs.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", err.Error())
	default:
		writeError(w, http.StatusInternalServerError, "internal", err.Error())
	}
}

// isCoded reports whether err carries a stable code of its own (root gate,
// approval gate). The check is structural so this package does not grow a case
// for every future coded error.
func isCoded(err error) bool {
	var c interface{ Code() string }
	return errors.As(err, &c)
}

// actorFrom is the signed-in name the API mount put in the context.
func actorFrom(ctx context.Context) string {
	if a := approval.ActorFrom(ctx); a != "" {
		return a
	}
	return "panel"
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
