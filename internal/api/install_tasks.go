package api

// Panel-owned installer/upgrader task history. Unlike node jobs (proxied to
// the agent), these rows are JSON/log files written by install.sh, update-runner
// and the update service under <data>/state/install-tasks. The tray polls them
// beside /api/v1/jobs so panel upgrades appear with the same task shape and
// retain their logs after the panel restarts.

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"

	"saopanel/internal/core/installtasks"
)

const (
	installTaskListDefault = 50
	installTaskListMax     = 200
	installTaskLogsDefault = 1000
	installTaskLogsMax     = 2000
)

type installTaskListResponse struct {
	Items   []installtasks.Task `json:"items"`
	Count   int                 `json:"count"`
	HasMore bool                `json:"has_more"`
}

func mountInstallTasks(r chi.Router, o Options) {
	r.With(o.requireAdminSession).Get("/install-tasks", o.handleInstallTaskList)
	r.With(o.requireAdminSession).Get("/install-tasks/{id}/logs", o.handleInstallTaskLogs)
	r.With(o.requireAdminSession).Get("/install-tasks/{id}", o.handleInstallTaskGet)
}

func (o Options) installTaskStore(w http.ResponseWriter) (*installtasks.Store, bool) {
	if o.DataDir == "" {
		writeError(w, http.StatusServiceUnavailable, "tasks_unavailable", "panel data directory is not wired")
		return nil, false
	}
	return installtasks.New(o.DataDir), true
}

func (o Options) handleInstallTaskList(w http.ResponseWriter, r *http.Request) {
	store, ok := o.installTaskStore(w)
	if !ok {
		return
	}
	limit := queryLimit(r, installTaskListDefault, installTaskListMax)
	tasks, err := store.List(limit + 1)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "tasks_read_failed", "cannot read install tasks")
		return
	}
	hasMore := len(tasks) > limit
	if hasMore {
		tasks = tasks[:limit]
	}
	if tasks == nil {
		tasks = []installtasks.Task{}
	}
	writeJSON(w, http.StatusOK, installTaskListResponse{Items: tasks, Count: len(tasks), HasMore: hasMore})
}

func (o Options) handleInstallTaskGet(w http.ResponseWriter, r *http.Request) {
	store, ok := o.installTaskStore(w)
	if !ok {
		return
	}
	id := chi.URLParam(r, "id")
	task, err := store.Get(id)
	if errors.Is(err, installtasks.ErrNotFound) {
		writeError(w, http.StatusNotFound, "task_not_found", "install task not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "tasks_read_failed", "cannot read install task")
		return
	}
	writeJSON(w, http.StatusOK, task)
}

func (o Options) handleInstallTaskLogs(w http.ResponseWriter, r *http.Request) {
	store, ok := o.installTaskStore(w)
	if !ok {
		return
	}
	id := chi.URLParam(r, "id")
	limit := queryLimit(r, installTaskLogsDefault, installTaskLogsMax)
	logs, err := store.Logs(id, limit)
	if errors.Is(err, installtasks.ErrNotFound) {
		writeError(w, http.StatusNotFound, "task_not_found", "install task not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "tasks_read_failed", "cannot read install task logs")
		return
	}
	if logs.Items == nil {
		logs.Items = []installtasks.LogLine{}
	}
	writeJSON(w, http.StatusOK, logs)
}

func queryLimit(r *http.Request, def, max int) int {
	raw := r.URL.Query().Get("limit")
	if raw == "" {
		return def
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n <= 0 {
		return def
	}
	if n > max {
		return max
	}
	return n
}
