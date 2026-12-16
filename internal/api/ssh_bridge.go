package api

// The bridge between one browser socket and one SSH PTY. It has the same
// timers and frames as the node terminal bridge in internal/modules/terminal;
// the difference is where the PTY lives, so the transport code is repeated
// rather than importing a module from the transport layer (rule 2).

import (
	"context"
	"encoding/base64"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	"saopanel/internal/core/audit"
	"saopanel/internal/core/rt"
	"saopanel/internal/core/sshtargets"
)

type sshBridge struct {
	conn *websocket.Conn
	sess *sshtargets.Session
	out  chan sshServerFrame

	done      chan struct{}
	writeDone chan struct{}
	finalDone chan struct{}
	activity  chan struct{}

	actor  string
	remote string
	cols   uint16
	rows   uint16
	start  time.Time

	once sync.Once
	mu   sync.Mutex

	reason   string
	exitCode int
}

func newSSHBridge(conn *websocket.Conn, sess *sshtargets.Session, actor, remote string,
	cols, rows uint16) *sshBridge {
	return &sshBridge{
		conn: conn, sess: sess, out: make(chan sshServerFrame, sshTerminalQueue),
		done: make(chan struct{}), writeDone: make(chan struct{}),
		finalDone: make(chan struct{}), activity: make(chan struct{}, 1),
		actor: actor, remote: remote, cols: cols, rows: rows, start: time.Now(),
	}
}

func (b *sshBridge) serve() {
	defer b.cleanup()
	b.conn.SetReadLimit(sshTerminalReadLimit)
	b.conn.SetReadDeadline(time.Now().Add(sshTerminalReadTTL))
	b.conn.SetPongHandler(func(string) error {
		return b.conn.SetReadDeadline(time.Now().Add(sshTerminalReadTTL))
	})
	rt.Go("api.ssh.terminal.write", func(context.Context) { b.writeLoop() })
	rt.Go("api.ssh.terminal.read", func(context.Context) { b.readLoop() })
	view := b.sess.View()
	b.auditOpen(view)
	if !b.enqueue(sshServerFrame{
		Type: "opened", User: view.User, Shell: "ssh", Target: view.Name,
		Root: view.User == "root", Cols: b.cols, Rows: b.rows,
	}) {
		return
	}
	b.eventLoop()
}

func (b *sshBridge) eventLoop() {
	idle := time.NewTimer(sshTerminalIdle)
	total := time.NewTimer(sshTerminalLifetime)
	defer idle.Stop()
	defer total.Stop()
	for {
		select {
		case <-b.done:
			return
		case <-b.activity:
			resetSSHTimer(idle, sshTerminalIdle)
		case <-idle.C:
			b.finish(sshServerFrame{Type: "exit", Reason: "idle_timeout"}, "idle_timeout")
			return
		case <-total.C:
			b.finish(sshServerFrame{Type: "exit", Reason: "lifetime_timeout"}, "lifetime_timeout")
			return
		case <-b.sess.Done():
			code, reason := b.sess.Exit()
			b.finish(sshServerFrame{Type: "exit", Reason: reason, ExitCode: code}, reason)
			return
		case ev := <-b.sess.Events():
			if ev.Type == "output" {
				if !b.enqueue(sshServerFrame{Type: "output", Data: ev.Data}) {
					return
				}
				b.touch()
				continue
			}
			if ev.Type == "exit" {
				b.finish(sshServerFrame{Type: "exit", Reason: ev.Reason, ExitCode: ev.Code}, ev.Reason)
				return
			}
		}
	}
}

func (b *sshBridge) readLoop() {
	for {
		var f sshClientFrame
		if err := b.conn.ReadJSON(&f); err != nil {
			b.finish(sshServerFrame{Type: "exit", Reason: "browser_disconnected"}, "browser_disconnected")
			return
		}
		_ = b.conn.SetReadDeadline(time.Now().Add(sshTerminalReadTTL))
		if !b.handleClientFrame(f) {
			return
		}
	}
}

func resetSSHTimer(t *time.Timer, d time.Duration) {
	if !t.Stop() {
		select {
		case <-t.C:
		default:
		}
	}
	t.Reset(d)
}

func (b *sshBridge) handleClientFrame(f sshClientFrame) bool {
	switch f.Type {
	case "input":
		data, err := base64.StdEncoding.DecodeString(f.Data)
		if err != nil || len(data) > sshTerminalInputMax {
			b.finish(sshServerFrame{Type: "error", Code: "terminal_input_invalid",
				Message: "invalid terminal input"}, "input_invalid")
			return false
		}
		if err := b.sess.Input(data); err != nil {
			b.finish(sshServerFrame{Type: "error", Code: "terminal_input_failed",
				Message: "the SSH terminal is closed"}, "input_failed")
			return false
		}
		b.touch()
	case "resize":
		if f.Cols == 0 || f.Rows == 0 || f.Cols > 1000 || f.Rows > 1000 {
			return true
		}
		_ = b.sess.Resize(f.Cols, f.Rows)
		b.touch()
	case "close":
		b.finish(sshServerFrame{Type: "exit", Reason: "client_closed"}, "client_closed")
		return false
	}
	return true
}

func (b *sshBridge) writeLoop() {
	ticker := time.NewTicker(sshTerminalPing)
	defer ticker.Stop()
	defer close(b.writeDone)
	for {
		select {
		case <-b.done:
			return
		case frame := <-b.out:
			b.conn.SetWriteDeadline(time.Now().Add(sshTerminalWriteTTL))
			last := frame.Type == "exit" || frame.Type == "error"
			if err := b.conn.WriteJSON(frame); err != nil {
				b.finish(sshServerFrame{}, "browser_write_failed")
				return
			}
			if last {
				_ = b.conn.WriteControl(websocket.CloseMessage,
					websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""),
					time.Now().Add(sshTerminalWriteTTL))
				close(b.finalDone)
				return
			}
		case <-ticker.C:
			if err := b.conn.WriteControl(websocket.PingMessage, nil,
				time.Now().Add(sshTerminalWriteTTL)); err != nil {
				b.finish(sshServerFrame{}, "browser_ping_failed")
				return
			}
		}
	}
}

func (b *sshBridge) enqueue(frame sshServerFrame) bool {
	select {
	case b.out <- frame:
		return true
	case <-b.done:
		return false
	case <-b.writeDone:
		return false
	}
}

func (b *sshBridge) finish(frame sshServerFrame, reason string) {
	b.once.Do(func() {
		b.setReason(reason, frame.ExitCode)
		b.sess.Close(reason)
		if frame.Type != "" {
			select {
			case b.out <- frame:
			case <-b.writeDone:
			case <-time.After(sshTerminalFinalWait):
			}
			select {
			case <-b.finalDone:
			case <-b.writeDone:
			case <-time.After(sshTerminalFinalWait):
			}
		}
		close(b.done)
		_ = b.conn.Close()
	})
}

func (b *sshBridge) cleanup() {
	_ = b.conn.Close()
	b.sess.Close(b.reasonOr("closed"))
	reason, code, bytes := b.snapshot()
	audit.Emit(context.Background(), audit.Event{
		Event: "ssh.terminal.close", Module: moduleSSH, Actor: b.actor,
		Extra: map[string]any{
			"target_id": b.sess.TargetID(), "session": b.sess.ID(),
			"user": b.sess.View().User, "reason": reason, "exit_code": code,
			"bytes": bytes, "remote": b.remote,
			"duration_ms": time.Since(b.start).Milliseconds(),
		},
	})
}

func (b *sshBridge) auditOpen(view sshtargets.View) {
	audit.Emit(context.Background(), audit.Event{
		Event: "ssh.terminal.open", Module: moduleSSH, Actor: b.actor,
		Extra: map[string]any{
			"target_id": view.ID, "session": b.sess.ID(), "name": view.Name,
			"host": view.Host, "user": view.User, "port": view.Port,
			"remote": b.remote,
		},
	})
}

func (b *sshBridge) touch() {
	select {
	case b.activity <- struct{}{}:
	default:
	}
}

func (b *sshBridge) setReason(reason string, code int) {
	b.mu.Lock()
	if b.reason == "" {
		b.reason = reason
	}
	if code != 0 {
		b.exitCode = code
	}
	b.mu.Unlock()
}

func (b *sshBridge) reasonOr(fallback string) string {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.reason != "" {
		return b.reason
	}
	return fallback
}

func (b *sshBridge) snapshot() (string, int, int64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.reason, b.exitCode, b.sess.ByteCount()
}
