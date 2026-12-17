package nodehub

import (
	"context"
	"crypto/subtle"
	"encoding/base64"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/gorilla/websocket"

	"saopanel/internal/core/rt"
	"saopanel/pkg/protocol"
)

// closeUnauthorizedCode is the application close code for "the credential does
// not belong to the node in this Hello". A WebSocket cannot answer 403 after
// the upgrade, so the refusal travels as a close frame instead.
const closeUnauthorizedCode = 4401

// authMode records which credential opened the socket, because the steps that
// remain after the Hello differ: an nct_ only needs binding, an enr_ must be
// consumed and then replaced by a freshly issued nct_ in Welcome.
type authMode int

const (
	authNone authMode = iota
	authPanelToken
	authNodeCredential
	authEnrollment
)

// checkOrigin accepts every origin: the only credentials are the panel token
// and the per-node nct_ secret, and neither is a browser ambient credential.
// Browsers cannot set Authorization on a WebSocket handshake, so a browser is
// not a caller this endpoint serves.
func checkOrigin(*http.Request) bool { return true }

// remoteIP strips the ephemeral port from RemoteAddr. last_seen_ip is a display
// fact, so a parse failure falls back to the raw string rather than dropping it.
func remoteIP(r *http.Request) string {
	addr := strings.TrimSpace(r.RemoteAddr)
	if host, _, err := net.SplitHostPort(addr); err == nil {
		return host
	}
	return addr
}

// HandleWS is the /agent endpoint: authenticate, handshake, bind the credential
// to the node that said Hello, then read frames until the socket ends. Each step
// lives in its own helper so a failure closes exactly one connection instead of
// unwinding a 90-line function.
func (h *Hub) HandleWS(w http.ResponseWriter, r *http.Request) {
	mode, ok := h.authorized(r)
	if !ok {
		h.rejectHTTP(w, r)
		return
	}

	conn, hello, ok := h.handshake(w, r)
	if !ok {
		return
	}

	if !h.postHelloAuth(mode, r, hello) {
		// The socket is already upgraded: refuse with a close frame and never
		// attach, so a stolen credential cannot open a node session.
		closeUnauthorized(conn)
		return
	}

	sess := newSession(conn)
	rt.Go("nodehub.pump", func(context.Context) { sess.pump(h.log) })
	n, err := h.attach(hello, sess, remoteIP(r))
	if err != nil {
		// A retired/revoked row is a permanent refusal, not a transient error:
		// log it with the reason and close instead of accepting frames.
		h.log.Warn("agent rejected", "node", hello.NodeID, "remote", r.RemoteAddr, "err", err)
		sess.close()
		return
	}
	credential, err := h.enrollmentCredential(mode, n.id)
	if err != nil {
		h.log.Error("agent credential issue failed", "node", n.id, "err", err)
		h.detach(n.id, sess)
		sess.close()
		return
	}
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
		Tiny:         h.tiny,
		MirrorMode:   h.mirrorMode,
		Credential:   credential,
	}})
	rt.Go("nodehub.keepalive", func(context.Context) { sess.keepalive(h.heartbeat, h.log) })
	h.readLoop(conn, n.id, sess)
}

// rejectHTTP refuses a request before the upgrade. A WebSocket cannot answer
// 401 after the fact, so this is the only place that response is written.
func (h *Hub) rejectHTTP(w http.ResponseWriter, r *http.Request) {
	h.log.Warn("agent rejected", "remote", r.RemoteAddr, "reason", "missing or wrong token")
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusUnauthorized)
	_, _ = w.Write([]byte(`{"ok":false,"error":{"code":"unauthenticated","msg":"invalid node token"}}`))
}

// postHelloAuth verifies what could only be checked after the Hello named the
// node. An nct_ must belong to that id; an enr_ must be live and bound to it,
// and is consumed here so a replay can never reach attach.
func (h *Hub) postHelloAuth(mode authMode, r *http.Request, hello *protocol.Hello) bool {
	switch mode {
	case authNodeCredential:
		return h.bindCredential(r, hello)
	case authEnrollment:
		if _, err := h.registry.ConsumeEnrollment(context.Background(), bearerToken(r), hello.NodeID, remoteIP(r)); err != nil {
			h.log.Warn("agent enrollment rejected", "node", hello.NodeID, "remote", r.RemoteAddr, "err", err)
			return false
		}
		return true
	default:
		return true
	}
}

// enrollmentCredential mints the first nct_ after an enr_ handshake and
// projects it onto the node row. Only the enrollment path issues a secret: an
// nct_ dial already proved the credential it holds.
func (h *Hub) enrollmentCredential(mode authMode, nodeID string) (string, error) {
	if mode != authEnrollment {
		return "", nil
	}
	token, c, err := h.registry.IssueCredential(context.Background(), nodeID)
	if err != nil {
		return "", err
	}
	if err := h.registry.SetNodeCredential(context.Background(), nodeID, c.Hash, c.Prefix, c.Epoch, NodeStatusActive, c.IssuedAt); err != nil {
		return "", err
	}
	if err := h.registry.SetNodeMode(context.Background(), nodeID, "native"); err != nil {
		return "", err
	}
	return token, nil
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

// authorized decides whether a request may reach the WebSocket upgrade. Three
// credentials are accepted:
//
//   - the panel-wide token (or the dev token), which grants every node;
//   - a per-node nct_ credential, which only proves its shape here. It is bound
//     to a node_id after Hello, because the node_id is the node's own claim and
//     must not be trusted before the secret is verified against it;
//   - an enr_ enrollment token, which is consumed after the Hello pins it to a
//     node id, then replaced by a fresh nct_ in Welcome.
//
// The mode reports which steps remain after the Hello. A node credential or
// enrollment without a registry has nothing to bind against, so it is refused
// before the upgrade rather than handing out a socket that can never attach.
func (h *Hub) authorized(r *http.Request) (authMode, bool) {
	got := bearerToken(r)
	if got == "" {
		return authNone, false
	}
	if h.devToken != "" && constantEq(got, h.devToken) {
		return authPanelToken, true
	}
	if h.token != "" && constantEq(got, h.token) {
		return authPanelToken, true
	}
	if h.registry == nil {
		return authNone, false
	}
	switch {
	case credentialShape(got):
		return authNodeCredential, true
	case enrollmentShape(got):
		return authEnrollment, true
	default:
		return authNone, false
	}
}

// bearerToken extracts the Bearer scheme case-insensitively and returns "" when
// the header is absent or uses another scheme.
func bearerToken(r *http.Request) string {
	auth := r.Header.Get("Authorization")
	const prefix = "bearer "
	if len(auth) <= len(prefix) || !strings.EqualFold(auth[:len(prefix)], prefix) {
		return ""
	}
	return strings.TrimSpace(auth[len(prefix):])
}

// credentialShape is the pre-authentication test for nct_ tokens, and
// enrollmentShape the same test for enr_ tokens: scheme plus a body that
// decodes to exactly one secret's worth of bytes. Neither says anything about
// whether the secret exists, is current or belongs to a node; ConsumeEnrollment
// and VerifyCredential answer those once the Hello names the node.
func credentialShape(token string) bool { return identityShape(token, credentialScheme) }

func enrollmentShape(token string) bool { return identityShape(token, enrollScheme) }

func identityShape(token, scheme string) bool {
	if !strings.HasPrefix(token, scheme) {
		return false
	}
	raw, err := base64.RawURLEncoding.DecodeString(token[len(scheme):])
	return err == nil && len(raw) == identitySecretLen
}

// bindCredential finishes the nct_ authentication: the presented secret must be
// a live credential of the node whose Hello just arrived. A mismatch, a revoked
// generation and an unknown secret all end the same way, so a stolen token
// cannot be probed against other node ids.
func (h *Hub) bindCredential(r *http.Request, hello *protocol.Hello) bool {
	token := bearerToken(r)
	if !credentialShape(token) {
		return true // panel token: nothing to bind
	}
	if h.registry == nil {
		h.log.Warn("agent credential rejected", "node", hello.NodeID, "reason", "registry disabled")
		return false
	}
	c, err := h.registry.VerifyCredential(context.Background(), token, hello.NodeID)
	if err != nil {
		h.log.Warn("agent credential rejected", "node", hello.NodeID, "remote", r.RemoteAddr, "err", err)
		return false
	}
	h.log.Debug("agent credential verified", "node", c.NodeID, "epoch", c.Epoch, "status", c.Status)
	return true
}

// closeUnauthorized ends a socket that passed the upgrade but failed to bind
// its credential to the Hello.
func closeUnauthorized(conn *websocket.Conn) {
	_ = conn.WriteControl(websocket.CloseMessage,
		websocket.FormatCloseMessage(closeUnauthorizedCode, "invalid node credential"),
		time.Now().Add(writeTimeout))
	conn.Close()
}

func constantEq(a, b string) bool {
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

func isNormalClose(err error) bool {
	return websocket.IsCloseError(err, websocket.CloseNormalClosure, websocket.CloseGoingAway, websocket.CloseNoStatusReceived)
}
