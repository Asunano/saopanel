package appstore

// Install as a job.
//
// The panel does not install in its own process: an install writes files and
// talks to systemd, and it must be cancellable, which means it has to be a
// child. jobs.Service already gives us the queue, the single instance per
// idempotency key, the persisted progress and the cancel path — so the module
// only submits, and reconciles afterwards.
//
// Reconciliation is lazy on purpose: List() is the only place that notices a
// finished job, and it does the cleanup the killed child could not do. No
// goroutine, no timer, no state that outlives a poll.

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"

	"saopanel/internal/appstore/manifest"
	"saopanel/internal/appstore/state"
	"saopanel/internal/jobs"
)

// isolationAgent is what the queue records for a run the agent executed.
const isolationAgent = "agent"

// jobSpec builds the submission for one app. The idempotency key is what makes
// "one install per app at a time" true across restarts and double clicks.
func (m *Module) jobSpec(mf manifest.Manifest) jobs.Spec { return m.appJob(mf, jobs.KindAppInstall) }

// appJob builds a submission for one verb. The idempotency key is per verb, so a
// stop cannot be deduplicated against an install.
func (m *Module) appJob(mf manifest.Manifest, kind jobs.Kind) jobs.Spec {
	return jobs.Spec{
		Kind:           kind,
		Target:         mf.ID,
		Priority:       jobs.PriorityManual,
		RuntimeMaxSec:  900,
		IdempotencyKey: string(kind) + ":" + mf.ID,
		AppsRoot:       m.deps.AppsRoot,
		UnitDir:        m.deps.UnitDir,
		ManifestDir:    m.manifestDir(),
	}
}

// submitJob asks the queue to install. The second return value is true when an
// identical install was already queued or running, which is not an error: the
// UI just shows the job it already has.
func (m *Module) submitJob(ctx context.Context, mf manifest.Manifest) (jobs.Job, bool, error) {
	job, created, err := m.deps.Jobs.Submit(ctx, m.jobSpec(mf))
	if err != nil {
		return jobs.Job{}, false, err
	}
	m.deps.Logger.Info("app.submit", "app", mf.ID, "job", job.ID, "created", created)
	if !created {
		// An identical job is still queued or running: the UI shows the one it
		// already has, and nothing new is recorded.
		return job, true, nil
	}
	rec := state.Record{ID: mf.ID, Version: mf.Version, Build: mf.Build, VersionDir: mf.Dir(),
		State: state.Installing, Unit: unitOf(mf), Capabilities: mf.Capabilities}
	if err := m.deps.State.Put(ctx, rec); err != nil {
		m.deps.Logger.Error("app.state", "app", mf.ID, "state", string(rec.State), "err", err)
		return job, false, err
	}
	m.deps.Logger.Info("app.state", "app", mf.ID, "state", string(rec.State), "job", job.ID)
	return job, false, nil
}

// jobFor returns the newest job of any app kind for one app, if any.
//
// Only the newest one is allowed to move the state row: a late report from an
// older attempt must not overwrite what the current one is doing.
func (m *Module) jobFor(ctx context.Context, id string) (jobs.Job, bool) {
	if m.deps.Jobs == nil {
		return jobs.Job{}, false
	}
	list, err := m.deps.Jobs.List(ctx, 100)
	if err != nil {
		return jobs.Job{}, false
	}
	var best jobs.Job
	found := false
	for _, j := range list {
		if !appKind(j.Kind) || j.Target != id {
			continue
		}
		if !found || j.CreatedAt.After(best.CreatedAt) {
			best, found = j, true
		}
	}
	return best, found
}

// reclaim is the reconciliation. A job that ended without success leaves a
// half-unpacked directory and a unit in failed state, and the killed child
// cannot clear either; a job that ended well still has to move the state row
// (uninstall → gone, start → running, stop → stopped). Whoever polls next does
// it, once.
func (m *Module) reclaim(ctx context.Context, mf manifest.Manifest, job jobs.Job) {
	if !job.Status.Terminal() {
		return
	}
	if job.Status == jobs.StatusSucceeded {
		m.settle(ctx, mf, job)
		return
	}
	if mf.IsDocker() && (job.Kind == jobs.KindAppInstall || job.Kind == jobs.KindAppUninstall) {
		m.reclaimDocker(ctx, mf, job)
		return
	}
	// Only a failed install/uninstall leaves an unpacked tree or a half-written
	// unit for the panel to clean. A failed start/stop/reload must never call
	// Cleanup: Cleanup deletes the version tree, which is exactly the installed
	// payload that a failed "start" is trying to run.
	//
	// Only a local (degraded) run is cleaned here: an agent-routed job is
	// cleaned by the agent, in its own process, before it reports. Doing it here
	// as well would mean two processes deleting the same tree.
	if job.Isolation != isolationAgent && m.deps.Installer != nil &&
		(job.Kind == jobs.KindAppInstall || job.Kind == jobs.KindAppUninstall) {
		m.deps.Installer.Cleanup(ctx, mf)
	}
	msg := job.Message
	if job.Status == jobs.StatusCanceled {
		msg = "已取消"
	}
	// A cancelled install is not always "stopped": cancelling a first install
	// leaves nothing installed (the row goes away), cancelling a reinstall leaves
	// the previous version running. The filesystem decides, not the job.
	if job.Kind == jobs.KindAppInstall || job.Kind == jobs.KindAppUninstall {
		if !m.hasVersion(mf) {
			_ = m.deps.State.Delete(ctx, mf.ID)
			return
		}
		if job.Kind == jobs.KindAppInstall && m.serving(mf) {
			m.restoreDiskVersion(ctx, mf, msg)
			_ = m.deps.State.SetState(ctx, mf.ID, state.Running, msg)
			return
		}
	}
	_ = m.deps.State.SetState(ctx, mf.ID, state.Stopped, msg)
}

func (m *Module) reclaimDocker(ctx context.Context, mf manifest.Manifest, job jobs.Job) {
	status, statusErr, ok := m.liveContainer(ctx, mf)
	if !ok {
		_ = m.deps.State.SetState(ctx, mf.ID, state.Stopped, job.Message)
		return
	}
	if statusErr != nil && containerMissing(statusErr) {
		_ = m.deps.State.Delete(ctx, mf.ID)
		return
	}
	if statusErr != nil {
		_ = m.deps.State.SetState(ctx, mf.ID, state.Stopped,
			"container state unknown: "+statusErr.Error())
		return
	}
	if containerIsRunning(status) {
		_ = m.deps.State.SetState(ctx, mf.ID, state.Running, job.Message)
		return
	}
	_ = m.deps.State.Delete(ctx, mf.ID)
}

// appKind reports whether a job touches an app's unit or tree.
func appKind(k jobs.Kind) bool {
	switch k {
	case jobs.KindAppInstall, jobs.KindAppUninstall, jobs.KindAppStart, jobs.KindAppStop, jobs.KindAppReload:
		return true
	}
	return false
}

// settle moves the state row after a successful job.
func (m *Module) settle(ctx context.Context, mf manifest.Manifest, job jobs.Job) {
	if mf.IsFiles() && (job.Kind == jobs.KindAppInstall || job.Kind == jobs.KindAppUninstall) {
		m.reloadFilesWebServers(ctx, job)
	}
	switch job.Kind {
	case jobs.KindAppInstall:
		// The agent runs the install in its own process and never touches the
		// panel's state table, so the row has to be closed here: without this the
		// card stayed on "installing" (or on whatever the last operation left)
		// even though the unit was up and healthy.
		alive := m.markRunningIfAlive(ctx, mf)
		m.recordInstalledVersion(ctx, mf, alive)
		if !alive {
			return
		}
	case jobs.KindAppUninstall:
		// The job proves its work (unit and tree gone) before it reports success,
		// but the row is only removed here if that is still true now: a file that
		// came back between the job and this read is not "uninstalled".
		if m.gone(mf) {
			_ = m.deps.State.Delete(ctx, mf.ID)
			return
		}
		_ = m.deps.State.SetState(ctx, mf.ID, state.Stopped, "uninstall_incomplete")
	case jobs.KindAppStart:
		if !m.markRunningIfAlive(ctx, mf) {
			return
		}
		_ = m.deps.State.SetState(ctx, mf.ID, state.Running, "")
	case jobs.KindAppStop:
		_ = m.deps.State.SetState(ctx, mf.ID, state.Stopped, "")
	}
}

// markRunningIfAlive is the post-job check: a successful start command is not
// proof that the process stayed up. If the process is gone, the row must say
// stopped, not running. A nil installer is a unit-test/module-list case without
// a lifecycle backend; leave the successful job's claim alone there.
func (m *Module) markRunningIfAlive(ctx context.Context, mf manifest.Manifest) bool {
	if mf.IsDocker() {
		status, statusErr, ok := m.liveContainer(ctx, mf)
		if !ok {
			return true
		}
		if statusErr != nil {
			if containerMissing(statusErr) {
				_ = m.deps.State.SetState(ctx, mf.ID, state.Stopped,
					"managed container is missing")
				return false
			}
			_ = m.deps.State.SetState(ctx, mf.ID, state.Stopped,
				"container_check_failed: "+statusErr.Error())
			return false
		}
		if !containerIsRunning(status) {
			_ = m.deps.State.SetState(ctx, mf.ID, state.Stopped,
				"container is not running after install")
			return false
		}
		return true
	}
	if m.deps.Installer == nil || mf.IsFiles() || m.deps.State == nil {
		return true
	}
	running, err := m.deps.Installer.Running(ctx, mf)
	if err != nil {
		_ = m.deps.State.SetState(ctx, mf.ID, state.Stopped,
			"process_check_failed: "+err.Error())
		return false
	}
	if !running {
		_ = m.deps.State.SetState(ctx, mf.ID, state.Stopped,
			"process is not running after start")
		return false
	}
	return true
}

// project derives the state from what is on disk: nothing means not_installed,
// a current that resolves to a runnable tree means running, anything else is
// stopped. It returns false when there is nothing installed any more.
func (m *Module) project(mf manifest.Manifest) (state.State, bool) {
	if !m.hasVersion(mf) {
		return state.NotInstalled, false
	}
	if m.serving(mf) {
		return state.Running, true
	}
	return state.Stopped, true
}

// hasVersion reports whether this app still has an installed payload on disk.
// A service is installed when a version tree carries its executable; a files
// app has no executable, so its current symlink is the installed payload.
func (m *Module) hasVersion(mf manifest.Manifest) bool {
	if mf.IsFiles() {
		return m.serving(mf)
	}
	if mf.IsDocker() {
		if m.deps.State == nil {
			return false
		}
		rec, ok, err := m.deps.State.Get(context.Background(), mf.ID)
		return err == nil && ok && rec.State != state.NotInstalled && rec.State != state.Removing
	}
	entries, err := os.ReadDir(filepath.Join(m.deps.AppsRoot, mf.ID))
	if err != nil {
		return false
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		if m.payloadPresent(mf, filepath.Join(m.deps.AppsRoot, mf.ID, e.Name())) {
			return true
		}
	}
	return false
}

// serving reports whether current resolves to a tree that can run.
func (m *Module) serving(mf manifest.Manifest) bool {
	if mf.IsDocker() {
		if m.deps.State == nil {
			return false
		}
		rec, ok, err := m.deps.State.Get(context.Background(), mf.ID)
		return err == nil && ok && rec.State == state.Running
	}
	target, err := os.Readlink(filepath.Join(m.deps.AppsRoot, mf.ID, "current"))
	if err != nil {
		return false
	}
	if !filepath.IsAbs(target) {
		target = filepath.Join(m.deps.AppsRoot, mf.ID, target)
	}
	return m.payloadPresent(mf, target)
}

// payloadPresent is what "installed" means on disk: a service has the executable
// its manifest names, while a files app has a payload directory (it has no
// executable of its own).
func (m *Module) payloadPresent(mf manifest.Manifest, dir string) bool {
	if mf.IsFiles() {
		fi, err := os.Stat(dir)
		return err == nil && fi.IsDir()
	}
	exe := strings.TrimSpace(mf.Runtime.Executable)
	if exe == "" {
		return false
	}
	fi, err := os.Stat(filepath.Join(dir, exe))
	return err == nil && !fi.IsDir()
}

// gone reports whether the unit and the version tree are really absent.
func (m *Module) gone(mf manifest.Manifest) bool {
	if _, err := os.Stat(filepath.Join(m.deps.UnitDir, unitOf(mf)+".service")); err == nil {
		return false
	}
	if _, err := os.Stat(filepath.Join(m.deps.AppsRoot, mf.ID, mf.Dir())); err == nil {
		return false
	}
	return true
}

// progressOf renders the job's own progress into the card's field.
func progressOf(job jobs.Job) *progress {
	if job.Status.Terminal() {
		return nil
	}
	return &progress{Percent: job.Progress, Step: job.Message, Op: "install"}
}

var _ = time.Second
