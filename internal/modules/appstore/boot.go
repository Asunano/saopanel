package appstore

// Boot recovery for installed apps.
//
// The state table survives a restart; the processes do not. A row that says
// running while nothing listens is the bug this file fixes: start those apps
// again once the module starts.
//
// Only state == running is resumed. stopped means the operator stopped it;
// files apps (phpMyAdmin) have no process of their own; installing/removing are
// left for the job queue. The pass runs through rt.Go, because a first database
// start can outlive the supervisor's module-start budget and one broken app
// must not delay the panel.

import (
	"context"
	"strings"
	"time"

	"saopanel/internal/appstore/manifest"
	"saopanel/internal/appstore/state"
	"saopanel/internal/core/rt"
	"saopanel/internal/jobs"
)

const (
	bootTask = "appstore.start-installed"
	// The whole pass is bounded so a hung service manager cannot leave the task
	// around forever; each app gets a smaller budget below.
	bootBudget = 5 * time.Minute
)

// Start only kicks off the optional signed-index load/refresh. App recovery is
// separate and runs through the agent job queue, which exists only after
// handOverQueue; StartBoot is called there.
func (m *Module) Start(context.Context) error {
	m.startIndex()
	return nil
}

// StartBoot resumes apps recorded as running by submitting app_start jobs to
// the queue. It must be called after SetJobs, so boot recovery runs in the
// root agent process instead of the unprivileged panel process.
func (m *Module) StartBoot(context.Context) {
	if m.deps.Jobs == nil || m.deps.State == nil {
		return
	}
	rt.GoTimeout(bootTask, bootBudget, m.startRunningAppsWhenReady)
}

// startRunningAppsWhenReady closes the panel-start/agent-connect race. The
// queue exists before the agent link is online; submitting while it is down
// produces executor_unavailable rows and would leave apps permanently stopped.
func (m *Module) startRunningAppsWhenReady(ctx context.Context) {
	if ready, ok := m.deps.Jobs.(interface{ ExecutorReady() bool }); ok {
		for !ready.ExecutorReady() {
			select {
			case <-ctx.Done():
				m.deps.Logger.Warn("app.boot.agent_wait", "err", ctx.Err())
				return
			case <-time.After(200 * time.Millisecond):
			}
		}
	}
	m.startRunningApps(ctx)
}

// startRunningApps is the serial pass over the recorded running apps. Serial is
// purposeful: the services share log directories and sockets, and the direct
// backend's config tests are not free. An app that fails is logged and the next
// one still runs.
func (m *Module) startRunningApps(ctx context.Context) {
	candidates, err := m.runningApps(ctx)
	if err != nil {
		m.deps.Logger.Warn("app.boot.list", "err", err)
		return
	}
	for _, mf := range candidates {
		if ctx.Err() != nil {
			m.deps.Logger.Warn("app.boot.cancelled", "err", ctx.Err())
			return
		}
		m.startRecordedApp(ctx, mf)
	}
}

// runningApps joins the state table with the manifests it can act on. A row
// whose manifest disappeared is reported and skipped: guessing a unit or an
// executable is how a boot recovery starts the wrong thing.
func (m *Module) runningApps(ctx context.Context) ([]manifest.Manifest, error) {
	records, err := m.deps.State.List(ctx)
	if err != nil {
		return nil, err
	}
	manifests, err := m.Manifests()
	if err != nil {
		return nil, err
	}
	byID := make(map[string]manifest.Manifest, len(manifests))
	for _, mf := range manifests {
		byID[mf.ID] = mf
	}
	out := make([]manifest.Manifest, 0, len(records))
	for _, rec := range records {
		retryable := rec.State == state.Stopped && strings.Contains(rec.Message, "executor_unavailable")
		if rec.State != state.Running && !retryable {
			continue
		}
		mf, ok := byID[rec.ID]
		if !ok {
			m.deps.Logger.Warn("app.boot.manifest-missing", "app", rec.ID)
			continue
		}
		if mf.IsFiles() {
			continue
		}
		out = append(out, mf)
	}
	return out, nil
}

// startRecordedApp is idempotent because the agent's direct backend checks its
// pid/unit before spawning; a service that survived a panel restart is not
// touched. A queued job also tolerates an agent that connects a moment later:
// the job remains queued and is dispatched when the link is up.
func (m *Module) startRecordedApp(ctx context.Context, mf manifest.Manifest) {
	if m.deps.Jobs == nil {
		m.deps.Logger.Warn("app.boot.no_queue", "app", mf.ID)
		return
	}
	job, created, err := m.deps.Jobs.Submit(ctx, m.appJob(mf, jobs.KindAppStart))
	if err != nil {
		m.deps.Logger.Warn("app.boot.submit", "app", mf.ID, "err", err)
		return
	}
	m.deps.Logger.Info("app.boot.submit", "app", mf.ID, "job", job.ID, "created", created)
}
