package update

// Install-task bookkeeping for the updater. The shell installer/update-runner
// owns the live task file; the panel creates the queued row and closes a row
// left queued by an updater that predates task recording.

import (
	"strings"
	"time"

	"saopanel/internal/core/installtasks"
)

// reconcileInstallTasks closes a queued task left behind by an updater that
// predates install-task recording: the new panel boots with the target version
// already installed while the old root runner never touched the queued JSON.
// A live new installer has already written running + log lines, so those rows
// are left for it to finish.
func (s *Service) reconcileInstallTasks() {
	if s.opts.DataDir == "" {
		return
	}
	store := installtasks.New(s.opts.DataDir)
	tasks, err := store.List(50)
	if err != nil {
		return
	}
	current := strings.TrimPrefix(strings.TrimSpace(s.opts.CurrentVersion), "v")
	if current == "" {
		return
	}
	now := s.opts.Now().UTC().Format(time.RFC3339)
	for _, task := range tasks {
		if task.Kind != installtasks.KindPanelUpdate || task.Status != installtasks.StatusQueued {
			continue
		}
		target := strings.TrimPrefix(strings.TrimSpace(task.Target), "v")
		from := strings.TrimPrefix(strings.TrimSpace(task.FromVersion), "v")
		if target == "" || target != current || from == current {
			continue
		}
		if logs, err := store.Logs(task.ID, 1); err != nil || len(logs.Items) > 0 {
			continue
		}
		task.Status = installtasks.StatusSucceeded
		task.Progress = 100
		task.Message = "升级完成（该次升级由旧版更新器执行，未记录详细日志）"
		code := 0
		task.ExitCode = &code
		if task.StartedAt == "" {
			task.StartedAt = task.CreatedAt
		}
		task.FinishedAt = now
		if err := store.Write(task); err != nil {
			s.opts.Logger.Warn("reconcile install task failed", "id", task.ID, "err", err)
			continue
		}
		_ = store.AppendLog(task.ID, "info", task.Message)
	}
}

// queueInstallTask records the queued row before update.request is written, so
// the tray shows a pending upgrade immediately. A failure to write the row
// never blocks the upgrade: the installer creates its own task if needed.
func (s *Service) queueInstallTask(version string) string {
	now := s.opts.Now().UTC()
	id := installtasks.NewID("update", now)
	if s.opts.DataDir == "" {
		return id
	}
	task := installtasks.Task{
		ID: id, Kind: installtasks.KindPanelUpdate, Target: version,
		FromVersion: strings.TrimSpace(s.opts.CurrentVersion), NodeID: "panel",
		Status: installtasks.StatusQueued, Progress: 0,
		Message: "已排队，等待 root 更新器执行", Trigger: "panel",
		CreatedAt: now.Format(time.RFC3339),
	}
	if err := installtasks.New(s.opts.DataDir).Write(task); err != nil {
		s.opts.Logger.Warn("queue install task failed", "err", err)
	}
	return id
}
