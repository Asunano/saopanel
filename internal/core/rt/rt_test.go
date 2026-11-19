package rt

import (
	"context"
	"errors"
	"testing"
	"time"
)

func waitDone(t *testing.T, done <-chan struct{}) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("task did not finish")
	}
}

func find(t *testing.T, name string) Stats {
	t.Helper()
	for _, s := range Snapshot() {
		if s.Name == name {
			return s
		}
	}
	t.Fatalf("no stats for %q", name)
	return Stats{}
}

func TestGoRecoversAndReportsPanic(t *testing.T) {
	got := make(chan Panic, 1)
	off := OnPanic(func(p Panic) { got <- p })
	defer off()

	done := Go("test.panic", func(context.Context) { panic("boom") })
	waitDone(t, done)

	select {
	case p := <-got:
		if p.Task != "test.panic" || p.Value != "boom" || len(p.Stack) == 0 {
			t.Fatalf("unexpected panic event: %+v", p)
		}
	case <-time.After(time.Second):
		t.Fatal("panic listener was not called")
	}
	s := find(t, "test.panic")
	if s.Panics != 1 || s.Finished != 1 || s.Running != 0 {
		t.Fatalf("stats after panic = %+v", s)
	}
}

func TestGoTimeoutCountsOverrun(t *testing.T) {
	done := GoTimeout("test.slow", 20*time.Millisecond, func(ctx context.Context) {
		<-ctx.Done()
		time.Sleep(5 * time.Millisecond)
	})
	waitDone(t, done)

	if s := find(t, "test.slow"); s.Timeouts != 1 || s.Panics != 0 {
		t.Fatalf("stats after timeout = %+v", s)
	}
}

func TestDoTurnsPanicIntoError(t *testing.T) {
	err := Do(context.Background(), "test.do", time.Second, func(context.Context) error {
		panic("bad")
	})
	if err == nil {
		t.Fatal("Do returned nil after a panic")
	}
	if s := find(t, "test.do"); s.Panics != 1 {
		t.Fatalf("Do panic not counted: %+v", s)
	}
}

func TestDoHonoursBudget(t *testing.T) {
	err := Do(context.Background(), "test.budget", 20*time.Millisecond, func(ctx context.Context) error {
		<-ctx.Done()
		return ctx.Err()
	})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want deadline exceeded", err)
	}
}

func TestSnapshotHasTotalRow(t *testing.T) {
	waitDone(t, Go("test.total", func(context.Context) {}))
	snap := Snapshot()
	if len(snap) < 2 {
		t.Fatalf("snapshot = %+v", snap)
	}
	if snap[len(snap)-1].Name != "" {
		t.Fatalf("last row must be the total, got %+v", snap[len(snap)-1])
	}
}
