package cron

// Task CRUD plus the two operations the UI needs: enable/disable and run-now.

import (
	"context"
	"fmt"
	"strings"
	"time"

	"saopanel/internal/cron"
	"saopanel/internal/cron/scheduler"
	cronstore "saopanel/internal/cron/store"
	"saopanel/internal/jobs"
	"saopanel/internal/paths"
)

// View is a task plus what the list needs to render it.
type View struct {
	cronstore.Task
	// NextRun is the next fire time as RFC3339, so the browser does not have to
	// know that the wire carries milliseconds.
	NextRun string `json:"next_run,omitempty"`
	// LastDurationMs and LastError come from the newest run, not from the row:
	// a submit is not a result. They stay zero/empty when no run exists.
	LastDurationMs int64  `json:"last_duration_ms"`
	LastError      string `json:"last_error,omitempty"`
	// CronUnavailable is set when this task uses the system backend and the host
	// cannot run it.
	CronUnavailable string `json:"cron_unavailable,omitempty"`
}

// List returns every task.
func (m *Module) List(ctx context.Context) ([]View, error) {
	tasks, err := m.deps.Store.List(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]View, 0, len(tasks))
	latest := m.latestRuns(ctx)
	for _, t := range tasks {
		v := m.view(t)
		if j, ok := latest[t.ID]; ok {
			v.LastStatus = string(j.Status)
			v.LastJobID = j.ID
			v.LastError = j.Message
			v.LastDurationMs = durationMS(j)
		}
		out = append(out, v)
	}
	return out, nil
}

func (m *Module) view(t cronstore.Task) View {
	v := View{Task: t}
	if t.NextRunAt > 0 {
		v.NextRun = time.UnixMilli(t.NextRunAt).Format(time.RFC3339)
	}
	if t.Backend == cronstore.BackendSystem {
		if why := m.systemProblem(); why != "" {
			v.CronUnavailable = CodeCronUnavailable + ": " + why
		}
	}
	return v
}

// systemProblem returns "" when crond can take the task, or the bare reason it
// cannot. Callers add the cron_unavailable prefix exactly once.
func (m *Module) systemProblem() string {
	if m.deps.System == nil {
		return "no system scheduler is wired"
	}
	if err := m.deps.System.Available(); err != nil {
		return err.Error()
	}
	return ""
}

// Save creates or updates a task. A system-backend task is refused when crond
// cannot run it: accepting it would leave a row that never fires.
func (m *Module) Save(ctx context.Context, t cronstore.Task) (View, error) {
	t, err := cronstore.Normalize(t)
	if err != nil {
		return View{}, err
	}
	if t.Type == cron.TypeLog {
		// The store validates the shape; only this layer knows where the panel
		// keeps its logs, and a delete path must be under one of those roots.
		if err := cron.CheckLogPath(t.Params.Path, cron.LogRoots(paths.Default().Log())); err != nil {
			return View{}, &cronstore.ErrInvalid{Why: err.Error()}
		}
	}
	if t.Backend == cronstore.BackendSystem {
		if !t.IsShell() {
			return View{}, &cronstore.ErrInvalid{Why: "the crond backend only supports shell tasks"}
		}
		if !systemBackendPublished {
			return View{}, &UnavailableError{Why: "the crond backend is experimental and not published in M2"}
		}
		if why := m.systemProblem(); why != "" {
			return View{}, &UnavailableError{Why: why}
		}
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(t.Expr)), "@every") {
			// crond has no spelling for "every 90 seconds"; storing the task would
			// leave a row that can never fire.
			return View{}, ErrUnsupportedBackend
		}
	}
	saved, err := m.deps.Store.Save(ctx, t)
	if err != nil {
		return View{}, err
	}
	if err := m.syncSystem(ctx); err != nil {
		return View{}, err
	}
	m.deps.Logger.Info("cron.task", "task", saved.ID, "backend", saved.Backend,
		"enabled", saved.Enabled, "next_run", saved.NextRunAt)
	return m.view(saved), nil
}

// Delete removes a task and its crontab entry.
func (m *Module) Delete(ctx context.Context, id string) error {
	if err := m.deps.Store.Delete(ctx, id); err != nil {
		return err
	}
	return m.syncSystem(ctx)
}

// Toggle enables or disables a task.
func (m *Module) Toggle(ctx context.Context, id string, enabled bool) (View, error) {
	t, err := m.deps.Store.Get(ctx, id)
	if err != nil {
		return View{}, err
	}
	t.Enabled = enabled
	return m.Save(ctx, t)
}

// RunNow submits a task immediately, whatever the clock says.
func (m *Module) RunNow(ctx context.Context, id string) (jobs.Job, error) {
	t, err := m.deps.Store.Get(ctx, id)
	if err != nil {
		return jobs.Job{}, err
	}
	spec := jobs.Spec{Kind: jobs.KindCronRun, Target: t.ID, Priority: jobs.PriorityManual,
		RuntimeMaxSec: t.TimeoutSec, RunAs: t.RunAs}
	if t.IsShell() {
		argv, err := scheduler.SplitCommand(t.Command)
		if err != nil {
			return jobs.Job{}, &cronstore.ErrInvalid{Why: err.Error()}
		}
		spec.Command = argv
	} else {
		spec.Cron = t.CronPayload(cron.LogRoots(paths.Default().Log()))
	}
	job, _, err := m.submitter().Submit(ctx, spec)
	if err != nil {
		return jobs.Job{}, err
	}
	if e := m.deps.Store.MarkRun(ctx, t.ID, cronstore.StatusSubmitted, job.ID, time.Now()); e != nil {
		m.deps.Logger.Warn("cron mark run", "task", id, "err", e)
	}
	return job, nil
}

// Runs returns recent cron runs across every task, newest first.
func (m *Module) Runs(ctx context.Context, limit int) ([]jobs.Job, error) {
	if m.deps.Jobs == nil {
		return nil, nil
	}
	list, err := m.deps.Jobs.List(ctx, 200)
	if err != nil {
		return nil, err
	}
	out := make([]jobs.Job, 0, 16)
	for _, j := range list {
		if j.Kind != jobs.KindCronRun {
			continue
		}
		out = append(out, j)
		if limit > 0 && len(out) >= limit {
			break
		}
	}
	return out, nil
}

// History returns the jobs of one task, newest first.
func (m *Module) History(ctx context.Context, id string, limit int) ([]jobs.Job, error) {
	list, err := m.Runs(ctx, 0)
	if err != nil {
		return nil, err
	}
	out := make([]jobs.Job, 0, 8)
	for _, j := range list {
		if j.Target != id {
			continue
		}
		out = append(out, j)
		if limit > 0 && len(out) >= limit {
			break
		}
	}
	return out, nil
}

// latestRuns returns the newest run per task id. The job list is newest first,
// so the first hit for a target is the one the list should show.
func (m *Module) latestRuns(ctx context.Context) map[string]jobs.Job {
	out := map[string]jobs.Job{}
	if m.deps.Jobs == nil {
		return out
	}
	list, err := m.deps.Jobs.List(ctx, 200)
	if err != nil {
		return out
	}
	for _, j := range list {
		if j.Kind != jobs.KindCronRun {
			continue
		}
		if _, ok := out[j.Target]; !ok {
			out[j.Target] = j
		}
	}
	return out
}

func durationMS(j jobs.Job) int64 {
	if j.StartedAt.IsZero() || j.FinishedAt.IsZero() {
		return 0
	}
	d := j.FinishedAt.Sub(j.StartedAt)
	if d < 0 {
		return 0
	}
	return d.Milliseconds()
}

// syncSystem rewrites the crontab entries for the system-backend tasks.
func (m *Module) syncSystem(ctx context.Context) error {
	if m.deps.System == nil {
		return nil
	}
	tasks, err := m.deps.Store.List(ctx)
	if err != nil {
		return err
	}
	system := make([]cronstore.Task, 0, 4)
	for _, t := range tasks {
		if t.Backend == cronstore.BackendSystem {
			system = append(system, t)
		}
	}
	// Sync runs even when the list is empty: that is how a task that moved from
	// system to internal stops being run by crond.
	if len(system) > 0 {
		if err := m.deps.System.Available(); err != nil {
			return fmt.Errorf("%s: %w", CodeCronUnavailable, err)
		}
	}
	return m.deps.System.Sync(system)
}
