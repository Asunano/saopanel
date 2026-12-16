package nodehub

import (
	"context"
	"testing"
	"time"

	"saopanel/pkg/protocol"
)

// terminalHub builds a hub whose registry holds n1 as the home node, with an
// injected (socket-less) session for it. Terminals are home-only now, so the
// fixture has to have a home rather than merely an online agent.
func terminalHub(t *testing.T) (*Hub, *session) {
	t.Helper()
	reg, _, _ := newTestRegistry(t)
	ctx := context.Background()
	if _, err := reg.Create(ctx, CreateInput{NodeID: "n1", Name: "node"}); err != nil {
		t.Fatal(err)
	}
	if err := reg.SetHome(ctx, "n1"); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	h := New(Options{Logger: testLogger(), Registry: reg,
		Now: func() time.Time { return now }, TerminalOpenTimeout: time.Second})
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
		peer, err := h.DialTerminal(context.Background(), "/srv/www")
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
	if open.TerminalOpen.Cwd != "/srv/www" {
		t.Fatalf("open cwd = %q, want /srv/www", open.TerminalOpen.Cwd)
	}
	sess.resolveTerminalOpened(protocol.TerminalOpened{
		ID: open.TerminalOpen.ID, User: "root", Root: true, Shell: "/bin/sh", Cols: 80, Rows: 24,
		Cwd: open.TerminalOpen.Cwd,
	})
	res := <-done
	if res.err != nil {
		t.Fatal(res.err)
	}
	if res.peer.ID() != open.TerminalOpen.ID || res.peer.NodeID() != "n1" {
		t.Fatalf("peer = %s/%s", res.peer.ID(), res.peer.NodeID())
	}
	if got := res.peer.Opened(); !got.Root || got.Shell != "/bin/sh" || got.Cwd != "/srv/www" {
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

// TestTerminalUsesHomeNotFreshest: two agents are connected and the non-home
// one has the newer heartbeat. A terminal still opens on home; "freshest" is a
// diagnostic for Online(), never a routing rule.
func TestTerminalUsesHomeNotFreshest(t *testing.T) {
	reg, _, _ := newTestRegistry(t)
	ctx := context.Background()
	for _, id := range []string{"node-1", "node-2"} {
		if _, err := reg.Create(ctx, CreateInput{NodeID: id, Name: id}); err != nil {
			t.Fatal(err)
		}
	}
	if err := reg.SetHome(ctx, "node-1"); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	h := New(Options{Logger: testLogger(), Registry: reg,
		Now: func() time.Time { return now }, TerminalOpenTimeout: time.Second})
	home, other := newSession(nil), newSession(nil)
	h.nodes["node-1"] = &node{id: "node-1", sess: home, lastSeen: now.Add(-5 * time.Second)}
	h.nodes["node-2"] = &node{id: "node-2", sess: other, lastSeen: now}

	if id, err := h.TerminalNode(ctx); err != nil || id != "node-1" {
		t.Fatalf("TerminalNode = %q/%v, want node-1", id, err)
	}
	done := make(chan error, 1)
	go func() {
		peer, err := h.DialTerminal(ctx, "")
		if err == nil && peer.NodeID() != "node-1" {
			err = &LinkError{CodeName: "internal", Msg: "terminal opened on " + peer.NodeID()}
		}
		done <- err
	}()
	select {
	case f := <-home.out:
		if f.Type != protocol.TypeTerminalOpen || f.TerminalOpen == nil {
			t.Fatalf("home frame = %#v, want terminal.open", f)
		}
		home.resolveTerminalOpened(protocol.TerminalOpened{ID: f.TerminalOpen.ID, Shell: "/bin/sh"})
	case <-time.After(time.Second):
		t.Fatal("home node received no terminal.open")
	}
	select {
	case f := <-other.out:
		t.Fatalf("non-home node received %#v, want nothing", f)
	default:
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

// TestTerminalRequiresHome: a panel with connected agents but no home node must
// refuse instead of guessing. Every entry point answers node_required.
func TestTerminalRequiresHome(t *testing.T) {
	reg, _, _ := newTestRegistry(t)
	ctx := context.Background()
	h := New(Options{Logger: testLogger(), Registry: reg,
		Now: time.Now, TerminalOpenTimeout: time.Second})

	if _, err := h.TerminalNode(ctx); errorCode(err) != CodeNodeRequired {
		t.Fatalf("TerminalNode code = %q, want %q (%v)", errorCode(err), CodeNodeRequired, err)
	}
	if _, err := h.DialTerminal(ctx, ""); errorCode(err) != CodeNodeRequired {
		t.Fatalf("DialTerminal code = %q, want %q (%v)", errorCode(err), CodeNodeRequired, err)
	}
	if _, err := h.DialContainerTerminal(ctx, "web", "sh"); errorCode(err) != CodeNodeRequired {
		t.Fatalf("DialContainerTerminal code = %q, want %q (%v)",
			errorCode(err), CodeNodeRequired, err)
	}
}

// TestTerminalHomeOfflineIsNodeOffline: home is known but has no live session,
// so the answer is node_offline (the machine exists) rather than node_required
// (nothing was chosen).
func TestTerminalHomeOfflineIsNodeOffline(t *testing.T) {
	reg, _, _ := newTestRegistry(t)
	ctx := context.Background()
	if _, err := reg.Create(ctx, CreateInput{NodeID: "node-1", Name: "web-1"}); err != nil {
		t.Fatal(err)
	}
	if err := reg.SetHome(ctx, "node-1"); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	h := New(Options{Logger: testLogger(), Registry: reg,
		Now: func() time.Time { return now }, TerminalOpenTimeout: time.Second})

	if _, err := h.DialTerminal(ctx, ""); errorCode(err) != CodeNodeOffline {
		t.Fatalf("never-connected home code = %q, want %q (%v)",
			errorCode(err), CodeNodeOffline, err)
	}
	// A home that still has a socket but has gone silent is offline too: a
	// frozen agent keeps TCP open, which is not evidence of life.
	h.mu.Lock()
	h.nodes["node-1"] = &node{id: "node-1", sess: newSession(nil),
		lastSeen: now.Add(-defaultOfflineAfter - time.Second)}
	h.mu.Unlock()
	if _, err := h.TerminalNode(ctx); errorCode(err) != CodeNodeOffline {
		t.Fatalf("stale home code = %q, want %q (%v)", errorCode(err), CodeNodeOffline, err)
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
		p, err := h.DialTerminal(context.Background(), "")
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
