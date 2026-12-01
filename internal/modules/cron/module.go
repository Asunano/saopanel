// Package cron is the 定时任务 module: scheduled tasks, the internal scheduler,
// and the answer to "what ran, and what did it print".
//
// Two backends, and the difference matters. "internal" runs the task from the
// panel's own ticker as a job: no crond on the box, nothing to install, and the
// history is the job history. "system" hands the task to the host's crond via
// the saopanel user's crontab; that write path is not verified under the unit's
// NoNewPrivileges, so M2 does not publish it (the API reports it unavailable
// and the form greys it out). M4 decides whether it stays, and if it does the
// write moves to the agent, which runs as root.
package cron

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"sync"

	"saopanel/internal/core/approval"
	"saopanel/internal/core/registry"
	"saopanel/internal/core/rt"
	"saopanel/internal/cron/scheduler"
	cronstore "saopanel/internal/cron/store"
	"saopanel/internal/jobs"
	"saopanel/pkg/tool"
)

// Name is the module id.
const Name = "cron"

// CodeCronUnavailable is "this box cannot run tasks through crond".
const CodeCronUnavailable = "cron_unavailable"

// systemBackendPublished is the M2 hold: the crond write path has not been
// proven under the unit's NoNewPrivileges, so no request may select it.
const systemBackendPublished = false

// Deps wires the module. Jobs and Scheduler are filled in by SetJobs: the queue
// is built after the modules are, the same way the app store gets it.
type Deps struct {
	Store     *cronstore.Store
	Scheduler *scheduler.Scheduler
	Jobs      JobService
	Logger    *slog.Logger
	// System is the crond backend; nil or unavailable means the system backend
	// answers cron_unavailable instead of pretending.
	System SystemBackend
	// Approvals is the destructive gate for root tasks. Nil refuses every root
	// write instead of silently allowing one.
	Approvals Approver
}

// Approver is the part of the approval service a root task needs.
type Approver interface {
	Create(ctx context.Context, req approval.Request) (approval.Approval, error)
	Approve(ctx context.Context, id, by string) (approval.Approval, error)
	Consume(ctx context.Context, nonce, tool, argsHash string) (approval.Approval, error)
}

// JobService is the part of the queue the module uses.
type JobService interface {
	List(ctx context.Context, limit int) ([]jobs.Job, error)
	Submit(ctx context.Context, spec jobs.Spec) (jobs.Job, bool, error)
}

// SystemBackend is the host crond.
type SystemBackend interface {
	Available() error
	Sync(tasks []cronstore.Task) error
}

// Module implements registry.Module.
type Module struct {
	deps Deps
	mu   sync.Mutex
	// ctx is the run context, kept because the scheduler is built after Start:
	// the queue it needs is created after the modules are. Without this the
	// module started "successfully" with no scheduler and nothing ever fired -
	// which is exactly what the first acceptance run showed.
	ctx context.Context
}

// New builds the module.
func New(d Deps) *Module {
	if d.Logger == nil {
		d.Logger = slog.Default()
	}
	return &Module{deps: d}
}

// SetJobs attaches the queue, and builds the scheduler that needs it.
func (m *Module) SetJobs(j JobService) {
	m.mu.Lock()
	m.deps.Jobs = j
	if m.deps.Store != nil {
		m.deps.Scheduler = scheduler.New(m.deps.Store, j, m.deps.Logger, nil)
	}
	ctx := m.ctx
	m.mu.Unlock()
	if ctx != nil && m.deps.Scheduler != nil {
		m.deps.Logger.Info("cron.scheduler", "tick_every", scheduler.TickEvery.String())
		sched := m.deps.Scheduler
		// @reboot first, then the clock: a task that wanted "on boot" should not
		// wait a tick for it.
		rt.Go("cron.reboot", func(ctx context.Context) { sched.RunReboot(ctx) })
		rt.Go("cron.scheduler", func(ctx context.Context) { sched.Run(ctx) })
	}
}

func (m *Module) Name() string { return Name }

func (m *Module) Meta() registry.Meta {
	return registry.Meta{Title: "计划任务", Icon: "clock", Order: 100, Group: "运维"}
}

func (m *Module) Depends() []string { return nil }

func (m *Module) Register(*registry.Registry) error { return nil }

// Start runs the internal scheduler. A deployment with no tasks still pays one
// goroutine and one query every five seconds, which is cheaper than the code that
// would be needed to notice there is nothing to do.
func (m *Module) Start(ctx context.Context) error {
	m.mu.Lock()
	m.ctx = ctx
	ready := m.deps.Scheduler
	m.mu.Unlock()
	if ready == nil {
		// The queue is not built yet; SetJobs starts the scheduler when it is.
		return nil
	}
	m.deps.Logger.Info("cron.scheduler", "tick_every", scheduler.TickEvery.String())
	rt.Go("cron.scheduler", func(ctx context.Context) { ready.Run(ctx) })
	return nil
}

func (m *Module) Stop(context.Context) error { return nil }

func (m *Module) Routes() []registry.Route {
	return []registry.Route{{Path: "/cron", Title: "计划任务", Kind: registry.RouteBuiltin, Component: "cron"}}
}

// HTTP serves the module's endpoints. The registry mounts them under
// /api/cron/ and leaves the shape to this file.
func (m *Module) HTTP() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /tasks", m.handleList)
	mux.HandleFunc("POST /tasks", m.handleSave)
	mux.HandleFunc("POST /tasks/root-approval", m.handleRootApproval)
	mux.HandleFunc("PUT /tasks/{id}", m.handleSave)
	mux.HandleFunc("DELETE /tasks/{id}", m.handleDelete)
	mux.HandleFunc("POST /tasks/{id}/enable", m.handleToggle)
	mux.HandleFunc("POST /tasks/{id}/run", m.handleRun)
	mux.HandleFunc("GET /tasks/{id}/history", m.handleHistory)
	mux.HandleFunc("GET /runs", m.handleRuns)
	return mux
}

// Resources declares nothing it writes outside the panel's own database.
func (m *Module) Resources() tool.Resources { return tool.Resources{} }

// UnavailableError is "this host cannot run that backend". The HTTP layer maps
// it to cron_unavailable, not args_invalid: the task was well-formed, the host
// is the problem.
type UnavailableError struct{ Why string }

func (e *UnavailableError) Error() string { return CodeCronUnavailable + ": " + e.Why }

// ErrUnavailable is the sentinel callers can test for; the reason travels in
// UnavailableError.
var ErrUnavailable = errors.New("this backend is not available on this host")

// ErrUnsupportedBackend is "this expression has no meaning on that backend", which
// is a different answer from "your cron syntax is wrong".
var ErrUnsupportedBackend = errors.New("unsupported_for_backend: crond cannot express @every")

// submitter is the queue, or nil when the module was wired without one.
func (m *Module) submitter() JobService { return m.deps.Jobs }
