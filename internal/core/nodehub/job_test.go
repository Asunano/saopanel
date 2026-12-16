package nodehub

// The privileged path: job.run out, progress frames and one result back. This is
// the wire contract the agent executor depends on, so it is tested against a
// fake agent rather than only in prose.

import (
	"context"
	"testing"
	"time"

	"saopanel/pkg/protocol"
)

// jobOutcome is what the goroutine returns to the test body.
type jobOutcome struct {
	res      protocol.JobResult
	progress []int
	err      error
}

// TestHubRunJobStreamsProgress: a caller with no node selector lands on the
// home node (the only connected node here became home at Hello).
func TestHubRunJobStreamsProgress(t *testing.T) {
	reg, _, _ := newTestRegistry(t)
	h, srv := registryHub(t, reg, newClock(time.Now()))
	conn, _ := dialNode(t, srv, "node-1", "web-1")
	defer conn.Close()
	waitFor(t, func() bool { id, ok := h.HomeNodeID(); return ok && id == "node-1" }, "home node")

	deadline := time.Now().Add(2 * time.Second)
	for !h.Online() && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if !h.Online() {
		t.Fatal("the fake node never came online")
	}
	done := make(chan jobOutcome, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		var seen []int
		res, err := h.RunJob(ctx, protocol.JobRun{ID: "j1", Kind: "app_install", App: "nginx"},
			func(p protocol.JobProgress) { seen = append(seen, p.Percent) }, nil)
		done <- jobOutcome{res: res, progress: seen, err: err}
	}()

	select {
	case got := <-done:
		t.Fatalf("RunJob returned before the frame arrived: res=%+v err=%v", got.res, got.err)
	case <-time.After(300 * time.Millisecond):
	}
	// readFrame skips frames it does not know about (it is written for the
	// welcome/tool tests), so read the next frame as-is here.
	conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	var frame protocol.Frame
	if err := conn.ReadJSON(&frame); err != nil {
		t.Fatalf("read frame: %v", err)
	}
	if frame.Type != protocol.TypeJobRun || frame.JobRun == nil {
		t.Fatalf("frame = %+v, want job.run", frame)
	}
	if frame.JobRun.App != "nginx" || frame.JobRun.Kind != "app_install" {
		t.Fatalf("job.run = %+v", frame.JobRun)
	}
	// The id must be echoed, otherwise progress from two jobs cannot be told apart.
	if frame.JobRun.ID != "j1" {
		t.Fatalf("job id = %q", frame.JobRun.ID)
	}
	for _, pct := range []int{10, 50, 90} {
		if err := conn.WriteJSON(protocol.Frame{Type: protocol.TypeJobProgress, ID: "j1",
			JobProgress: &protocol.JobProgress{ID: "j1", Percent: pct, Message: "step"}}); err != nil {
			t.Fatal(err)
		}
	}
	if err := conn.WriteJSON(protocol.Frame{Type: protocol.TypeJobResult, ID: "j1",
		JobResult: &protocol.JobResult{ID: "j1", OK: true}}); err != nil {
		t.Fatal(err)
	}

	assertJobOutcome(t, done)
}

// assertJobOutcome checks the result and the order of the progress frames.
func assertJobOutcome(t *testing.T, done <-chan jobOutcome) {
	t.Helper()
	select {
	case got := <-done:
		if got.err != nil {
			t.Fatalf("RunJob: %v", got.err)
		}
		if !got.res.OK {
			t.Fatalf("result = %+v", got.res)
		}
		// Every frame the agent sent has to reach the caller, in order, even
		// though the result arrives in the same read burst.
		if len(got.progress) != 3 || got.progress[0] != 10 || got.progress[2] != 90 {
			t.Fatalf("progress = %v, want 10,50,90 in order", got.progress)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("RunJob timed out")
	}
}

// TestHubRunJobRequiresHome: the compatibility RunJob has no freshest-agent
// path left. With no home node it refuses with node_required, even though the
// queue itself never calls this entry point any more.
func TestHubRunJobRequiresHome(t *testing.T) {
	h, _ := testHub(t, newClock(time.Now()))
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	res, err := h.RunJob(ctx, protocol.JobRun{ID: "j1", Kind: "app_install", App: "nginx"}, nil, nil)
	if err == nil {
		t.Fatal("RunJob succeeded without a node")
	}
	if res.Code != CodeNodeRequired {
		t.Fatalf("code = %q, want %q", res.Code, CodeNodeRequired)
	}
	if h.Online() {
		t.Fatal("Online reported an agent")
	}
}
