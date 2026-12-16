package nodehub

// P8-3 panel side of the cross-host tunnel. The agent dials /agent/tunnel
// outbound with its nct_ credential; this file authenticates that credential
// against the registry, binds the socket to the node the credential belongs to
// and keeps at most one live tunnel per NodeID. The per-connection frame state
// machine lives in tunnel_conn.go and one exchange in tunnel_stream.go.
//
// NodeID is never read from the client: there is no Hello on this route and no
// query parameter, so the only identity is the one the verified credential
// resolves to. A reconnect replaces the old socket, and an invalid, revoked,
// expired or retired credential is refused before the WebSocket upgrade.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	"saopanel/internal/tunnel"
)

const (
	// Tunnel stream defaults. A stream is a whole upload or download, so the
	// byte cap is per stream, not per frame: frames stay at tunnel.MaxFramePayload.
	defaultTunnelMaxStreams     = 16
	defaultTunnelMaxStreamBytes = int64(8 << 30)
	defaultTunnelIdleTimeout    = 2 * time.Minute
	defaultTunnelTotalTimeout   = 4 * time.Hour
	defaultTunnelConnIdle       = 5 * time.Minute
	defaultTunnelPingEvery      = 30 * time.Second

	tunnelWriteTimeout = 10 * time.Second
	// tunnelFrameQueue bounds how far one fast stream runs ahead of the socket.
	tunnelFrameQueue = 64
	// tunnelDeadLimit bounds the ids remembered after a local termination.
	tunnelDeadLimit = 256
	// tunnelBodyChunk is the read size for a stream body. It stays well below
	// tunnel.MaxFramePayload so one slow frame never monopolizes the writer.
	tunnelBodyChunk = 64 << 10
)

// Tunnel route errors. The transport-dependent ones are transport faults; a
// request the tunnel itself refuses is a panel bug, never a node answer.
var (
	// ErrTunnelUnavailable means the node has no live tunnel connection.
	ErrTunnelUnavailable = errors.New("nodehub: no live tunnel for the node")
	// ErrTunnelBusy means the node's tunnel is at its concurrent stream limit.
	ErrTunnelBusy = errors.New("nodehub: tunnel stream limit reached")
	// ErrTunnelTooLarge means a declared body exceeds the per-stream cap.
	ErrTunnelTooLarge = errors.New("nodehub: tunnel stream exceeds its byte limit")
)

// TunnelOptions configures the panel tunnel endpoint.
type TunnelOptions struct {
	Logger *slog.Logger
	// Registry is the durable node table credentials are verified against. A
	// nil registry disables the route: no node can ever be bound.
	Registry *Registry
	// Upgrader overrides the WebSocket upgrader (tests pin the handshake).
	Upgrader *websocket.Upgrader
	// MaxStreams bounds concurrent exchanges per connection; zero keeps the
	// default and a negative value disables the limit.
	MaxStreams int
	// MaxStreamBytes bounds one stream in either direction (default 8 GiB);
	// a negative value disables the limit.
	MaxStreamBytes int64
	// IdleTimeout aborts a stream with no frame activity in either direction.
	IdleTimeout time.Duration
	// TotalTimeout bounds one whole stream.
	TotalTimeout time.Duration
	// ConnIdle closes a connection that has been silent this long.
	ConnIdle time.Duration
	// PingEvery is how often the panel pings; the agent's read deadline and NAT
	// mappings depend on the traffic. Zero keeps the default.
	PingEvery time.Duration
}

// TunnelHub owns the live tunnel connections, one per NodeID.
type TunnelHub struct {
	log      *slog.Logger
	registry *Registry
	up       websocket.Upgrader
	max      int
	maxBytes int64
	idle     time.Duration
	total    time.Duration
	connIdle time.Duration
	ping     time.Duration

	mu    sync.RWMutex
	conns map[string]*tunnelConn
	// everTunneled is the in-process record of nodes that have established a
	// tunnel at least once. It is the immediate half of TunnelRequired; the
	// durable half is nodes.api_transport, written by noteTunnel.
	everTunneled map[string]bool
}

// NewTunnelHub builds the endpoint. It starts nothing and trusts no node.
func NewTunnelHub(o TunnelOptions) *TunnelHub {
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	switch {
	case o.MaxStreams == 0:
		o.MaxStreams = defaultTunnelMaxStreams
	case o.MaxStreams < 0:
		o.MaxStreams = 0
	}
	switch {
	case o.MaxStreamBytes == 0:
		o.MaxStreamBytes = defaultTunnelMaxStreamBytes
	case o.MaxStreamBytes < 0:
		o.MaxStreamBytes = 0
	}
	if o.IdleTimeout <= 0 {
		o.IdleTimeout = defaultTunnelIdleTimeout
	}
	if o.TotalTimeout <= 0 {
		o.TotalTimeout = defaultTunnelTotalTimeout
	}
	if o.ConnIdle <= 0 {
		o.ConnIdle = defaultTunnelConnIdle
	}
	if o.PingEvery <= 0 {
		o.PingEvery = defaultTunnelPingEvery
	}
	h := &TunnelHub{
		log:      o.Logger,
		registry: o.Registry,
		max:      o.MaxStreams,
		maxBytes: o.MaxStreamBytes,
		idle:     o.IdleTimeout,
		total:    o.TotalTimeout,
		connIdle: o.ConnIdle,
		ping:     o.PingEvery,
		conns:    make(map[string]*tunnelConn),

		everTunneled: make(map[string]bool),
	}
	h.up = websocket.Upgrader{
		HandshakeTimeout: handshakeTimeout,
		ReadBufferSize:   1024,
		WriteBufferSize:  1024,
		CheckOrigin:      checkOrigin,
	}
	if o.Upgrader != nil {
		h.up = *o.Upgrader
	}
	return h
}

// HandleTunnel is the /agent/tunnel endpoint. It authenticates before the
// upgrade, binds the socket to the credential's node, replaces any older socket
// for that node and serves frames until the connection ends.
func (h *TunnelHub) HandleTunnel(w http.ResponseWriter, r *http.Request) {
	if h == nil || h.registry == nil {
		writeTunnelRejection(w, http.StatusServiceUnavailable, "tunnel_disabled",
			"the agent tunnel endpoint is not wired")
		return
	}
	nodeID, err := h.authenticate(r)
	if err != nil {
		h.log.Warn("agent tunnel rejected", "remote", r.RemoteAddr, "err", err)
		writeTunnelRejection(w, http.StatusUnauthorized, "unauthenticated",
			"invalid node credential")
		return
	}
	conn, err := h.up.Upgrade(w, r, nil)
	if err != nil {
		h.log.Warn("agent tunnel upgrade failed", "node", nodeID, "remote", r.RemoteAddr, "err", err)
		return
	}
	// The upgrade is the proof this node is reachable over the tunnel. Record
	// it before the socket is served so a call racing the first connection can
	// never decide the node is loopback-only and fall back.
	h.noteTunnel(nodeID)
	tc := newTunnelConn(h, conn, nodeID)
	if old := h.register(tc); old != nil {
		h.log.Info("agent tunnel replaced", "node", nodeID)
		old.shutdown(ErrTunnelUnavailable)
	}
	h.log.Info("agent tunnel connected", "node", nodeID, "remote", r.RemoteAddr)
	tc.serve(r.Context())
	h.unregister(nodeID, tc)
	h.log.Info("agent tunnel disconnected", "node", nodeID)
}

// authenticate resolves the Bearer credential to its node. The shape check runs
// first so a malformed or panel-wide token never reaches the database; the row
// check then refuses a node that was retired or revoked after its credential was
// issued, because those states must not be reachable through any door.
func (h *TunnelHub) authenticate(r *http.Request) (string, error) {
	token := bearerToken(r)
	if token == "" {
		return "", errors.New("missing bearer credential")
	}
	if !credentialShape(token) {
		return "", errors.New("bearer is not a node credential")
	}
	c, err := h.registry.ResolveCredential(r.Context(), token)
	if err != nil {
		return "", err
	}
	rec, ok := h.registry.Get(c.NodeID)
	if !ok {
		return "", ErrNodeNotFound
	}
	if rec.Retired() {
		return "", fmt.Errorf("%w: status %s", ErrNodeRevoked, rec.Status)
	}
	return c.NodeID, nil
}

// writeTunnelRejection answers before the upgrade. A WebSocket cannot answer 401
// after the fact, so this is the only place the refusal is a status code.
func writeTunnelRejection(w http.ResponseWriter, status int, code, msg string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"ok":    false,
		"error": map[string]string{"code": code, "msg": msg},
	})
}

// register installs tc as the live tunnel of its node and returns the socket it
// replaced, if any. The swap happens under the lock so an old connection's
// shutdown can never remove the new entry.
func (h *TunnelHub) register(tc *tunnelConn) *tunnelConn {
	h.mu.Lock()
	old := h.conns[tc.nodeID]
	h.conns[tc.nodeID] = tc
	h.mu.Unlock()
	return old
}

// unregister removes tc only if it is still the live connection of the node.
func (h *TunnelHub) unregister(nodeID string, tc *tunnelConn) {
	h.mu.Lock()
	if h.conns[nodeID] == tc {
		delete(h.conns, nodeID)
	}
	h.mu.Unlock()
}

// Close ends the node's tunnel, if any. It is the administrative side effect of
// retire/revoke and is safe when the node has no tunnel.
func (h *TunnelHub) Close(nodeID string) {
	if h == nil {
		return
	}
	h.mu.RLock()
	tc := h.conns[nodeID]
	h.mu.RUnlock()
	if tc != nil {
		tc.shutdown(ErrTunnelUnavailable)
	}
}

// TunnelLive reports whether nodeID has a live tunnel connection.
func (h *TunnelHub) TunnelLive(nodeID string) bool {
	if h == nil {
		return false
	}
	h.mu.RLock()
	tc := h.conns[nodeID]
	h.mu.RUnlock()
	return tc != nil && tc.alive()
}

// OpenTunnel opens one multiplexed stream on the node's live tunnel. The caller
// streams the request body with StartBody and waits for RESPONSE with
// AwaitResponse.
func (h *TunnelHub) OpenTunnel(ctx context.Context, nodeID string, meta tunnel.RequestMeta) (*TunnelStream, error) {
	if h == nil {
		return nil, ErrTunnelUnavailable
	}
	h.mu.RLock()
	tc := h.conns[nodeID]
	h.mu.RUnlock()
	if tc == nil || !tc.alive() {
		return nil, ErrTunnelUnavailable
	}
	if h.maxBytes > 0 && meta.BodyLen > h.maxBytes {
		return nil, fmt.Errorf("%w: declared %d bytes exceeds %d",
			ErrTunnelTooLarge, meta.BodyLen, h.maxBytes)
	}
	return tc.openStream(ctx, meta)
}
