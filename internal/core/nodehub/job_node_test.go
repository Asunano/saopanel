package nodehub

import (
	"context"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"saopanel/pkg/protocol"
)

func TestRunJobNodeUsesSelectedAgent(t *testing.T) {
	h, srv := testHub(t, newClock(time.Now()))
	first, _ := dialNode(t, srv, "node-1", "web-1")
	defer first.Close()
	second, _ := dialNode(t, srv, "node-2", "web-2")
	defer second.Close()
	waitFor(t, func() bool { return len(h.List()) == 2 }, "both nodes registered")

	done := make(chan jobOutcome, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		res, err := h.RunJobNode(ctx, "node-1", protocol.JobRun{ID: "j1", Kind: "probe"}, nil, nil)
		done <- jobOutcome{res: res, err: err}
	}()

	frame := readJobRun(t, first)
	if frame.JobRun == nil || frame.JobRun.ID != "j1" || frame.JobRun.NodeID != "node-1" {
		t.Fatalf("job.run = %+v", frame.JobRun)
	}
	if err := first.WriteJSON(protocol.Frame{Type: protocol.TypeJobResult, ID: "j1",
		JobResult: &protocol.JobResult{ID: "j1", OK: true}}); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-done:
		if got.err != nil || !got.res.OK {
			t.Fatalf("RunJobNode: res=%+v err=%v", got.res, got.err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("RunJobNode timed out")
	}
}

func readJobRun(t *testing.T, conn *websocket.Conn) protocol.Frame {
	t.Helper()
	conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	for {
		var frame protocol.Frame
		if err := conn.ReadJSON(&frame); err != nil {
			t.Fatalf("read frame: %v", err)
		}
		if frame.Type == protocol.TypeJobRun {
			return frame
		}
	}
}

func TestRunJobNodeRejectsUnknownAndOffline(t *testing.T) {
	clk := newClock(time.Now())
	h, srv := testHub(t, clk)
	conn, _ := dialNode(t, srv, "node-1", "web-1")
	defer conn.Close()

	res, err := h.RunJobNode(context.Background(), "ghost", protocol.JobRun{ID: "j1"}, nil, nil)
	if errorCode(err) != protocol.CodeNodeNotFound || res.Code != protocol.CodeNodeNotFound {
		t.Fatalf("unknown: res=%+v err=%v", res, err)
	}
	clk.Advance(31 * time.Second)
	res, err = h.RunJobNode(context.Background(), "node-1", protocol.JobRun{ID: "j2"}, nil, nil)
	if errorCode(err) != CodeNodeOffline || res.Code != CodeNodeOffline {
		t.Fatalf("offline: res=%+v err=%v", res, err)
	}
}
