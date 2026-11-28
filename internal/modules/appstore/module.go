// Package appstore is the 应用商店 module (M2-A: local manifests, one app).
//
// It lists what the panel ships with, installs a tarball through the installer,
// and reports state. It never runs a package manager and never touches a distro
// config: the artefact is self-contained and the unit is the panel's own.
package appstore

import (
	"context"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"saopanel/internal/appstore/manifest"
	"saopanel/internal/appstore/state"
	"saopanel/internal/core/registry"
	"saopanel/internal/jobs"
	"saopanel/internal/jobs/appinstall"
	"saopanel/pkg/tool"
)

// Name is the module id.
const Name = "appstore"

// codeNotAService is a lifecycle command aimed at a files app: the files are
// served by another app, so there is no process of its own to start, stop or
// reload. It is a refusal of the request, not a server failure.
const codeNotAService = "not_a_service"

// progress is one app's in-flight operation, for the card that is waiting.
type progress struct {
	Percent int    `json:"percent"`
	Step    string `json:"step"`
	Op      string `json:"op"`
}

// Deps is what the module needs from the composition root.
type Deps struct {
	Installer   *appinstall.Installer
	State       Store
	Jobs        Queue
	ManifestDir string
	AppsRoot    string
	UnitDir     string
	// HostCapabilities reports what the machine provides by itself, so an app can
	// be installed on a host that runs nginx/PHP/MySQL from its own packages.
	// Nil means "managed apps only", which is what tests want.
	HostCapabilities func() []string
	Logger           *slog.Logger
}

// Queue is the part of the job service this module uses.
//
// It is an interface for one reason: the store's own logic - "a new job records
// the state, a duplicate does not" - has to be testable without a queue, and the
// last time it was not, the flag it depended on was read backwards and no state
// row was ever written.
type Queue interface {
	Submit(ctx context.Context, spec jobs.Spec) (jobs.Job, bool, error)
	List(ctx context.Context, limit int) ([]jobs.Job, error)
	Cancel(ctx context.Context, id string) (jobs.Job, error)
}

// Store is the part of the state table the module uses, as an interface for the
// same reason Queue is: the transition rules are the thing worth testing.
type Store interface {
	Put(ctx context.Context, r state.Record) error
	SetState(ctx context.Context, id string, st state.State, message string) error
	Delete(ctx context.Context, id string) error
	List(ctx context.Context) ([]state.Record, error)
	Get(ctx context.Context, id string) (state.Record, bool, error)
}

// Module implements registry.Module.
type Module struct {
	deps Deps
	mu   sync.Mutex // guards deps.Jobs, which is handed over after construction
}

// New builds the module.
func New(d Deps) *Module {
	if d.Logger == nil {
		d.Logger = slog.Default()
	}
	return &Module{deps: d}
}

// SetJobs attaches the queue after it exists: the job service is built after the
// modules (it needs the registry for its own tool), so the store is handed over
// late rather than the lifecycle being reordered for one module.
func (m *Module) SetJobs(svc *jobs.Service) {
	m.mu.Lock()
	m.deps.Jobs = svc
	m.mu.Unlock()
}

func (*Module) Name() string { return Name }

func (*Module) Meta() registry.Meta {
	return registry.Meta{Title: "应用商店", Icon: "apps", Order: 20, Group: "站点"}
}

func (*Module) Depends() []string { return nil }

func (*Module) Register(*registry.Registry) error { return nil }
func (*Module) Start(context.Context) error       { return nil }
func (*Module) Stop(context.Context) error        { return nil }

func (*Module) Routes() []registry.Route {
	return []registry.Route{{Path: "/appstore", Title: "应用商店", Kind: registry.RouteBuiltin, Component: "appstore"}}
}

// Resources declares nothing: the installer writes under the panel's own apps
// directory and the unit directory, which policy already treats as managed.
func (*Module) Resources() tool.Resources { return tool.Resources{} }

// HTTP serves the store endpoints the SPA polls.
func (m *Module) HTTP() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /apps", m.handleList)
	mux.HandleFunc("POST /install", m.handleInstall)
	mux.HandleFunc("POST /uninstall", m.handleUninstall)
	mux.HandleFunc("POST /start", m.handleStart)
	mux.HandleFunc("POST /stop", m.handleStop)
	mux.HandleFunc("POST /reload", m.handleReload)
	mux.HandleFunc("POST /cancel", m.handleCancel)
	return mux
}

// Manifests reads the built-in package directory.
func (m *Module) Manifests() ([]manifest.Manifest, error) {
	return manifest.LoadDir(m.deps.ManifestDir)
}

// View is one card: the manifest plus what is installed and what is happening.
type View struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Version      string   `json:"version"`
	Build        string   `json:"build"`
	Summary      string   `json:"summary"`
	Capabilities []string `json:"capabilities"`
	// Kind and Requires are what the install dialog needs: a files app has no
	// start/stop, and the requirements say what has to exist first.
	Kind         string    `json:"kind"`
	Requires     []string  `json:"requires"`
	Ports        []int     `json:"ports"`
	State        string    `json:"state"`
	InstalledVer string    `json:"installed_version,omitempty"`
	Message      string    `json:"message,omitempty"`
	Progress     *progress `json:"progress,omitempty"`
}

// settleView folds one app's job into its card.
//
// reclaim is what moves the state row (install → running, uninstall → gone, a
// failed job → stopped), and the card was built from that row before it ran. So
// the row is read back here: without this the poll that arrives right after a
// successful install still says "installing" for one more round — exactly what a
// user sees when they click install and refresh once, and what the clean-machine
// acceptance tripped over when it polled exactly once.
func (m *Module) settleView(ctx context.Context, v *View, mf manifest.Manifest, job jobs.Job) {
	if p := progressOf(job); p != nil {
		v.Progress = p
	}
	m.reclaim(ctx, mf, job)
	if !job.Status.Terminal() {
		return
	}
	if m.deps.State != nil {
		if rec, found, err := m.deps.State.Get(ctx, mf.ID); err == nil && found {
			v.State = string(rec.State)
			v.InstalledVer = rec.Version + "-" + rec.Build
			v.Message = rec.Message
		} else if err == nil {
			v.State, v.InstalledVer, v.Message = string(state.NotInstalled), "", ""
		}
	}
	if job.Status != jobs.StatusSucceeded {
		m.applyJobState(v, mf, job)
	}
}

// applyJobState renders a job that did not succeed into the card: the state comes
// from the filesystem, the message from the job.
func (m *Module) applyJobState(v *View, mf manifest.Manifest, job jobs.Job) {
	// A cancelled install is not automatically "stopped": cancelling a first
	// install leaves nothing (not_installed), cancelling a reinstall leaves the
	// previous version serving (running).
	if job.Kind == jobs.KindAppInstall || job.Kind == jobs.KindAppUninstall {
		st, installed := m.project(mf)
		v.State = string(st)
		if !installed {
			v.InstalledVer = ""
		}
	} else {
		v.State = string(state.Stopped)
	}
	v.Message = job.Message
}

// List joins manifests with installed state.
func (m *Module) List(ctx context.Context) ([]View, error) {
	manifests, err := m.Manifests()
	if err != nil {
		return nil, err
	}
	// A module built with zero Deps (`saopanel module list`, the mount test)
	// has no state table; it still lists what is packaged, with everything
	// reported as not installed, instead of dereferencing a nil interface.
	var installed []state.Record
	if m.deps.State != nil {
		installed, err = m.deps.State.List(ctx)
		if err != nil {
			return nil, err
		}
	}
	byID := map[string]state.Record{}
	for _, r := range installed {
		byID[r.ID] = r
	}
	out := make([]View, 0, len(manifests))
	for _, mf := range manifests {
		v := View{ID: mf.ID, Name: mf.Name, Version: mf.Version, Build: mf.Build,
			Summary: mf.Summary, Capabilities: mf.Capabilities, Requires: mf.Requires,
			Ports: mf.Ports, State: string(state.NotInstalled)}
		if mf.IsFiles() {
			v.Kind = manifest.KindFiles
		}
		if len(v.Ports) == 0 && len(mf.Services) > 0 {
			v.Ports = mf.Services[0].Ports
		}
		if rec, ok := byID[mf.ID]; ok {
			v.State = string(rec.State)
			v.InstalledVer = rec.Version + "-" + rec.Build
			v.Message = rec.Message
		}
		if job, ok := m.jobFor(ctx, mf.ID); ok {
			m.settleView(ctx, &v, mf, job)
		}
		out = append(out, v)
	}
	return out, nil
}

// find returns the manifest for one id.
func (m *Module) find(id string) (manifest.Manifest, bool, error) {
	list, err := m.Manifests()
	if err != nil {
		return manifest.Manifest{}, false, err
	}
	for _, mf := range list {
		if mf.ID == id {
			return mf, true, nil
		}
	}
	return manifest.Manifest{}, false, nil
}

// install only ever submits. The panel has no permission to install anything
// (no write access to /etc/systemd/system, no systemctl), so when there is no
// queue to submit to the honest answer is executor_unavailable — not a local
// attempt that would fail halfway through.
func (m *Module) install(ctx context.Context, mf manifest.Manifest) error {
	if m.deps.Jobs == nil {
		return appinstall.Coded("executor_unavailable", "this panel has no job queue", nil)
	}
	// An app whose requirements nothing provides is refused here: the install
	// would unpack bytes that nothing serves, and the operator would be looking at
	// a page that cannot work.
	if err := m.checkRequires(ctx, mf); err != nil {
		return err
	}
	// No in-process busy flag: a second click must show the job that is already
	// running (the queue deduplicates on the key and returns it), and the agent
	// refuses a concurrent job for the same app itself. A map here would need a
	// clearer for every terminal transition, and forgetting one - which is
	// exactly what happened - makes every later install answer app_busy.
	_, _, err := m.submitJob(ctx, mf)
	return err
}

// uninstall removes the app and its row. Like install it is a job: the panel
// cannot stop a unit or delete under /var/lib/saopanel/apps on its own.
func (m *Module) uninstall(ctx context.Context, mf manifest.Manifest) error {
	if m.deps.Jobs == nil {
		return appinstall.Coded("executor_unavailable", "this panel has no job queue", nil)
	}
	if err := m.deps.State.SetState(ctx, mf.ID, state.Removing, ""); err != nil {
		return err
	}
	job, _, err := m.deps.Jobs.Submit(ctx, m.appJob(mf, jobs.KindAppUninstall))
	if err != nil {
		_ = m.deps.State.SetState(ctx, mf.ID, state.Stopped, err.Error())
		return err
	}
	_ = job
	return nil
}

func unitOf(m manifest.Manifest) string {
	if len(m.Services) > 0 {
		return m.Services[0].Unit
	}
	return "saopanel-" + m.ID
}

// lifecycle submits a start or a stop through the queue.
func (m *Module) lifecycle(ctx context.Context, mf manifest.Manifest, kind jobs.Kind) error {
	// A files app has no process of its own; the server that serves it belongs to
	// another app and is started from that app's card.
	if mf.IsFiles() {
		return appinstall.Coded(codeNotAService, "kind files has no service to start or stop", nil)
	}
	if m.deps.Jobs == nil {
		return appinstall.Coded("executor_unavailable", "this panel has no job queue", nil)
	}
	_, _, err := m.deps.Jobs.Submit(ctx, m.appJob(mf, kind))
	return err
}

// reload asks the app's own service manager to re-read its configuration.
//
// It is a job, not a call in this process, for the same reason start and stop
// are: on a host the panel runs as its own account and only the agent may ask
// systemd for anything. Doing it here would look correct in the container (where
// the panel is root) and fail on every real installation.
func (m *Module) reload(ctx context.Context, mf manifest.Manifest) error {
	// A files app is served by another app, so there is no service of its own.
	if mf.IsFiles() {
		return appinstall.Coded(codeNotAService, "kind files has no service to reload", nil)
	}
	if m.deps.Jobs == nil {
		return appinstall.Coded("executor_unavailable", "this panel has no job queue", nil)
	}
	_, _, err := m.deps.Jobs.Submit(ctx, m.appJob(mf, jobs.KindAppReload))
	return err
}

// stateOf reports the stored state, or not_installed.
func (m *Module) stateOf(ctx context.Context, id string) (state.Record, bool) {
	rec, ok, err := m.deps.State.Get(ctx, id)
	if err != nil {
		return state.Record{ID: id, State: state.NotInstalled}, false
	}
	if !ok {
		return state.Record{ID: id, State: state.NotInstalled}, false
	}
	return rec, true
}

// startedAt is used by tests to keep the import list honest.
var _ = time.Now
