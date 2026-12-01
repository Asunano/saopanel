package nodehub

import (
	"log/slog"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	"saopanel/pkg/protocol"
)

// session is one agent connection.
//
// gorilla/websocket allows exactly one concurrent writer per connection, so
// every application frame goes through the out channel and a single pump.
// Pings and the close frame use WriteControl, which is documented as safe to
// call concurrently with other methods.
type session struct {
	conn *websocket.Conn
	out  chan protocol.Frame
	done chan struct{}
	once sync.Once

	mu        sync.Mutex
	pending   map[string]chan protocol.ToolResult
	jobs      map[string]*jobWaiter
	terminals map[string]*TerminalSession
}

// jobWaiter collects the frames of one agent-side job: progress can arrive any
// number of times, the result exactly once.
type jobWaiter struct {
	progress chan protocol.JobProgress
	logs     chan protocol.JobLog
	result   chan protocol.JobResult
	closed   chan struct{}
}

func newSession(conn *websocket.Conn) *session {
	return &session{
		conn:      conn,
		out:       make(chan protocol.Frame, 16),
		done:      make(chan struct{}),
		pending:   make(map[string]chan protocol.ToolResult),
		jobs:      make(map[string]*jobWaiter),
		terminals: make(map[string]*TerminalSession),
	}
}

// send queues a frame and reports whether the session is still usable.
func (s *session) send(f protocol.Frame) bool {
	select {
	case <-s.done:
		return false
	default:
	}
	select {
	case s.out <- f:
		return true
	case <-s.done:
		return false
	default:
		// The queue is full: the peer is not reading. Dropping is safer than
		// blocking an HTTP or invoke goroutine on a dead socket.
		return false
	}
}

// pump is the connection's only writer.
func (s *session) pump(log *slog.Logger) {
	for {
		select {
		case <-s.done:
			return
		case f := <-s.out:
			s.conn.SetWriteDeadline(time.Now().Add(writeTimeout))
			if err := s.conn.WriteJSON(f); err != nil {
				log.Debug("agent write failed", "err", err)
				s.close()
				return
			}
		}
	}
}

// keepalive pings the agent. The agent refreshes its read deadline on every
// frame, so a panel that stops pinging eventually looks dead from the node.
// Pings also keep NAT mappings and idle reverse proxies open.
func (s *session) keepalive(every time.Duration, log *slog.Logger) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-s.done:
			return
		case <-t.C:
			if err := s.conn.WriteControl(websocket.PingMessage, nil, time.Now().Add(writeTimeout)); err != nil {
				log.Debug("agent ping failed", "err", err)
				s.close()
				return
			}
		}
	}
}

// close tears the connection down once and fails every in-flight call.
func (s *session) close() {
	s.once.Do(func() {
		close(s.done)
		if s.conn != nil {
			_ = s.conn.WriteControl(websocket.CloseMessage,
				websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""),
				time.Now().Add(writeTimeout))
			s.conn.Close()
		}

		s.mu.Lock()
		for id, w := range s.jobs {
			select {
			case w.result <- protocol.JobResult{ID: id, OK: false, Code: CodeNodeOffline, Msg: "node link closed"}:
			default:
			}
			delete(s.jobs, id)
		}
		for id, ch := range s.pending {
			select {
			case ch <- protocol.ToolResult{OK: false, Code: CodeNodeOffline, Msg: "node link closed"}:
			default:
			}
			delete(s.pending, id)
		}
		terminals := make([]*TerminalSession, 0, len(s.terminals))
		for _, t := range s.terminals {
			terminals = append(terminals, t)
		}
		s.mu.Unlock()
		for _, t := range terminals {
			t.finish(protocol.TerminalEvent{Type: "error", Code: CodeNodeOffline, Msg: "node link closed"})
		}
	})
}

func (s *session) expect(id string, ch chan protocol.ToolResult) {
	s.mu.Lock()
	s.pending[id] = ch
	s.mu.Unlock()
}

func (s *session) expectJob(id string) *jobWaiter {
	w := &jobWaiter{
		progress: make(chan protocol.JobProgress, 64),
		logs:     make(chan protocol.JobLog, 1024),
		result:   make(chan protocol.JobResult, 1),
		closed:   make(chan struct{}),
	}
	s.mu.Lock()
	s.jobs[id] = w
	s.mu.Unlock()
	return w
}

func (s *session) forgetJob(id string) {
	s.mu.Lock()
	w := s.jobs[id]
	delete(s.jobs, id)
	s.mu.Unlock()
	if w != nil {
		close(w.closed)
	}
}

// resolveProgress delivers one progress frame; a slow reader loses the frame
// rather than blocking the connection's read loop.
func (s *session) resolveProgress(id string, p protocol.JobProgress) {
	s.mu.Lock()
	w, ok := s.jobs[id]
	s.mu.Unlock()
	if !ok {
		return
	}
	select {
	case w.progress <- p:
	default:
	}
}

// resolveLog delivers one log line with backpressure. The agent already
// blocks on its own queue, so a full buffer slows the job instead of losing the
// line the acceptance test counts; a waiter that went away (canceled request)
// unblocks through closed or the session ending.
func (s *session) resolveLog(id string, l protocol.JobLog) {
	s.mu.Lock()
	w, ok := s.jobs[id]
	s.mu.Unlock()
	if !ok {
		return
	}
	select {
	case w.logs <- l:
	case <-w.closed:
	case <-s.done:
	}
}

func (s *session) resolveJob(id string, r protocol.JobResult) {
	s.mu.Lock()
	w, ok := s.jobs[id]
	delete(s.jobs, id)
	s.mu.Unlock()
	if !ok {
		return
	}
	// The terminal frame is not advisory: if the consumer is still there, wait
	// for it; if it left, closed says so.
	select {
	case w.result <- r:
	case <-w.closed:
	case <-s.done:
	}
}

func (s *session) forget(id string) {
	s.mu.Lock()
	delete(s.pending, id)
	s.mu.Unlock()
}

// resolve delivers a tool result to the waiting caller.
func (s *session) resolve(id string, res protocol.ToolResult) {
	s.mu.Lock()
	ch, ok := s.pending[id]
	delete(s.pending, id)
	s.mu.Unlock()
	if !ok {
		return
	}
	select {
	case ch <- res:
	default:
	}
}
