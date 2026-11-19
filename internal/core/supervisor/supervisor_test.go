package supervisor

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"saopanel/internal/core/audit"
	"saopanel/internal/core/registry"
	"saopanel/internal/core/rt"
)

type fakeModule struct {
	name    string
	starts  atomic.Int64
	stops   atomic.Int64
	stopped chan struct{}
}

func (f *fakeModule) Name() string                      { return f.name }
func (f *fakeModule) Meta() registry.Meta               { return registry.Meta{Title: f.name} }
func (f *fakeModule) Depends() []string                 { return nil }
func (f *fakeModule) Register(*registry.Registry) error { return nil }
func (f *fakeModule) Start(context.Context) error       { f.starts.Add(1); return nil }
func (f *fakeModule) Stop(context.Context) error        { f.stops.Add(1); f.stopped <- struct{}{}; return nil }

func fixture(t *testing.T, threshold int, now func() time.Time) (*Supervisor, *registry.Registry, *fakeModule, *fakeModule, *bytes.Buffer) {
	t.Helper()
	reg := registry.New()
	flaky := &fakeModule{name: "flaky", stopped: make(chan struct{}, 4)}
	other := &fakeModule{name: "other", stopped: make(chan struct{}, 4)}
	for _, m := range []registry.Module{flaky, other} {
		if err := reg.Register(m); err != nil {
			t.Fatal(err)
		}
	}
	var buf bytes.Buffer
	log := slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	// The audit trail goes through the package sink, so point it at the same
	// buffer the assertions read (M1-C: audit.Event instead of a log argument).
	audit.SetSink(audit.NewLogSink(log))
	t.Cleanup(func() { audit.SetSink(nil) })
	s := New(Options{Logger: log, Registry: reg, Threshold: threshold, Now: now})
	t.Cleanup(s.Close)
	return s, reg, flaky, other, &buf
}

func panicOnce(t *testing.T, s *Supervisor, module string) {
	t.Helper()
	select {
	case <-s.Go(module, "work", func(context.Context) { panic("boom") }):
	case <-time.After(2 * time.Second):
		t.Fatal("panic task did not finish")
	}
}

func TestCircuitOpensAfterThreePanics(t *testing.T) {
	s, reg, flaky, _, buf := fixture(t, 3, time.Now)

	for i := 0; i < 3; i++ {
		panicOnce(t, s, "flaky")
	}
	select {
	case <-flaky.stopped:
	case <-time.After(time.Second):
		t.Fatal("Stop was not called after the breaker opened")
	}

	if !s.Unhealthy("flaky") {
		t.Fatal("flaky should be unhealthy")
	}
	if !reg.IsDisabled("flaky") {
		t.Fatal("flaky should be disabled at runtime")
	}
	if got := reg.Health("flaky"); got != "unhealthy" {
		t.Fatalf("health = %q", got)
	}
	if reg.IsDisabled("other") || s.Unhealthy("other") {
		t.Fatal("the breaker must not touch another module")
	}
	if n := strings.Count(buf.String(), "module.circuit_open"); n != 1 {
		t.Fatalf("audit records = %d, want 1\n%s", n, buf.String())
	}
	// The audit line is part of the acceptance record, so -v prints it.
	t.Logf("audit: %s", strings.TrimSpace(buf.String()))
	// The fourth panic is swallowed while the breaker is open: no second audit.
	panicOnce(t, s, "flaky")
	if n := strings.Count(buf.String(), "module.circuit_open"); n != 1 {
		t.Fatalf("breaker re-audited: %d", n)
	}
}

func TestPanicsOutsideWindowDoNotTrip(t *testing.T) {
	clock := time.Unix(1000, 0)
	s, reg, _, _, _ := fixture(t, 3, func() time.Time { return clock })

	panicOnce(t, s, "flaky")
	clock = clock.Add(6 * time.Minute)
	panicOnce(t, s, "flaky")
	clock = clock.Add(6 * time.Minute)
	panicOnce(t, s, "flaky")

	if s.Unhealthy("flaky") || reg.IsDisabled("flaky") {
		t.Fatal("three panics spread over 12 minutes must not trip a 5-minute breaker")
	}
}

func TestResetReenablesAndStarts(t *testing.T) {
	s, reg, flaky, _, _ := fixture(t, 1, time.Now)
	panicOnce(t, s, "flaky")
	<-flaky.stopped
	if !reg.IsDisabled("flaky") {
		t.Fatal("precondition: breaker should be open")
	}

	if err := s.Reset(context.Background(), "flaky"); err != nil {
		t.Fatalf("reset: %v", err)
	}
	if reg.IsDisabled("flaky") || s.Unhealthy("flaky") {
		t.Fatal("reset did not clear the breaker")
	}
	if flaky.starts.Load() != 1 {
		t.Fatalf("Start calls = %d, want 1", flaky.starts.Load())
	}
}

// TestBackgroundRtPanicTripsBreaker covers the attribution path rather than the
// wrapper: the task is launched with rt.Go directly (the way a module starts a
// background loop), and the supervisor still counts it because it listens on
// the panic bus. sup.Go is only a convenient front door, not the mechanism.
func TestBackgroundRtPanicTripsBreaker(t *testing.T) {
	s, reg, flaky, _, buf := fixture(t, 3, time.Now)

	for i := 0; i < 3; i++ {
		<-rt.Go("flaky.worker", func(context.Context) { panic("background boom") })
	}
	select {
	case <-flaky.stopped:
	case <-time.After(time.Second):
		t.Fatal("breaker did not stop the module after background panics")
	}
	if !s.Unhealthy("flaky") || !reg.IsDisabled("flaky") {
		t.Fatal("flaky should be unhealthy and disabled")
	}
	if n := strings.Count(buf.String(), "module.circuit_open"); n != 1 {
		t.Fatalf("audit records = %d, want 1", n)
	}
	// rt's own counters are the other half of the evidence: the panics were
	// recovered, not merely observed by the supervisor.
	var got rt.Stats
	for _, st := range rt.Snapshot() {
		if st.Name == "flaky.worker" {
			got = st
		}
	}
	if got.Panics != 3 {
		t.Fatalf("rt panics = %d, want 3", got.Panics)
	}
}
