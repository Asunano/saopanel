// Package supervisor keeps a broken module from taking the panel with it.
//
// Every module goroutine runs through rt.Go, which recovers the panic and
// publishes it here. Three panics from one module inside five minutes trip the
// breaker: the module is marked unhealthy, switched off at runtime, stopped,
// and one audit record is written (01 §1.6). Requests to other modules are
// untouched because the breaker is per module, not per process.
package supervisor

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"saopanel/internal/core/audit"
	"saopanel/internal/core/registry"
	"saopanel/internal/core/rt"
)

const (
	defaultThreshold = 3
	defaultWindow    = 5 * time.Minute
	stopBudget       = 5 * time.Second
	startBudget      = 30 * time.Second
)

// Options configures a Supervisor.
type Options struct {
	Logger *slog.Logger
	// Registry is where "disabled" and "unhealthy" become visible to the menu,
	// the invoker and /api/modules.
	Registry *registry.Registry
	// Threshold is the number of panics that trips the breaker (default 3).
	Threshold int
	// Window is the sliding window those panics must fall in (default 5m).
	Window time.Duration
	// Now is injectable for tests; nil means time.Now.
	Now func() time.Time
}

// Supervisor owns the panic ledger and the breaker state.
type Supervisor struct {
	log       *slog.Logger
	reg       *registry.Registry
	threshold int
	window    time.Duration
	now       func() time.Time

	mu     sync.Mutex
	panics map[string][]time.Time
	open   map[string]bool

	stopListening func()
}

// New subscribes to the runtime's panic stream.
func New(o Options) *Supervisor {
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	if o.Threshold <= 0 {
		o.Threshold = defaultThreshold
	}
	if o.Window <= 0 {
		o.Window = defaultWindow
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	s := &Supervisor{
		log:       o.Logger,
		reg:       o.Registry,
		threshold: o.Threshold,
		window:    o.Window,
		now:       o.Now,
		panics:    make(map[string][]time.Time),
		open:      make(map[string]bool),
	}
	s.stopListening = rt.OnPanic(s.record)
	return s
}

// Close stops listening for panics.
func (s *Supervisor) Close() {
	if s.stopListening != nil {
		s.stopListening()
		s.stopListening = nil
	}
}

// Go runs a module task with the module name as the first segment of the task
// name, so a panic is attributed without a second registry.
func (s *Supervisor) Go(module, task string, fn func(context.Context)) <-chan struct{} {
	return rt.Go(module+"."+task, fn)
}

// Start calls Module.Start under a recover and a deadline. A panic is recorded
// as a module fault; an ordinary error is returned to the caller.
func (s *Supervisor) Start(ctx context.Context, name string) error {
	m, ok := s.reg.Get(name)
	if !ok {
		return fmt.Errorf("supervisor: unknown module %q", name)
	}
	if s.reg.IsDisabled(name) {
		return fmt.Errorf("supervisor: module %q is disabled", name)
	}
	err := rt.Do(ctx, name+".start", startBudget, m.Start)
	if err != nil {
		s.log.Error("module start failed", "module", name, "err", err)
		s.reg.SetHealth(name, "unhealthy")
	}
	return err
}

// Reset is the manual repair path: re-enable, clear the panic ledger, start
// again. It returns an error if the module is still broken (Start fails).
func (s *Supervisor) Reset(ctx context.Context, name string) error {
	s.mu.Lock()
	delete(s.panics, name)
	delete(s.open, name)
	s.mu.Unlock()
	s.reg.EnableRuntime(name)
	return s.Start(ctx, name)
}

// Unhealthy reports whether the breaker is open for a module.
func (s *Supervisor) Unhealthy(name string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.open[name]
}

// record is the rt.OnPanic handler. It is called on the crashing goroutine, so
// tripping the breaker hands the slow work (Stop) to another task.
func (s *Supervisor) record(p rt.Panic) {
	module := moduleOf(p.Task)
	if module == "" {
		return
	}
	if _, ok := s.reg.Get(module); !ok {
		return
	}

	s.mu.Lock()
	if s.open[module] {
		s.mu.Unlock()
		return
	}
	cutoff := s.now().Add(-s.window)
	kept := filterAfter(s.panics[module], cutoff)
	kept = append(kept, s.now())
	s.panics[module] = kept
	n := len(kept)
	trip := n >= s.threshold
	if trip {
		s.open[module] = true
	}
	s.mu.Unlock()

	if !trip {
		return
	}
	s.reg.SetHealth(module, "unhealthy")
	s.reg.DisableRuntime(module)
	audit.Emit(context.Background(), audit.Event{
		Event: "module.circuit_open", Module: module,
		Extra: map[string]any{
			"panics": n, "window_sec": int(s.window / time.Second),
			"last_panic": fmt.Sprint(p.Value),
		},
	})
	s.log.Error("module circuit open", "module", module, "panics", n)
	s.stop(module)
}

// stop calls Module.Stop with a deadline. It runs off the crashing goroutine
// so a module that blocks in Stop cannot stall the panic path.
func (s *Supervisor) stop(module string) {
	m, ok := s.reg.Get(module)
	if !ok {
		return
	}
	rt.GoTimeout(module+".stop", stopBudget, func(ctx context.Context) {
		if err := m.Stop(ctx); err != nil {
			s.log.Warn("module stop failed", "module", module, "err", err)
		}
	})
}

// moduleOf turns "monitor.sample" into "monitor". Task names with no dot are
// not module tasks and are ignored.
func moduleOf(task string) string {
	if i := strings.IndexByte(task, '.'); i > 0 {
		return task[:i]
	}
	return ""
}

func filterAfter(in []time.Time, cutoff time.Time) []time.Time {
	out := in[:0]
	for _, t := range in {
		if t.After(cutoff) {
			out = append(out, t)
		}
	}
	return out
}
