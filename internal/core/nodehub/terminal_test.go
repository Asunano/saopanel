package nodehub

import (
	"context"
	"testing"
	"time"

	"saopanel/pkg/protocol"
)

func terminalHub(t *testing.T) (*Hub, *session) {
	t.Helper()
	now := time.Now()
	h := New(Options{Now: func() time.Time { return now }, TerminalOpenTimeout: time.Second})
	sess := newSession(nil)
	h.nodes["n1"] = &node{id: "n1", name: "node", sess: sess, lastSeen: now}
	return h, sess
}

func TestDialTerminalOpensAndRoutesFrames(t *testing.T) {
	h, sess := terminalHub(t)
	type result struct {
		peer *TerminalSession
		err  error
	}
	done := make(chan result, 1)
	go func() {
		peer, err := h.DialTerminal(context.Background())
		done <- result{peer, err}
	}()

	var open protocol.Frame
	select {
	case open = <-sess.out:
	case <-time.After(time.Second):
		t.Fatal("no terminal.open frame")
	}
	if open.Type != protocol.TypeTerminalOpen || open.TerminalOpen == nil {
		t.Fatalf("open frame = %#v", open)
	}
	sess.resolveTerminalOpened(protocol.TerminalOpened{
		ID: open.TerminalOpen.ID, User: "root", Root: true, Shell: "/bin/sh", Cols: 80, Rows: 24,
	})
	res := <-done
	if res.err != nil {
		t.Fatal(res.err)
	}
	if res.peer.ID() != open.TerminalOpen.ID || res.peer.NodeID() != "n1" {
		t.Fatalf("peer = %s/%s", res.peer.ID(), res.peer.NodeID())
	}
	if got := res.peer.Opened(); !got.Root || got.Shell != "/bin/sh" {
		t.Fatalf("opened = %#v", got)
	}

	sess.resolveTerminalOutput(protocol.TerminalOutput{ID: res.peer.ID(), Data: []byte("hello")})
	select {
	case ev := <-res.peer.Events():
		if ev.Type != "output" || string(ev.Data) != "hello" {
			t.Fatalf("event = %#v", ev)
		}
		res.peer.Release(len(ev.Data))
	case <-time.After(time.Second):
		t.Fatal("no output event")
	}

	sess.resolveTerminalExit(protocol.TerminalExit{ID: res.peer.ID(), Code: 7, Reason: "exit"})
	select {
	case ev := <-res.peer.Events():
		if ev.Type != "exit" || ev.ExitCode != 7 {
			t.Fatalf("exit event = %#v", ev)
		}
	case <-time.After(time.Second):
		t.Fatal("no exit event")
	}
}

func TestTerminalOutputBackpressureClosesStream(t *testing.T) {
	h, sess := terminalHub(t)
	peer, err := h.dialForTest(t, sess)
	if err != nil {
		t.Fatal(err)
	}
	chunk := make([]byte, 32*1024)
	for i := 0; i < 8; i++ {
		sess.resolveTerminalOutput(protocol.TerminalOutput{ID: peer.ID(), Data: chunk})
	}
	sess.resolveTerminalOutput(protocol.TerminalOutput{ID: peer.ID(), Data: []byte("x")})

	deadline := time.After(2 * time.Second)
	var sawError bool
	for !sawError {
		select {
		case ev, ok := <-peer.Events():
			if !ok {
				if !sawError {
					t.Fatal("stream closed without a backpressure error")
				}
				return
			}
			if ev.Type == "error" {
				if ev.Code != "terminal_backpressure" {
					t.Fatalf("error code = %q", ev.Code)
				}
				sawError = true
			}
		case <-deadline:
			t.Fatal("no backpressure error")
		}
	}
}

func TestSessionCloseFailsLiveTerminals(t *testing.T) {
	h, sess := terminalHub(t)
	peer, err := h.dialForTest(t, sess)
	if err != nil {
		t.Fatal(err)
	}
	sess.close()
	select {
	case ev, ok := <-peer.Events():
		if !ok {
			// An already-finished stream is fine; the code path only has to
			// close the terminal, not preserve a particular event ordering.
			return
		}
		if ev.Type != "error" || ev.Code != CodeNodeOffline {
			t.Fatalf("event = %#v", ev)
		}
	case <-time.After(time.Second):
		t.Fatal("terminal was not failed")
	}
}

func (h *Hub) dialForTest(t *testing.T, sess *session) (*TerminalSession, error) {
	t.Helper()
	done := make(chan struct {
		p   *TerminalSession
		err error
	}, 1)
	go func() {
		p, err := h.DialTerminal(context.Background())
		done <- struct {
			p   *TerminalSession
			err error
		}{p, err}
	}()
	f := <-sess.out
	sess.resolveTerminalOpened(protocol.TerminalOpened{ID: f.ID, User: "root", Root: true, Shell: "/bin/sh"})
	res := <-done
	return res.p, res.err
}
