package terminal

import (
	"context"
	"encoding/base64"
	"net/http"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	"saopanel/internal/core/approval"
	"saopanel/internal/core/audit"
	"saopanel/internal/core/rt"
	"saopanel/pkg/protocol"
)

const (
	clientReadLimit = 64 * 1024
	clientInputMax  = 32 * 1024
	terminalPing    = 25 * time.Second
	terminalReadTTL = 70 * time.Second
	writeTimeout    = 10 * time.Second
	finalWriteWait  = 2 * time.Second
)

type clientFrame struct {
	Type string `json:"type"`
	Data string `json:"data,omitempty"`
	Cols uint16 `json:"cols,omitempty"`
	Rows uint16 `json:"rows,omitempty"`
}

// serverFrame is the browser wire shape. Data is []byte so encoding/json
// emits base64; the browser decodes it as UTF-8 after atob.
type serverFrame struct {
	Type     string `json:"type"`
	Data     []byte `json:"data,omitempty"`
	Code     string `json:"code,omitempty"`
	Message  string `json:"message,omitempty"`
	Reason   string `json:"reason,omitempty"`
	User     string `json:"user,omitempty"`
	Shell    string `json:"shell,omitempty"`
	Target   string `json:"target,omitempty"`
	Cwd      string `json:"cwd,omitempty"`
	Root     bool   `json:"root,omitempty"`
	Cols     uint16 `json:"cols,omitempty"`
	Rows     uint16 `json:"rows,omitempty"`
	ExitCode int    `json:"exit_code,omitempty"`
}

type writeItem struct {
	frame serverFrame
	last  bool
}

type browserSession struct {
	m      *Module
	peer   Peer
	conn   *websocket.Conn
	opened protocol.TerminalOpened

	id     string
	node   string
	actor  string
	remote string

	started   time.Time
	write     chan writeItem
	done      chan struct{}
	writeDone chan struct{}
	finalDone chan struct{}
	activity  chan struct{}

	finishOne sync.Once
	mu        sync.Mutex
	reason    string
	exitCode  int
	bytes     int64
}

func newBrowserSession(m *Module, peer Peer, conn *websocket.Conn, opened protocol.TerminalOpened, r *http.Request) *browserSession {
	return &browserSession{
		m: m, peer: peer, conn: conn, opened: opened,
		id: peer.ID(), node: peer.NodeID(),
		actor: actorOf(r), remote: clientIP(r), started: m.now(),
		write: make(chan writeItem), done: make(chan struct{}),
		writeDone: make(chan struct{}), finalDone: make(chan struct{}),
		activity: make(chan struct{}, 1),
	}
}

func (s *browserSession) serve() {
	defer s.cleanup()
	s.conn.SetReadLimit(clientReadLimit)
	s.conn.SetReadDeadline(time.Now().Add(terminalReadTTL))
	s.conn.SetPongHandler(func(string) error {
		return s.conn.SetReadDeadline(time.Now().Add(terminalReadTTL))
	})
	rt.Go("terminal.ws.write."+s.id, func(context.Context) { s.writeLoop() })
	rt.Go("terminal.ws.read."+s.id, func(context.Context) { s.readLoop() })
	if !s.enqueue(serverFrame{
		Type: "opened", User: s.opened.User, Shell: s.opened.Shell,
		Root: s.opened.Root, Cols: s.opened.Cols, Rows: s.opened.Rows,
		Target: s.opened.Target, Cwd: s.opened.Cwd,
	}) {
		return
	}
	s.eventLoop()
}

func (s *browserSession) eventLoop() {
	events := s.peer.Events()
	idle := time.NewTimer(s.m.deps.Idle)
	total := time.NewTimer(s.m.deps.Lifetime)
	defer idle.Stop()
	defer total.Stop()
	for {
		select {
		case <-s.done:
			return
		case <-s.activity:
			resetTimer(idle, s.m.deps.Idle)
		case <-idle.C:
			s.finish(serverFrame{Type: "exit", Reason: "idle_timeout"}, "idle_timeout")
			return
		case <-total.C:
			s.finish(serverFrame{Type: "exit", Reason: "lifetime_timeout"}, "lifetime_timeout")
			return
		case ev, ok := <-events:
			if !ok {
				s.finish(serverFrame{Type: "error", Code: "terminal_stream_closed", Message: "terminal stream closed"}, "stream_closed")
				return
			}
			switch ev.Type {
			case "output":
				if !s.enqueue(serverFrame{Type: "output", Data: ev.Data}) {
					return
				}
				s.peer.Release(len(ev.Data))
				s.addBytes(len(ev.Data))
				s.touch()
			case "exit":
				s.finish(serverFrame{Type: "exit", Reason: ev.Reason, ExitCode: ev.ExitCode}, ev.Reason)
				return
			case "error":
				s.finish(serverFrame{Type: "error", Code: ev.Code, Message: ev.Msg}, ev.Code)
				return
			}
		}
	}
}

func (s *browserSession) readLoop() {
	for {
		var f clientFrame
		if err := s.conn.ReadJSON(&f); err != nil {
			s.finish(serverFrame{Type: "exit", Reason: "browser_disconnected"}, "browser_disconnected")
			return
		}
		_ = s.conn.SetReadDeadline(time.Now().Add(terminalReadTTL))
		switch f.Type {
		case "input":
			data, err := base64.StdEncoding.DecodeString(f.Data)
			if err != nil || len(data) > clientInputMax {
				s.finish(serverFrame{Type: "error", Code: "terminal_input_invalid", Message: "invalid terminal input"}, "input_invalid")
				return
			}
			if err := s.peer.Input(data); err != nil {
				s.finish(serverFrame{Type: "error", Code: errorCode(err), Message: err.Error()}, "input_failed")
				return
			}
			s.touch()
		case "resize":
			if f.Cols == 0 || f.Rows == 0 || f.Cols > 1000 || f.Rows > 1000 {
				continue
			}
			_ = s.peer.Resize(f.Cols, f.Rows)
			s.touch()
		case "close":
			s.finish(serverFrame{Type: "exit", Reason: "client_closed"}, "client_closed")
			return
		}
	}
}

func (s *browserSession) writeLoop() {
	ticker := time.NewTicker(terminalPing)
	defer ticker.Stop()
	defer close(s.writeDone)
	for {
		select {
		case <-s.done:
			return
		case item := <-s.write:
			s.conn.SetWriteDeadline(time.Now().Add(writeTimeout))
			if err := s.conn.WriteJSON(item.frame); err != nil {
				s.abort("browser_write_failed")
				return
			}
			if item.last {
				_ = s.conn.WriteControl(websocket.CloseMessage,
					websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""),
					time.Now().Add(writeTimeout))
				close(s.finalDone)
				return
			}
		case <-ticker.C:
			if err := s.conn.WriteControl(websocket.PingMessage, nil, time.Now().Add(writeTimeout)); err != nil {
				s.abort("browser_ping_failed")
				return
			}
		}
	}
}

func (s *browserSession) enqueue(frame serverFrame) bool {
	select {
	case s.write <- writeItem{frame: frame}:
		return true
	case <-s.done:
		return false
	case <-s.writeDone:
		return false
	}
}

// finish sends one final frame, hangs up the PTY and closes the browser. The
// final frame is written by the single writer goroutine, so it cannot
// interleave with output.
func (s *browserSession) finish(frame serverFrame, reason string) {
	s.finishOne.Do(func() {
		s.setReason(reason, frame.ExitCode)
		_ = s.peer.Close(reason)
		if frame.Type != "" {
			select {
			case s.write <- writeItem{frame: frame, last: true}:
			case <-s.writeDone:
			case <-time.After(finalWriteWait):
			}
			select {
			case <-s.finalDone:
			case <-s.writeDone:
			case <-time.After(finalWriteWait):
			}
		}
		close(s.done)
		_ = s.conn.Close()
	})
}

func (s *browserSession) abort(reason string) {
	s.finishOne.Do(func() {
		s.setReason(reason, 0)
		_ = s.peer.Close(reason)
		close(s.done)
		_ = s.conn.Close()
	})
}

func (s *browserSession) cleanup() {
	_ = s.conn.Close()
	_ = s.peer.Close(s.reasonOr("closed"))
	s.m.dropSession(s.id)
	s.m.release(s.node)
	reason, code, bytes := s.snapshot()
	audit.Emit(context.Background(), audit.Event{
		Event: "terminal.close", Module: Name, Actor: s.actor,
		Extra: map[string]any{
			"node": s.node, "session": s.id, "reason": reason,
			"exit_code": code, "bytes": bytes,
			"remote":      s.remote,
			"duration_ms": time.Since(s.started).Milliseconds(),
		},
	})
}

func (s *browserSession) touch() {
	select {
	case s.activity <- struct{}{}:
	default:
	}
}

func (s *browserSession) addBytes(n int) {
	s.mu.Lock()
	s.bytes += int64(n)
	s.mu.Unlock()
}

func (s *browserSession) setReason(reason string, code int) {
	s.mu.Lock()
	if s.reason == "" {
		s.reason = reason
	}
	if code != 0 {
		s.exitCode = code
	}
	s.mu.Unlock()
}

func (s *browserSession) reasonOr(fallback string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.reason != "" {
		return s.reason
	}
	return fallback
}

func (s *browserSession) snapshot() (string, int, int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.reason, s.exitCode, s.bytes
}

func actorOf(r *http.Request) string {
	return approval.ActorFrom(r.Context())
}

func resetTimer(t *time.Timer, d time.Duration) {
	if !t.Stop() {
		select {
		case <-t.C:
		default:
		}
	}
	t.Reset(d)
}
