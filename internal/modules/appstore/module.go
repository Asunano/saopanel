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

// progress is one app's in-flight operation, for the card that is waiting.
type progress struct {
	Percent int    `json:"percent"`
	Step    string `json:"step"`
	Op      string `json:"op"`
}

// Deps is what the module needs from the composition root.
type Deps struct {
	Installer   *appinstall.Installer
	State       *state.Store
	Jobs        *jobs.Service
	ManifestDir string
	AppsRoot    string
	UnitDir     string
	Logger      *slog.Logger
}

// Module implements registry.Module.
type Module struct {
	deps Deps
	mu   sync.Mutex
	busy map[string]progress
}

// New builds the module.
func New(d Deps) *Module {
	if d.Logger == nil {
		d.Logger = slog.Default()
	}
	return &Module{deps: d, busy: map[string]progress{}}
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
	return mux
}

// Manifests reads the built-in package directory.
func (m *Module) Manifests() ([]manifest.Manifest, error) {
	return manifest.LoadDir(m.deps.ManifestDir)
}

// View is one card: the manifest plus what is installed and what is happening.
type View struct {
	ID           string    `json:"id"`
	Name         string    `json:"name"`
	Version      string    `json:"version"`
	Build        string    `json:"build"`
	Summary      string    `json:"summary"`
	Capabilities []string  `json:"capabilities"`
	Ports        []int     `json:"ports"`
	State        string    `json:"state"`
	InstalledVer string    `json:"installed_version,omitempty"`
	Message      string    `json:"message,omitempty"`
	Progress     *progress `json:"progress,omitempty"`
}

// List joins manifests with installed state.
func (m *Module) List(ctx context.Context) ([]View, error) {
	manifests, err := m.Manifests()
	if err != nil {
		return nil, err
	}
	installed, err := m.deps.State.List(ctx)
	if err != nil {
		return nil, err
	}
	byID := map[string]state.Record{}
	for _, r := range installed {
		byID[r.ID] = r
	}
	out := make([]View, 0, len(manifests))
	for _, mf := range manifests {
		v := View{ID: mf.ID, Name: mf.Name, Version: mf.Version, Build: mf.Build,
			Summary: mf.Summary, Capabilities: mf.Capabilities, State: string(state.NotInstalled)}
		if len(mf.Services) > 0 {
			v.Ports = mf.Services[0].Ports
		}
		if rec, ok := byID[mf.ID]; ok {
			v.State = string(rec.State)
			v.InstalledVer = rec.Version + "-" + rec.Build
			v.Message = rec.Message
		}
		if job, ok := m.jobFor(ctx, mf.ID); ok {
			if p := progressOf(job); p != nil {
				v.Progress = p
			}
			// A job that ended badly left work behind; clear it now.
			m.reclaim(ctx, mf, job)
			if job.Status.Terminal() && job.Status != jobs.StatusSucceeded {
				v.State = string(state.Stopped)
				v.Message = job.Message
			}
		}
		m.mu.Lock()
		if p, ok := m.busy[mf.ID]; ok {
			cp := p
			v.Progress = &cp
		}
		m.mu.Unlock()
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

// track records progress for the poller and clears it when the op ends.
func (m *Module) track(id, op string, fn func(p appinstall.Progress) error) error {
	m.mu.Lock()
	m.busy[id] = progress{Op: op, Percent: 1, Step: "开始"}
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		delete(m.busy, id)
		m.mu.Unlock()
	}()
	return fn(func(pct int, step string) {
		m.mu.Lock()
		m.busy[id] = progress{Op: op, Percent: pct, Step: step}
		m.mu.Unlock()
	})
}

// install hands the work to the queue when there is one, and only falls back to
// running in-process when the panel has no job service (tests, and a store
// without the runtime). Either way the caller sees one app's state.
func (m *Module) install(ctx context.Context, mf manifest.Manifest) error {
	if m.deps.Jobs != nil {
		m.mu.Lock()
		if _, busy := m.busy[mf.ID]; busy {
			m.mu.Unlock()
			return appinstall.Coded(appinstall.CodeBusy, "another operation is running for "+mf.ID, nil)
		}
		m.busy[mf.ID] = progress{Op: "install", Percent: 1, Step: "排队"}
		m.mu.Unlock()
		_, _, err := m.submitJob(ctx, mf)
		if err != nil {
			m.mu.Lock()
			delete(m.busy, mf.ID)
			m.mu.Unlock()
		}
		return err
	}
	return m.installInline(ctx, mf)
}

// installInline is the no-queue path.
func (m *Module) installInline(ctx context.Context, mf manifest.Manifest) error {
	_, exists, err := m.deps.State.Get(ctx, mf.ID)
	if err != nil {
		return err
	}
	rec := state.Record{ID: mf.ID, Version: mf.Version, Build: mf.Build,
		VersionDir: mf.Dir(), State: state.Installing, Unit: unitOf(mf), Capabilities: mf.Capabilities}
	if exists {
		rec.State = state.Installing
	}
	if err := m.deps.State.Put(ctx, rec); err != nil {
		return err
	}
	err = m.track(mf.ID, "install", func(p appinstall.Progress) error {
		return m.deps.Installer.Install(ctx, mf, p)
	})
	if err != nil {
		rec.State, rec.Message = state.Stopped, err.Error()
		_ = m.deps.State.Put(ctx, rec)
		return err
	}
	rec.State, rec.Message = state.Running, ""
	return m.deps.State.Put(ctx, rec)
}

// uninstall removes the app and its row.
func (m *Module) uninstall(ctx context.Context, mf manifest.Manifest) error {
	if err := m.deps.State.SetState(ctx, mf.ID, state.Removing, ""); err != nil {
		return err
	}
	if err := m.track(mf.ID, "uninstall", func(p appinstall.Progress) error {
		return m.deps.Installer.Uninstall(ctx, mf, p)
	}); err != nil {
		_ = m.deps.State.SetState(ctx, mf.ID, state.Stopped, err.Error())
		return err
	}
	return m.deps.State.Delete(ctx, mf.ID)
}

func unitOf(m manifest.Manifest) string {
	if len(m.Services) > 0 {
		return m.Services[0].Unit
	}
	return "saopanel-" + m.ID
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
