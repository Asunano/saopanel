// Package nodehub is the panel side of the agent link: it terminates /agent,
// authenticates nodes, tracks last_seen and routes tool calls to the node that
// owns them.
//
// It is deliberately the only place that knows a node exists. Modules ask the
// hub through a registered tool (host.info) and never touch a WebSocket, so the
// transport stays swappable and the AI sees tools like any other.
//
// Liveness rule (01 §4.9 / 05 §M0-3): a node is online while its last frame is
// younger than OfflineAfter. That survives a frozen process — a SIGSTOPped
// agent keeps its TCP socket, so "connected" is not evidence of life.
//
// The package is split by role: this file owns the types and construction,
// ws.go the WebSocket door, roster.go the node table, call.go tool routing.
package nodehub

import (
	"context"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"

	"saopanel/internal/core/mirror"
	"saopanel/pkg/protocol"
)

// CodeNodeOffline is the wire code for "the link went away". It lives in the
// protocol package because the job queue needs the same spelling to decide a
// job's fate without importing the hub.
const CodeNodeOffline = protocol.CodeNodeOffline

const (
	defaultHeartbeat    = 10 * time.Second
	defaultOfflineAfter = 30 * time.Second
	handshakeTimeout    = 10 * time.Second
	writeTimeout        = 10 * time.Second
	maxFrameSize        = 1 << 20
	// sweepFactor: drop the socket after OfflineAfter×this of silence. Keeping
	// it longer than the offline threshold lets a short freeze (SIGSTOP, host
	// suspend) recover without a reconnect.
	sweepFactor = 8
)

// LinkError is a failed tool call with an invoke-compatible code.
//
// The field is CodeName rather than Code because invoke discovers the code
// through the `interface{ Code() string }` method (01 §4.6).
type LinkError struct {
	CodeName string
	Msg      string
}

func (e *LinkError) Error() string { return e.Msg }

// Code is the machine-readable code for the invoke envelope.
func (e *LinkError) Code() string { return e.CodeName }

// Options configures a Hub.
type Options struct {
	Logger       *slog.Logger
	Token        string // node token from <data>/agent.token
	DevToken     string // extra token accepted in dev builds ("dev")
	Heartbeat    time.Duration
	OfflineAfter time.Duration
	// SampleEvery is dictated to agents in Welcome and is the expected spacing
	// of their snapshots (05 §M0-5: 60s in the tiny profile).
	SampleEvery time.Duration
	// RingPoints caps the per-node in-memory snapshot ring (01 §1.2: 720).
	// Zero keeps the default; negative disables the ring.
	RingPoints int
	// Tiny tells agents to use the low-memory profile in Welcome.
	Tiny bool
	// MirrorMode is dictated to agents in Welcome: "auto" (direct first, then
	// mirrors), "direct" or "mirror". Empty defaults to auto.
	MirrorMode string
	// TerminalOpenTimeout bounds how long the panel waits for an agent to
	// allocate a PTY. Zero keeps the 10s default.
	TerminalOpenTimeout time.Duration
	// Registry is the durable node table. A nil registry keeps the hub in
	// memory-only mode (tests and dev builds); production always passes one.
	Registry *Registry
	// Tunnels is the P8-3 data-plane endpoint. When set, retiring or revoking a
	// node also closes its live tunnel, so the durable state and the wire agree.
	Tunnels  *TunnelHub
	Now      func() time.Time
	Upgrader *websocket.Upgrader
}

// Hub owns every connected node.
type Hub struct {
	log                 *slog.Logger
	token               string
	devToken            string
	heartbeat           time.Duration
	offlineAfter        time.Duration
	sampleEvery         time.Duration
	ringPoints          int
	tiny                bool
	mirrorMode          string
	terminalOpenTimeout time.Duration
	registry            *Registry
	tunnels             *TunnelHub
	now                 func() time.Time
	up                  websocket.Upgrader
	seq                 atomic.Uint64
	termSeq             atomic.Uint64

	mu    sync.RWMutex
	nodes map[string]*node
	// apiAddrs is the self-reported loopback agent API base URL per node. It is
	// deliberately memory-only: panel restart loses it until the agent
	// reconnects, and a disconnected node must not expose a stale proxy target.
	apiAddrs map[string]string
}

type node struct {
	id          string
	name        string
	os          string
	arch        string
	version     string
	protocol    int
	connectedAt time.Time
	lastSeen    time.Time
	snapshot    protocol.Snapshot
	hasSnapshot bool
	ring        *snapshotRing
	sess        *session
	// lastSeenPersist is the throttle clock for the DB write: at most one
	// last_seen UPDATE per node per lastSeenWriteEvery.
	lastSeenPersist time.Time
}

// New builds a hub. No node is trusted until it presents the token.
func New(o Options) *Hub {
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	if o.Heartbeat <= 0 {
		o.Heartbeat = defaultHeartbeat
	}
	if o.OfflineAfter <= 0 {
		o.OfflineAfter = defaultOfflineAfter
	}
	if o.SampleEvery <= 0 {
		o.SampleEvery = o.Heartbeat
	}
	switch {
	case o.RingPoints == 0:
		o.RingPoints = 720
	case o.RingPoints < 0:
		o.RingPoints = 0
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.TerminalOpenTimeout <= 0 {
		o.TerminalOpenTimeout = defaultOpenTimeout
	}
	h := &Hub{
		log:                 o.Logger,
		token:               o.Token,
		devToken:            o.DevToken,
		heartbeat:           o.Heartbeat,
		offlineAfter:        o.OfflineAfter,
		sampleEvery:         o.SampleEvery,
		ringPoints:          o.RingPoints,
		tiny:                o.Tiny,
		mirrorMode:          mirror.ModeOrDefault(o.MirrorMode),
		terminalOpenTimeout: o.TerminalOpenTimeout,
		registry:            o.Registry,
		tunnels:             o.Tunnels,
		now:                 o.Now,
		nodes:               make(map[string]*node),
		apiAddrs:            make(map[string]string),
	}
	h.up = websocket.Upgrader{
		HandshakeTimeout: handshakeTimeout,
		ReadBufferSize:   1024,
		WriteBufferSize:  1024,
		// Agents do not send an Origin header; the token is the only credential
		// and it is checked before the upgrade, so no browser origin policy is
		// needed here. Browsers cannot set Authorization on a WS handshake.
		CheckOrigin: checkOrigin,
	}
	if o.Upgrader != nil {
		h.up = *o.Upgrader
	}
	return h
}

// lastSeenWriteEvery is the minimum spacing of the durable last_seen UPDATE.
// Heartbeats arrive every defaultHeartbeat (10s), so the DB sees at most one
// write per node per interval while the in-memory clock moves on every frame.
const lastSeenWriteEvery = 10 * time.Second

// HomeNodeID reports the persisted home node while it is still live.
func (h *Hub) HomeNodeID() (string, bool) {
	if h == nil || h.registry == nil {
		return "", false
	}
	return h.registry.HomeID()
}

// SetHomeNode persists the home node; "" clears it. Validation lives in the
// registry so the API, the hub and future compatibility paths agree.
func (h *Hub) SetHomeNode(id string) error {
	if h == nil || h.registry == nil {
		return ErrRegistryDisabled
	}
	return h.registry.SetHome(context.Background(), id)
}

// AgentAPIAddr returns the loopback agent HTTP base URL learned from the last
// Hello. It exists only while the node has a live session: a stale address
// after a disconnect would send a proxy to a port that may now belong to
// something else.
func (h *Hub) AgentAPIAddr(id string) (string, bool) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	if n, ok := h.nodes[id]; ok && n.sess != nil && h.statusLocked(n) == "online" {
		if addr, ok := h.apiAddrs[id]; ok && addr != "" {
			return addr, true
		}
	}
	if h.registry != nil {
		return h.registry.AgentAPIAddr(id)
	}
	return "", false
}

// DropNode closes the live socket and forgets its agent API address. The
// durable row is untouched; DELETE has already marked it retired before this
// runs, so the agent's automatic reconnect is rejected by the Hello gate.
func (h *Hub) DropNode(id string) {
	h.mu.Lock()
	var sess *session
	if n := h.nodes[id]; n != nil {
		sess = n.sess
		n.sess = nil
	}
	delete(h.apiAddrs, id)
	h.mu.Unlock()
	if h.tunnels != nil {
		h.tunnels.Close(id)
	}
	if h.registry != nil {
		_ = h.registry.DeleteAgentAPIAddr(context.Background(), id)
	}
	if sess != nil {
		sess.close()
	}
}

// CreateNode reserves a pending/native placeholder row.
func (h *Hub) CreateNode(ctx context.Context, in CreateInput) (NodeRecord, error) {
	if h == nil || h.registry == nil {
		return NodeRecord{}, ErrRegistryDisabled
	}
	return h.registry.Create(ctx, in)
}

// SetAPITransport persists the operator's desired data-plane choice. It is the
// hub's thin forwarding of Registry.SetAPITransport: routing reads the same
// validated row, and the API never writes nodes.api_transport directly.
func (h *Hub) SetAPITransport(ctx context.Context, nodeID, transport string) error {
	if h == nil || h.registry == nil {
		return ErrRegistryDisabled
	}
	return h.registry.SetAPITransport(ctx, nodeID, transport)
}

// RetireNode marks the row retired and closes any live session.
func (h *Hub) RetireNode(ctx context.Context, id string) error {
	if h == nil || h.registry == nil {
		return ErrRegistryDisabled
	}
	if err := h.registry.Retire(ctx, id); err != nil {
		return err
	}
	h.DropNode(id)
	return nil
}

// View returns the merged projection of one node, or false if it is unknown.
func (h *Hub) View(id string) (NodeView, bool) {
	for _, v := range h.List() {
		if v.ID == id {
			return v, true
		}
	}
	return NodeView{}, false
}

// Heartbeat is the cadence dictated to agents in Welcome.
func (h *Hub) Heartbeat() time.Duration { return h.heartbeat }

// OfflineAfter is the staleness threshold for the "offline" verdict.
func (h *Hub) OfflineAfter() time.Duration { return h.offlineAfter }
