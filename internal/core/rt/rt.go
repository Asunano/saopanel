// Package rt owns every goroutine the panel starts.
//
// A bare `go func()` is a process killer: one panic in it takes down the whole
// panel because there is no caller left to recover. rt.Go wraps the goroutine
// with a recover, a task name and counters, and rt.GoTimeout adds a deadline
// (01 §1.6). lint-arch rule 11 rejects `go` statements anywhere under
// internal/ except this package, so the wrapper is not optional by convention.
//
// The timeout cannot force a function that ignores its context to stop; it
// cancels the context and records the overrun. A task that blocks on I/O
// without a deadline is a bug in the task, not in rt.
package rt

import (
	"context"
	"fmt"
	"log/slog"
	"runtime/debug"
	"sort"
	"sync"
	"sync/atomic"
	"time"
)

// Panic is one recovered task crash. Value is what recover() returned; Stack
// is captured at recovery time so the log line and the supervisor see the same
// trace.
type Panic struct {
	Task  string
	Value any
	Stack []byte
	At    time.Time
}

// Stats is a snapshot of one named task, or of all tasks when Name is empty.
type Stats struct {
	Name         string        `json:"name"`
	Running      int64         `json:"running"`
	Started      uint64        `json:"started"`
	Finished     uint64        `json:"finished"`
	Panics       uint64        `json:"panics"`
	Timeouts     uint64        `json:"timeouts"`
	LastDuration time.Duration `json:"last_duration"`
}

type counters struct {
	running  atomic.Int64
	started  atomic.Uint64
	finished atomic.Uint64
	panics   atomic.Uint64
	timeouts atomic.Uint64
	last     atomic.Int64
}

var tasks = struct {
	sync.Mutex
	m map[string]*counters
}{m: make(map[string]*counters)}

func counterFor(name string) *counters {
	tasks.Lock()
	defer tasks.Unlock()
	c := tasks.m[name]
	if c == nil {
		c = &counters{}
		tasks.m[name] = c
	}
	return c
}

type listener struct {
	id uint64
	fn func(Panic)
}

var listeners = struct {
	sync.RWMutex
	next uint64
	fns  []listener
}{}

// OnPanic registers a handler for recovered panics and returns a function that
// removes it. Handlers run on the crashing goroutine after the stack is taken,
// so they must be quick and must not panic themselves.
func OnPanic(fn func(Panic)) (cancel func()) {
	listeners.Lock()
	listeners.next++
	id := listeners.next
	listeners.fns = append(listeners.fns, listener{id: id, fn: fn})
	listeners.Unlock()
	return func() {
		listeners.Lock()
		defer listeners.Unlock()
		for i, l := range listeners.fns {
			if l.id == id {
				listeners.fns = append(listeners.fns[:i], listeners.fns[i+1:]...)
				return
			}
		}
	}
}

// notify hands one panic to every listener. A listener that panics is a bug,
// but it must not stop the others or crash the recovering goroutine.
func notify(p Panic) {
	listeners.RLock()
	fns := make([]func(Panic), 0, len(listeners.fns))
	for _, l := range listeners.fns {
		fns = append(fns, l.fn)
	}
	listeners.RUnlock()
	for _, fn := range fns {
		func() {
			defer func() { _ = recover() }()
			fn(p)
		}()
	}
}

// Go starts fn in the background. The context has no deadline: use GoTimeout
// for work that must finish by a deadline, and cancel through ctx when the
// process shuts down. The returned channel closes when fn returns.
func Go(name string, fn func(context.Context)) <-chan struct{} {
	return GoTimeout(name, 0, fn)
}

// GoTimeout is Go with a deadline. A zero or negative budget means none.
func GoTimeout(name string, budget time.Duration, fn func(context.Context)) <-chan struct{} {
	c := counterFor(name)
	c.running.Add(1)
	c.started.Add(1)
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer c.running.Add(-1)
		defer c.finished.Add(1)
		start := time.Now()
		defer func() { c.last.Store(int64(time.Since(start))) }()
		defer recoverTask(name, c)

		ctx := context.Background()
		if budget > 0 {
			var cancel context.CancelFunc
			ctx, cancel = context.WithTimeout(ctx, budget)
			defer cancel()
		}
		fn(ctx)
		if ctx.Err() == context.DeadlineExceeded {
			c.timeouts.Add(1)
			slog.Warn("background task exceeded its budget", "task", name, "budget", budget)
		}
	}()
	return done
}

// recoverTask is the defer body of one task. Keeping it separate makes the
// recovered value observable by tests without reading logs.
func recoverTask(name string, c *counters) {
	v := recover()
	if v == nil {
		return
	}
	c.panics.Add(1)
	p := Panic{Task: name, Value: v, Stack: debug.Stack(), At: time.Now()}
	slog.Error("background task panicked", "task", name, "panic", v, "stack", string(p.Stack))
	notify(p)
}

// Do runs fn on the calling goroutine with a deadline and turns a panic into an
// error. Use it for a step that must not take the request down with it.
func Do(ctx context.Context, name string, budget time.Duration, fn func(context.Context) error) (err error) {
	c := counterFor(name)
	c.started.Add(1)
	defer c.finished.Add(1)
	start := time.Now()
	defer func() { c.last.Store(int64(time.Since(start))) }()
	defer func() {
		if v := recover(); v != nil {
			c.panics.Add(1)
			err = fmt.Errorf("%s panicked: %v", name, v)
			stack := debug.Stack()
			slog.Error("task panicked", "task", name, "panic", v, "stack", string(stack))
			notify(Panic{Task: name, Value: v, Stack: stack, At: time.Now()})
		}
	}()

	runCtx, cancel := ctx, context.CancelFunc(func() {})
	if budget > 0 {
		runCtx, cancel = context.WithTimeout(ctx, budget)
	}
	defer cancel()
	if err := fn(runCtx); err != nil {
		if runCtx.Err() == context.DeadlineExceeded {
			c.timeouts.Add(1)
			return fmt.Errorf("%s timed out after %s: %w", name, budget, err)
		}
		return err
	}
	return nil
}

// Snapshot returns the counters of every task, ordered by name, plus a total
// row with an empty Name. It is cheap enough to call from a health handler.
func Snapshot() []Stats {
	tasks.Lock()
	names := make([]string, 0, len(tasks.m))
	for name := range tasks.m {
		names = append(names, name)
	}
	tasks.Unlock()

	out := make([]Stats, 0, len(names)+1)
	total := Stats{Name: ""}
	for _, name := range names {
		s := counterFor(name).stats(name)
		out = append(out, s)
		total.Running += s.Running
		total.Started += s.Started
		total.Finished += s.Finished
		total.Panics += s.Panics
		total.Timeouts += s.Timeouts
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	out = append(out, total)
	return out
}

func (c *counters) stats(name string) Stats {
	return Stats{
		Name:         name,
		Running:      c.running.Load(),
		Started:      c.started.Load(),
		Finished:     c.finished.Load(),
		Panics:       c.panics.Load(),
		Timeouts:     c.timeouts.Load(),
		LastDuration: time.Duration(c.last.Load()),
	}
}
