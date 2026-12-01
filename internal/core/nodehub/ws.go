package nodehub

import (
	"context"
	"crypto/subtle"
	"net/http"
	"strings"
	"time"

	"github.com/gorilla/websocket"

	"saopanel/internal/core/rt"
	"saopanel/pkg/protocol"
)

// checkOrigin accepts every origin: the node token is the only credential and
// it is verified before the upgrade. Browsers cannot set Authorization on a
// WebSocket handshake, so a browser is not a caller this endpoint serves.
func checkOrigin(*http.Request) bool { return true }

// HandleWS is the /agent endpoint: authenticate, handshake, then read frames
// until the socket ends. Each step lives in its own helper so a failure closes
// exactly one connection instead of unwinding a 90-line function.
func (h *Hub) HandleWS(w http.ResponseWriter, r *http.Request) {
	if !h.authorized(r) {
		h.log.Warn("agent rejected", "remote", r.RemoteAddr, "reason", "missing or wrong token")
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"ok":false,"error":{"code":"unauthenticated","msg":"invalid node token"}}`))
		return
	}

	conn, hello, ok := h.handshake(w, r)
	if !ok {
		return
	}

	sess := newSession(conn)
	rt.Go("nodehub.pump", func(context.Context) { sess.pump(h.log) })
	n := h.attach(hello, sess)
	h.log.Info("agent connected", "node", n.id, "name", n.name, "version", n.version, "remote", r.RemoteAddr)
	defer func() {
		h.detach(n.id, sess)
		sess.close()
		h.log.Info("agent disconnected", "node", n.id)
	}()

	sess.send(protocol.Frame{Type: protocol.TypeWelcome, Welcome: &protocol.Welcome{
		NodeID:       n.id,
		ServerTime:   h.now().Unix(),
		HeartbeatSec: int(h.heartbeat / time.Second),
		SampleSec:    int(h.sampleEvery / time.Second),
	}})
	rt.Go("nodehub.keepalive", func(context.Context) { sess.keepalive(h.heartbeat, h.log) })
	h.readLoop(conn, n.id, sess)
}

// handshake upgrades the request and validates the first frame. A bad hello is
// logged and the socket closed; the caller only sees ok=false.
func (h *Hub) handshake(w http.ResponseWriter, r *http.Request) (*websocket.Conn, *protocol.Hello, bool) {
	conn, err := h.up.Upgrade(w, r, nil)
	if err != nil {
		h.log.Warn("agent upgrade failed", "remote", r.RemoteAddr, "err", err)
		return nil, nil, false
	}

	conn.SetReadLimit(maxFrameSize)
	// Network deadlines use the wall clock; the injected clock only drives the
	// last_seen bookkeeping so tests can fast-forward liveness.
	conn.SetReadDeadline(time.Now().Add(handshakeTimeout))
	var frame protocol.Frame
	if err := conn.ReadJSON(&frame); err != nil {
		h.log.Warn("agent handshake read", "remote", r.RemoteAddr, "err", err)
		conn.Close()
		return nil, nil, false
	}
	if frame.Type != protocol.TypeHello || frame.Hello == nil || frame.Hello.NodeID == "" {
		h.log.Warn("agent handshake: bad hello", "remote", r.RemoteAddr, "type", frame.Type)
		conn.Close()
		return nil, nil, false
	}
	hello := frame.Hello
	if hello.Protocol != protocol.Version {
		_ = conn.WriteJSON(protocol.Frame{Type: protocol.TypeWelcome, Error: "protocol mismatch"})
		h.log.Warn("agent protocol mismatch", "node", hello.NodeID, "got", hello.Protocol, "want", protocol.Version)
		conn.Close()
		return nil, nil, false
	}
	return conn, hello, true
}

// readLoop consumes frames until the connection ends. Unknown frames are
// ignored so a newer agent never breaks an older panel.
func (h *Hub) readLoop(conn *websocket.Conn, id string, sess *session) {
	for {
		conn.SetReadDeadline(time.Now().Add(h.offlineAfter * 8))
		var f protocol.Frame
		if err := conn.ReadJSON(&f); err != nil {
			if !isNormalClose(err) {
				h.log.Debug("agent read ended", "node", id, "err", err)
			}
			return
		}
		switch f.Type {
		case protocol.TypeHeartbeat:
			h.touch(id, sess)
		case protocol.TypeSnapshot:
			if f.Snapshot != nil {
				h.store(id, sess, *f.Snapshot)
			}
		case protocol.TypeJobProgress:
			if f.JobProgress != nil {
				h.touch(id, sess)
				sess.resolveProgress(f.JobProgress.ID, *f.JobProgress)
			}
		case protocol.TypeJobLog:
			if f.JobLog != nil {
				h.touch(id, sess)
				sess.resolveLog(f.JobLog.ID, *f.JobLog)
			}
		case protocol.TypeJobResult:
			if f.JobResult != nil {
				h.touch(id, sess)
				sess.resolveJob(f.JobResult.ID, *f.JobResult)
			}
		case protocol.TypeToolResult:
			if f.ToolResult != nil {
				h.touch(id, sess)
				sess.resolve(f.ID, *f.ToolResult)
			}
		case protocol.TypeTerminalOpened:
			if f.TerminalOpened != nil {
				h.touch(id, sess)
				sess.resolveTerminalOpened(*f.TerminalOpened)
			}
		case protocol.TypeTerminalOutput:
			if f.TerminalOutput != nil {
				h.touch(id, sess)
				sess.resolveTerminalOutput(*f.TerminalOutput)
			}
		case protocol.TypeTerminalExit:
			if f.TerminalExit != nil {
				h.touch(id, sess)
				sess.resolveTerminalExit(*f.TerminalExit)
			}
		case protocol.TypeTerminalError:
			if f.TerminalError != nil {
				h.touch(id, sess)
				sess.resolveTerminalError(*f.TerminalError)
			}
		}
	}
}

func (h *Hub) authorized(r *http.Request) bool {
	auth := r.Header.Get("Authorization")
	const prefix = "bearer "
	if len(auth) <= len(prefix) || !strings.EqualFold(auth[:len(prefix)], prefix) {
		return false
	}
	got := strings.TrimSpace(auth[len(prefix):])
	if h.devToken != "" && constantEq(got, h.devToken) {
		return true
	}
	return h.token != "" && constantEq(got, h.token)
}

func constantEq(a, b string) bool {
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

func isNormalClose(err error) bool {
	return websocket.IsCloseError(err, websocket.CloseNormalClosure, websocket.CloseGoingAway, websocket.CloseNoStatusReceived)
}
