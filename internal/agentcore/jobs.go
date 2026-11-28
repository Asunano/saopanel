package agentcore

// Privileged app work: the agent is the only half that may write a unit or talk
// to systemd (the panel's unit has neither permission since M2-A2). The panel
// sends an app id; everything else — the manifest, the sha256, the unit body —
// comes from this machine.

import (
	"context"
	"fmt"
	"sync"

	"saopanel/internal/core/rt"
	"saopanel/internal/jobs/appinstall"
	"saopanel/internal/paths"
	"saopanel/pkg/protocol"
)

// jobRegistry tracks the jobs this agent is running, so a cancel frame can stop
// one and a dropped link can stop all of them.
//
// It also holds the per-app lock: two jobs for the same app never run at once.
// Without it an uninstall that arrives just after an install stops the unit the
// install just created — the row says "succeeded" and nothing is serving.
type jobRegistry struct {
	mu    sync.Mutex
	runs  map[string]context.CancelFunc
	byApp map[string]string // app id → the job id holding it
}

func newJobRegistry() *jobRegistry {
	return &jobRegistry{runs: map[string]context.CancelFunc{}, byApp: map[string]string{}}
}

// claim takes the app for this job. A second job for the same app is refused
// with app_busy instead of queueing behind it: the caller already has a job id
// and a progress bar, and a silent queue would make the UI lie about ordering.
func (r *jobRegistry) claim(app, jobID string) bool {
	if app == "" {
		app = "-"
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if holder, busy := r.byApp[app]; busy && holder != jobID {
		return false
	}
	r.byApp[app] = jobID
	return true
}

func (r *jobRegistry) release(app, jobID string) {
	if app == "" {
		app = "-"
	}
	r.mu.Lock()
	if r.byApp[app] == jobID {
		delete(r.byApp, app)
	}
	r.mu.Unlock()
}

func (r *jobRegistry) add(id string, cancel context.CancelFunc) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, busy := r.runs[id]; busy {
		return false
	}
	r.runs[id] = cancel
	return true
}

func (r *jobRegistry) done(id string) {
	r.mu.Lock()
	delete(r.runs, id)
	r.mu.Unlock()
}

func (r *jobRegistry) cancel(id string) bool {
	r.mu.Lock()
	cancel, ok := r.runs[id]
	r.mu.Unlock()
	if ok {
		cancel()
	}
	return ok
}

func (r *jobRegistry) cancelAll() {
	r.mu.Lock()
	victims := make([]context.CancelFunc, 0, len(r.runs))
	for _, c := range r.runs {
		victims = append(victims, c)
	}
	r.mu.Unlock()
	for _, c := range victims {
		c()
	}
}

// handleJobRun starts one job and answers with progress and a result. It never
// blocks the read loop: an install takes minutes, the link must stay alive.
func (a *Agent) handleJobRun(ctx context.Context, out chan<- protocol.Frame, run protocol.JobRun) {
	if run.ID == "" {
		return
	}
	if err := validJobKind(run.Kind); err != nil {
		enqueue(out, jobResultFrame(run.ID, "", err))
		return
	}
	// One job per app at a time, whatever the verb: install, uninstall, start and
	// stop all mutate the same unit and the same tree. A cron or backup job has
	// no app and must not share that lock.
	claimed := run.App != ""
	if claimed && !a.jobs.claim(run.App, run.ID) {
		a.log.Info("app.claim", "app", run.App, "job", run.ID, "op", "refused")
		enqueue(out, jobResultFrame(run.ID, appinstall.CodeBusy,
			fmt.Errorf("another job is already running for %s", run.App)))
		return
	}
	a.log.Info("app.claim", "app", run.App, "job", run.ID, "op", "acquire")
	jobCtx, cancel := context.WithCancel(ctx)
	if !a.jobs.add(run.ID, cancel) {
		if claimed {
			a.jobs.release(run.App, run.ID)
		}
		cancel()
		enqueue(out, jobResultFrame(run.ID, appinstall.CodeBusy, fmt.Errorf("job %s is already running", run.ID)))
		return
	}
	rt.Go("agent.job."+run.ID, func(context.Context) {
		defer a.jobs.done(run.ID)
		defer cancel()
		res := a.runScopedJob(jobCtx, out, run)
		// Release before the result goes out: the panel starts the next job as
		// soon as it sees "succeeded", and a claim still held at that moment is
		// exactly how an install right after an uninstall answered app_busy.
		if claimed {
			a.jobs.release(run.App, run.ID)
			a.log.Info("app.claim", "app", run.App, "job", run.ID, "op", "release")
		}
		sendFrame(jobCtx, out, protocol.Frame{Type: protocol.TypeJobResult, ID: run.ID, JobResult: &res})
	})
}

func jobResultFrame(id, code string, err error) protocol.Frame {
	return protocol.Frame{Type: protocol.TypeJobResult, ID: id,
		JobResult: &protocol.JobResult{ID: id, Code: code, Msg: err.Error()}}
}

// The wire kinds. Every one of them runs in a scope on this node (M2-C); the
// names are strings because the panel owns the job kind list.
type JobKind string

const (
	KindAppInstall     JobKind = "app_install"
	KindAppUninstall   JobKind = "app_uninstall"
	KindAppStart       JobKind = "app_start"
	KindAppStop        JobKind = "app_stop"
	KindAppReload      JobKind = "app_reload"
	KindCronRun        JobKind = "cron_run"
	KindBackup         JobKind = "backup"
	KindScan           JobKind = "scan"
	KindProbe          JobKind = "probe"
	KindSiteBackup     JobKind = "site_backup"
	KindSiteRestore    JobKind = "site_restore"
	KindSiteClone      JobKind = "site_clone"
	KindDatabaseDump   JobKind = "database_dump"
	KindDatabaseImport JobKind = "database_import"
)

// CodeUnknownApp is returned when the id is not in the local manifests.
const CodeUnknownApp = "unknown_app"

func validJobKind(k string) error {
	switch JobKind(k) {
	case KindAppInstall, KindAppUninstall, KindAppStart, KindAppStop, KindAppReload,
		KindCronRun, KindBackup, KindScan, KindProbe,
		KindSiteBackup, KindSiteRestore, KindSiteClone,
		KindDatabaseDump, KindDatabaseImport:
		return nil
	}
	return fmt.Errorf("unknown job kind %q", k)
}

// AppPaths is the public shape of the three directories the app jobs use.
type AppPaths struct {
	ManifestDir string
	AppsRoot    string
	UnitDir     string
}

// appPaths are where the agent looks for manifests, app trees and units.
type appPaths struct {
	ManifestDir string
	AppsRoot    string
	UnitDir     string
}

// pathsFromOptions resolves the three directories, letting a test override each.
func pathsFromOptions(o Options) appPaths {
	p := appPaths{
		ManifestDir: paths.Manifests(),
		AppsRoot:    paths.Apps(),
		UnitDir:     paths.UnitDir(),
	}
	if o.AppPaths != nil {
		if o.AppPaths.ManifestDir != "" {
			p.ManifestDir = o.AppPaths.ManifestDir
		}
		if o.AppPaths.AppsRoot != "" {
			p.AppsRoot = o.AppPaths.AppsRoot
		}
		if o.AppPaths.UnitDir != "" {
			p.UnitDir = o.AppPaths.UnitDir
		}
	}
	return p
}
