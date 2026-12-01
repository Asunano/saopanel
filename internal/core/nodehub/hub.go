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
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"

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
	// TerminalOpenTimeout bounds how long the panel waits for an agent to
	// allocate a PTY. Zero keeps the 10s default.
	TerminalOpenTimeout time.Duration
	Now                 func() time.Time
	Upgrader            *websocket.Upgrader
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
	terminalOpenTimeout time.Duration
	now                 func() time.Time
	up                  websocket.Upgrader
	seq                 atomic.Uint64
	termSeq             atomic.Uint64

	mu    sync.RWMutex
	nodes map[string]*node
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
		terminalOpenTimeout: o.TerminalOpenTimeout,
		now:                 o.Now,
		nodes:               make(map[string]*node),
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

// Heartbeat is the cadence dictated to agents in Welcome.
func (h *Hub) Heartbeat() time.Duration { return h.heartbeat }

// OfflineAfter is the staleness threshold for the "offline" verdict.
func (h *Hub) OfflineAfter() time.Duration { return h.offlineAfter }
