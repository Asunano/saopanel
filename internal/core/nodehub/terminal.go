package nodehub

// Terminal is a live PTY on an agent. It is deliberately not a job: there is
// no unit, no spec file and no result row. The panel owns the browser side;
// the agent owns the PTY and its child process group.

import (
	"context"
	"fmt"
	"sync"
	"time"

	"saopanel/pkg/protocol"
)

const (
	terminalOutputLimit = 256 * 1024
	terminalEventQueue  = 64
	defaultOpenTimeout  = 10 * time.Second
)

// TerminalNode returns the node a new terminal would be opened on: the home
// node, exactly as CallHome selects it. It is exposed so the module can enforce
// its per-node slot limit before sending an open frame.
//
// It never asks for the freshest agent (pick). A panel that has no home answers
// node_required: opening a shell on a machine the operator did not choose is
// not a decision the transport may make.
func (h *Hub) TerminalNode(context.Context) (string, error) {
	id, _, err := h.homeSession()
	if err != nil {
		return "", err
	}
	return id, nil
}

// DialTerminal opens one host shell on the home node. cwd is the browser's
// current directory; the agent validates it and empty keeps its safe workdir.
func (h *Hub) DialTerminal(ctx context.Context, cwd string) (*TerminalSession, error) {
	return h.dialTerminal(ctx, "", "", cwd)
}

// DialContainerTerminal opens an exec session inside one container. The target
// and the shell name travel on the open frame; the agent validates both.
func (h *Hub) DialContainerTerminal(ctx context.Context, target, shell string) (*TerminalSession, error) {
	return h.dialTerminal(ctx, target, shell, "")
}

// dialTerminal opens one PTY on the home node and waits for the agent's
// acknowledgement. The returned session implements the terminal module's Peer
// interface structurally; nodehub never imports a module.
func (h *Hub) dialTerminal(ctx context.Context, target, shell, cwd string) (*TerminalSession, error) {
	nodeID, sess, err := h.homeSession()
	if err != nil {
		return nil, err
	}
	id := fmt.Sprintf("t%d", h.termSeq.Add(1))
	t := newTerminalSession(id, nodeID, sess)
	if !sess.addTerminal(t) {
		return nil, &LinkError{CodeName: CodeNodeOffline, Msg: "node link is closed"}
	}
	if !sess.send(protocol.Frame{Type: protocol.TypeTerminalOpen, ID: id,
		TerminalOpen: &protocol.TerminalOpen{
			ID: id, Cols: 80, Rows: 24, Target: target, Shell: shell, Cwd: cwd,
		}}) {
		sess.removeTerminal(id)
		t.finish(protocol.TerminalEvent{Type: "error", Code: CodeNodeOffline, Msg: "node link is closed"})
		return nil, &LinkError{CodeName: CodeNodeOffline, Msg: "node link is closed"}
	}

	timer := time.NewTimer(h.terminalOpenTimeout)
	defer timer.Stop()
	select {
	case info := <-t.openOK:
		t.openOK = nil
		t.markReady(info)
		return t, nil
	case failure := <-t.openFail:
		t.openFail = nil
		return nil, &LinkError{CodeName: failure.Code, Msg: failure.Msg}
	case <-timer.C:
		t.finish(protocol.TerminalEvent{Type: "error", Code: "terminal_open_timeout", Msg: "agent did not open the terminal"})
		_ = t.Close("open_timeout")
		return nil, &LinkError{CodeName: "terminal_open_timeout", Msg: "agent did not open the terminal"}
	case <-ctx.Done():
		t.finish(protocol.TerminalEvent{Type: "error", Code: "terminal_canceled", Msg: ctx.Err().Error()})
		_ = t.Close("canceled")
		return nil, ctx.Err()
	}
}

// TerminalSession is one PTY stream. Output is capped at 256 KiB until the
// consumer releases it; a slow browser therefore stops the PTY instead of
// growing the panel's heap without bound.
type TerminalSession struct {
	id     string
	nodeID string
	sess   *session

	events   chan protocol.TerminalEvent
	openOK   chan protocol.TerminalOpened
	openFail chan protocol.TerminalError
	done     chan struct{}

	mu       sync.Mutex
	buffered int
	ready    bool
	closed   bool
	opened   protocol.TerminalOpened
	once     sync.Once
}

func newTerminalSession(id, nodeID string, sess *session) *TerminalSession {
	return &TerminalSession{
		id: id, nodeID: nodeID, sess: sess,
		events:   make(chan protocol.TerminalEvent, terminalEventQueue),
		openOK:   make(chan protocol.TerminalOpened, 1),
		openFail: make(chan protocol.TerminalError, 1),
		done:     make(chan struct{}),
	}
}

func (t *TerminalSession) ID() string     { return t.id }
func (t *TerminalSession) NodeID() string { return t.nodeID }
func (t *TerminalSession) Opened() protocol.TerminalOpened {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.opened
}

// Events is the output/exit stream. The channel closes after the final event.
func (t *TerminalSession) Events() <-chan protocol.TerminalEvent { return t.events }

// Release returns bytes counted against the 256 KiB output budget after the
// consumer has written them to the browser.
func (t *TerminalSession) Release(n int) {
	if n <= 0 {
		return
	}
	t.mu.Lock()
	t.buffered -= n
	if t.buffered < 0 {
		t.buffered = 0
	}
	t.mu.Unlock()
}

func (t *TerminalSession) Input(data []byte) error {
	if len(data) == 0 {
		return nil
	}
	if t.isClosed() {
		return &LinkError{CodeName: "terminal_closed", Msg: "terminal is closed"}
	}
	if !t.sess.send(protocol.Frame{Type: protocol.TypeTerminalInput, ID: t.id,
		TerminalInput: &protocol.TerminalInput{ID: t.id, Data: data}}) {
		return t.linkLost()
	}
	return nil
}

func (t *TerminalSession) Resize(cols, rows uint16) error {
	if t.isClosed() {
		return &LinkError{CodeName: "terminal_closed", Msg: "terminal is closed"}
	}
	if !t.sess.send(protocol.Frame{Type: protocol.TypeTerminalResize, ID: t.id,
		TerminalResize: &protocol.TerminalResize{ID: t.id, Cols: cols, Rows: rows}}) {
		return t.linkLost()
	}
	return nil
}

// Close asks the agent to hang up the PTY and ends the local stream. It is
// safe to call more than once.
func (t *TerminalSession) Close(reason string) error {
	if reason == "" {
		reason = "closed"
	}
	t.mu.Lock()
	wasClosed := t.closed
	t.mu.Unlock()
	if wasClosed {
		return nil
	}
	t.sess.send(protocol.Frame{Type: protocol.TypeTerminalClose, ID: t.id,
		TerminalClose: &protocol.TerminalClose{ID: t.id, Reason: reason}})
	t.finish(protocol.TerminalEvent{Type: "exit", Reason: reason})
	return nil
}

func (t *TerminalSession) isClosed() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.closed
}

func (t *TerminalSession) markReady(info protocol.TerminalOpened) {
	t.mu.Lock()
	t.ready = true
	t.opened = info
	t.mu.Unlock()
}

func (t *TerminalSession) linkLost() error {
	t.finish(protocol.TerminalEvent{Type: "error", Code: CodeNodeOffline, Msg: "node link closed"})
	return &LinkError{CodeName: CodeNodeOffline, Msg: "node link closed"}
}

// finish emits exactly one terminal event and closes the stream. Sends and
// close happen under mu, so a concurrent push can never send on a closed
// channel.
func (t *TerminalSession) finish(ev protocol.TerminalEvent) {
	t.once.Do(func() {
		t.mu.Lock()
		t.closed = true
		select {
		case t.events <- ev:
		default:
			// Keep the final event even when many tiny output frames filled
			// the queue: losing one old chunk is better than losing the exit
			// reason the browser needs.
			select {
			case <-t.events:
			default:
			}
			select {
			case t.events <- ev:
			default:
			}
		}
		close(t.events)
		ready := t.ready
		t.mu.Unlock()
		if !ready {
			select {
			case t.openFail <- protocol.TerminalError{ID: t.id, Code: ev.Code, Msg: ev.Msg}:
			default:
			}
		}
		close(t.done)
		t.sess.removeTerminal(t.id)
	})
}

func (t *TerminalSession) pushOutput(data []byte) {
	if len(data) == 0 {
		return
	}
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		return
	}
	if t.buffered+len(data) > terminalOutputLimit {
		t.mu.Unlock()
		t.finish(protocol.TerminalEvent{Type: "error", Code: "terminal_backpressure",
			Msg: "terminal output exceeded 256 KiB"})
		return
	}
	select {
	case t.events <- protocol.TerminalEvent{Type: "output", Data: append([]byte(nil), data...)}:
		t.buffered += len(data)
		t.mu.Unlock()
	default:
		t.mu.Unlock()
		t.finish(protocol.TerminalEvent{Type: "error", Code: "terminal_backpressure",
			Msg: "terminal event queue is full"})
	}
}

func (t *TerminalSession) pushExit(code int, reason string) {
	t.finish(protocol.TerminalEvent{Type: "exit", ExitCode: code, Reason: reason})
}

func (t *TerminalSession) pushError(code, msg string) {
	t.mu.Lock()
	ready := t.ready
	t.mu.Unlock()
	if !ready {
		select {
		case t.openFail <- protocol.TerminalError{ID: t.id, Code: code, Msg: msg}:
		default:
		}
	}
	t.finish(protocol.TerminalEvent{Type: "error", Code: code, Msg: msg})
}

// Agent frame routing. These are called by session.readLoop; none of them may
// block the socket reader.
func (s *session) resolveTerminalOpened(f protocol.TerminalOpened) {
	if t := s.terminal(f.ID); t != nil {
		select {
		case t.openOK <- f:
		default:
		}
	}
}

func (s *session) resolveTerminalOutput(f protocol.TerminalOutput) {
	if t := s.terminal(f.ID); t != nil {
		t.pushOutput(f.Data)
	}
}

func (s *session) resolveTerminalExit(f protocol.TerminalExit) {
	if t := s.terminal(f.ID); t != nil {
		t.pushExit(f.Code, f.Reason)
	}
}

func (s *session) resolveTerminalError(f protocol.TerminalError) {
	if t := s.terminal(f.ID); t != nil {
		t.pushError(f.Code, f.Msg)
	}
}

func (s *session) addTerminal(t *TerminalSession) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	select {
	case <-s.done:
		return false
	default:
	}
	if s.terminals == nil {
		s.terminals = make(map[string]*TerminalSession)
	}
	s.terminals[t.id] = t
	return true
}

func (s *session) terminal(id string) *TerminalSession {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.terminals[id]
}

func (s *session) removeTerminal(id string) {
	s.mu.Lock()
	delete(s.terminals, id)
	s.mu.Unlock()
}

func (s *session) terminalsSnapshot() []*TerminalSession {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]*TerminalSession, 0, len(s.terminals))
	for _, t := range s.terminals {
		out = append(out, t)
	}
	return out
}
