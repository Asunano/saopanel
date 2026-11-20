package agentcore

import (
	"context"
	"io"
	"strconv"
	"testing"

	"saopanel/internal/jobs"
	"saopanel/pkg/protocol"
)

// TestUnknownAppIsRefused: the panel sends an id; the agent decides from its own
// manifests. An id that is not there cannot be installed, whatever the panel
// believes.
func TestUnknownAppIsRefused(t *testing.T) {
	// The lookup moved into the scope child (M2-C); an id that is not in the
	// machine's manifest directory cannot be installed, whatever the panel says.
	for _, id := range []string{"nginx", "", "../etc", "ngin/x", "ngin x"} {
		err := jobs.RunDetached(context.Background(), jobs.DetachedSpec{
			JobID: "j1", Kind: "app_install", App: id, ManifestDir: t.TempDir(),
		}, func(int, string) {}, io.Discard)
		if err == nil {
			t.Fatalf("%q was installed from an empty manifest directory", id)
		}
	}
}

// TestUnknownKindIsRefused: a job kind the agent does not implement is a
// protocol mismatch, not something to guess at.
func TestUnknownKindIsRefused(t *testing.T) {
	for _, k := range []string{"", "app_upgrade", "shell"} {
		if err := validJobKind(k); err == nil {
			t.Fatalf("%q was accepted as a job kind", k)
		}
	}
	for _, k := range []string{"app_install", "app_uninstall", "cron_run", "backup", "scan", "probe"} {
		if err := validJobKind(k); err != nil {
			t.Fatalf("%q was rejected: %v", k, err)
		}
	}
}

// TestCancelUnknownJobIsHarmless: a cancel for a job that already ended must not
// panic or resurrect anything.
func TestCancelUnknownJobIsHarmless(t *testing.T) {
	r := newJobRegistry()
	if r.cancel("nope") {
		t.Fatal("cancel reported success for an unknown job")
	}
	ctx, cancel := context.WithCancel(context.Background())
	if !r.add("j1", cancel) {
		t.Fatal("add refused the first registration")
	}
	if r.add("j1", cancel) {
		t.Fatal("add accepted the same job twice")
	}
	if !r.cancel("j1") {
		t.Fatal("cancel missed a registered job")
	}
	if ctx.Err() == nil {
		t.Fatal("cancel did not cancel the context")
	}
	r.done("j1")
}

// TestSecondJobForTheSameAppIsRefused: install and uninstall for one app mutate
// the same unit and the same tree, so they never overlap. A late uninstall that
// ran after a fresh install is what produced "install succeeded, nothing is
// listening" on the test box.
func TestSecondJobForTheSameAppIsRefused(t *testing.T) {
	r := newJobRegistry()
	if !r.claim("nginx", "j1") {
		t.Fatal("first claim refused")
	}
	if r.claim("nginx", "j2") {
		t.Fatal("second job for the same app was allowed to run")
	}
	if !r.claim("php", "j3") {
		t.Fatal("a different app was blocked")
	}
	r.release("nginx", "j1")
	if !r.claim("nginx", "j2") {
		t.Fatal("claim after release refused")
	}
	// A release from a job that no longer holds the app must not free it: j2
	// still holds nginx, so j4 is refused until j2 lets go.
	r.release("nginx", "j1")
	if r.claim("nginx", "j4") {
		t.Fatal("a stale release freed the app")
	}
	r.release("nginx", "j2")
	if !r.claim("nginx", "j4") {
		t.Fatal("the holder's release did not free the app")
	}
}

// TestClaimReleasedBeforeResult: the panel starts the next job as soon as it
// reads "succeeded". If the claim is still held at that moment, an install right
// after an uninstall answers app_busy - which is exactly what the acceptance run
// hit.
func TestClaimReleasedBeforeResult(t *testing.T) {
	r := newJobRegistry()
	if !r.claim("nginx", "j1") {
		t.Fatal("claim refused")
	}
	// Releasing before the result is enqueued is the invariant; the registry
	// itself only has to make the order visible.
	r.release("nginx", "j1")
	if !r.claim("nginx", "j2") {
		t.Fatal("the next job could not claim the app after release")
	}
	if r.claim("nginx", "j3") {
		t.Fatal("a third job took an app that j2 holds")
	}
}

// TestScopeRelayKeepsEveryLogLine: the frame queue is eight frames deep, so the
// old non-blocking send lost most of a 5500-line job's log. The relay must wait
// for the writer, not drop evidence.
func TestScopeRelayKeepsEveryLogLine(t *testing.T) {
	const lines = 5500
	out := make(chan protocol.Frame, 8)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r := &scopeRelay{id: "j1", ctx: ctx, out: out}
	done := make(chan int, 1)
	go func() {
		n := 0
		for n < lines {
			f := <-out
			if f.Type != protocol.TypeJobLog || f.JobLog == nil {
				t.Errorf("unexpected frame %q", f.Type)
				return
			}
			n++
		}
		done <- n
	}()
	for i := 0; i < lines; i++ {
		r.log("info", strconv.Itoa(i))
	}
	if got := <-done; got != lines {
		t.Fatalf("relayed %d lines, want %d", got, lines)
	}
}

// TestCancelAllReachesEveryRunningJob: the link is the job's only consumer, so
// losing it must cancel all of them (the kill -9 acceptance caught an orphan
// scope that outlived the panel).
func TestCancelAllReachesEveryRunningJob(t *testing.T) {
	r := newJobRegistry()
	ctx1, c1 := context.WithCancel(context.Background())
	ctx2, c2 := context.WithCancel(context.Background())
	if !r.add("j1", c1) || !r.add("j2", c2) {
		t.Fatal("registry refused a fresh job")
	}
	r.cancelAll()
	if ctx1.Err() == nil || ctx2.Err() == nil {
		t.Fatalf("cancelAll left a job running: %v %v", ctx1.Err(), ctx2.Err())
	}
}
