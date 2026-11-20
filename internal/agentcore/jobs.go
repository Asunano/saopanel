package agentcore

// Privileged app work: the agent is the only half that may write a unit or talk
// to systemd (the panel's unit has neither permission since M2-A2). The panel
// sends an app id; everything else — the manifest, the sha256, the unit body —
// comes from this machine.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"saopanel/internal/appstore/manifest"
	"saopanel/internal/core/rt"
	"saopanel/internal/envpaths"
	"saopanel/internal/jobs/appinstall"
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
	// stop all mutate the same unit and the same tree.
	if !a.jobs.claim(run.App, run.ID) {
		a.log.Info("app.claim", "app", run.App, "job", run.ID, "op", "refused")
		enqueue(out, jobResultFrame(run.ID, appinstall.CodeBusy,
			fmt.Errorf("another job is already running for %s", run.App)))
		return
	}
	a.log.Info("app.claim", "app", run.App, "job", run.ID, "op", "acquire")
	jobCtx, cancel := context.WithCancel(ctx)
	if !a.jobs.add(run.ID, cancel) {
		a.jobs.release(run.App, run.ID)
		cancel()
		enqueue(out, jobResultFrame(run.ID, appinstall.CodeBusy, fmt.Errorf("job %s is already running", run.ID)))
		return
	}
	rt.Go("agent.job."+run.ID, func(context.Context) {
		defer a.jobs.done(run.ID)
		defer cancel()
		res := a.runAppJob(jobCtx, out, run)
		// Release before the result goes out: the panel starts the next job as
		// soon as it sees "succeeded", and a claim still held at that moment is
		// exactly how an install right after an uninstall answered app_busy.
		a.jobs.release(run.App, run.ID)
		a.log.Info("app.claim", "app", run.App, "job", run.ID, "op", "release")
		enqueue(out, protocol.Frame{Type: protocol.TypeJobResult, ID: run.ID, JobResult: &res})
	})
}

// runAppJob is the whole body of one privileged run.
func (a *Agent) runAppJob(ctx context.Context, out chan<- protocol.Frame, run protocol.JobRun) protocol.JobResult {
	app, err := a.findApp(run.App)
	if err != nil {
		return protocol.JobResult{ID: run.ID, Code: CodeUnknownApp, Msg: err.Error()}
	}
	a.logManifest(app)
	inst, err := a.installer(run.ID)
	if err != nil {
		return protocol.JobResult{ID: run.ID, Code: appinstall.CodeUnit, Msg: err.Error()}
	}
	seq := int64(0)
	// logLine is the agent's half of the job log: every step the installer
	// reports is a line, so the panel's log viewer shows the run as it happened
	// rather than a single result at the end.
	logLine := func(level, line string) {
		seq++
		enqueue(out, protocol.Frame{Type: protocol.TypeJobLog,
			JobLog: &protocol.JobLog{ID: run.ID, Seq: seq, Level: level, Stream: "install", Line: line}})
	}
	rep := func(pct int, msg string) {
		enqueue(out, protocol.Frame{Type: protocol.TypeJobProgress,
			JobProgress: &protocol.JobProgress{ID: run.ID, Percent: pct, Message: msg}})
		logLine("info", fmt.Sprintf("%d%% %s", pct, msg))
	}
	switch JobKind(run.Kind) {
	case KindAppInstall:
		err = inst.Install(ctx, app, rep)
	case KindAppUninstall:
		err = inst.Uninstall(ctx, app, rep)
	case KindAppStart:
		err = inst.Start(ctx, app)
	case KindAppStop:
		err = inst.Stop(ctx, app)
	}
	if err != nil {
		// A cancelled run dies mid-unpack: nothing else will clear the directory,
		// because the panel has no business deleting under the agent's tree.
		if ctx.Err() != nil {
			inst.Cleanup(context.Background(), app)
		}
		code, msg := appinstall.CodeOf(err)
		logLine("error", code+": "+msg)
		return protocol.JobResult{ID: run.ID, Code: code, Msg: msg}
	}
	done := "已安装"
	if JobKind(run.Kind) == KindAppUninstall {
		done = "已卸载"
	}
	logLine("info", done)
	return protocol.JobResult{ID: run.ID, OK: true}
}

// logManifest records which file this run is acting on, and the sha256 of its
// bytes. When a plan turns out to be empty, this is the line that says whether
// the agent read the file anyone expected.
func (a *Agent) logManifest(app manifest.Manifest) {
	sum := ""
	if app.Path != "" {
		if raw, err := os.ReadFile(app.Path); err == nil {
			h := sha256.Sum256(raw)
			sum = hex.EncodeToString(h[:])
		}
	}
	a.log.Info("uninstall.manifest", "app", app.ID, "path", app.Path, "sha256", sum,
		"remove", app.Uninstall.Remove)
}

// findApp reads the root-owned manifest directory. An app the agent has no
// manifest for cannot be installed, whatever the panel says.
func (a *Agent) findApp(id string) (manifest.Manifest, error) {
	if id == "" || strings.ContainsAny(id, "/\\. ") {
		return manifest.Manifest{}, fmt.Errorf("bad app id %q", id)
	}
	list, err := manifest.LoadDir(a.appPaths.ManifestDir)
	if err != nil {
		return manifest.Manifest{}, err
	}
	for _, m := range list {
		if m.ID == id {
			return m, nil
		}
	}
	return manifest.Manifest{}, fmt.Errorf("no manifest for %q", id)
}

// installer builds the installer with the paths the deployed unit grants.
func (a *Agent) installer(jobID string) (*appinstall.Installer, error) {
	return appinstall.New(appinstall.Options{
		AppsRoot: a.appPaths.AppsRoot,
		UnitDir:  a.appPaths.UnitDir,
		Env:      appinstall.NewHost(),
		Logger:   a.log.With("job", jobID),
	})
}

func jobResultFrame(id, code string, err error) protocol.Frame {
	return protocol.Frame{Type: protocol.TypeJobResult, ID: id,
		JobResult: &protocol.JobResult{ID: id, Code: code, Msg: err.Error()}}
}

// KindAppInstall / KindAppUninstall are the wire kinds. They are strings here
// because agentcore may not import the jobs package (the panel owns the queue).
type JobKind string

const (
	KindAppInstall   JobKind = "app_install"
	KindAppUninstall JobKind = "app_uninstall"
	KindAppStart     JobKind = "app_start"
	KindAppStop      JobKind = "app_stop"
)

// CodeUnknownApp is returned when the id is not in the local manifests.
const CodeUnknownApp = "unknown_app"

func validJobKind(k string) error {
	switch JobKind(k) {
	case KindAppInstall, KindAppUninstall, KindAppStart, KindAppStop:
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
		ManifestDir: envpaths.AppManifestDir(),
		AppsRoot:    envpaths.AppsRoot(filepath.Dir(o.DataDir)),
		UnitDir:     envpaths.UnitDir(),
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
