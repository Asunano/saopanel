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
package nodehub

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"

	"saopanel/internal/core/registry"
	"saopanel/pkg/protocol"
	"saopanel/pkg/tool"
)

// CodeNodeOffline mirrors invoke.CodeNodeOffline (01 §4.6). Duplicated as a
// literal so core/nodehub does not depend on the dispatcher package.
const CodeNodeOffline = "node_offline"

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
	Now        func() time.Time
	Upgrader   *websocket.Upgrader
}

// Hub owns every connected node.
type Hub struct {
	log          *slog.Logger
	token        string
	devToken     string
	heartbeat    time.Duration
	offlineAfter time.Duration
	sampleEvery  time.Duration
	ringPoints   int
	now          func() time.Time
	up           websocket.Upgrader
	seq          atomic.Uint64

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
	h := &Hub{
		log:          o.Logger,
		token:        o.Token,
		devToken:     o.DevToken,
		heartbeat:    o.Heartbeat,
		offlineAfter: o.OfflineAfter,
		sampleEvery:  o.SampleEvery,
		ringPoints:   o.RingPoints,
		now:          o.Now,
		nodes:        make(map[string]*node),
	}
	h.up = websocket.Upgrader{
		HandshakeTimeout: handshakeTimeout,
		ReadBufferSize:   1024,
		WriteBufferSize:  1024,
		// Agents do not send an Origin header; the token is the only credential
		// and it is checked before the upgrade, so no browser origin policy is
		// needed here. Browsers cannot set Authorization on a WS handshake.
		CheckOrigin: func(*http.Request) bool { return true },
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

// HandleWS is the /agent endpoint.
func (h *Hub) HandleWS(w http.ResponseWriter, r *http.Request) {
	if !h.authorized(r) {
		h.log.Warn("agent rejected", "remote", r.RemoteAddr, "reason", "missing or wrong token")
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"ok":false,"error":{"code":"unauthenticated","msg":"invalid node token"}}`))
		return
	}

	conn, err := h.up.Upgrade(w, r, nil)
	if err != nil {
		h.log.Warn("agent upgrade failed", "remote", r.RemoteAddr, "err", err)
		return
	}

	conn.SetReadLimit(maxFrameSize)
	// Network deadlines use the wall clock; the injected clock only drives the
	// last_seen bookkeeping so tests can fast-forward liveness.
	conn.SetReadDeadline(time.Now().Add(handshakeTimeout))
	var frame protocol.Frame
	if err := conn.ReadJSON(&frame); err != nil {
		h.log.Warn("agent handshake read", "remote", r.RemoteAddr, "err", err)
		conn.Close()
		return
	}
	if frame.Type != protocol.TypeHello || frame.Hello == nil || frame.Hello.NodeID == "" {
		h.log.Warn("agent handshake: bad hello", "remote", r.RemoteAddr, "type", frame.Type)
		conn.Close()
		return
	}
	hello := frame.Hello
	if hello.Protocol != protocol.Version {
		_ = conn.WriteJSON(protocol.Frame{Type: protocol.TypeWelcome, Error: "protocol mismatch"})
		h.log.Warn("agent protocol mismatch", "node", hello.NodeID, "got", hello.Protocol, "want", protocol.Version)
		conn.Close()
		return
	}

	sess := newSession(conn)
	go sess.pump(h.log)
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
	go sess.keepalive(h.heartbeat, h.log)

	for {
		conn.SetReadDeadline(time.Now().Add(h.offlineAfter * 8))
		var f protocol.Frame
		if err := conn.ReadJSON(&f); err != nil {
			if !isNormalClose(err) {
				h.log.Debug("agent read ended", "node", n.id, "err", err)
			}
			return
		}
		switch f.Type {
		case protocol.TypeHeartbeat:
			h.touch(n.id, sess)
		case protocol.TypeSnapshot:
			if f.Snapshot != nil {
				h.store(n.id, sess, *f.Snapshot)
			}
		case protocol.TypeToolResult:
			if f.ToolResult != nil {
				h.touch(n.id, sess)
				sess.resolve(f.ID, *f.ToolResult)
			}
		default:
			// Unknown frames are ignored so a newer agent never breaks an
			// older panel.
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

func (h *Hub) attach(hello *protocol.Hello, sess *session) *node {
	now := h.now()
	h.mu.Lock()
	n := h.nodes[hello.NodeID]
	if n == nil {
		n = &node{id: hello.NodeID}
		h.nodes[hello.NodeID] = n
	} else if n.sess != nil {
		// Reconnect before the old socket timed out: retire it so one node
		// never has two writers.
		old := n.sess
		n.sess = nil
		go old.close()
	}
	n.name = hello.Name
	n.os = hello.OS
	n.arch = hello.Arch
	n.version = hello.AgentVersion
	n.protocol = hello.Protocol
	n.connectedAt = now
	n.lastSeen = now
	n.sess = sess
	h.mu.Unlock()
	return n
}

func (h *Hub) detach(id string, sess *session) {
	h.mu.Lock()
	if n := h.nodes[id]; n != nil && n.sess == sess {
		n.sess = nil
	}
	h.mu.Unlock()
}

func (h *Hub) touch(id string, sess *session) {
	now := h.now()
	h.mu.Lock()
	if n := h.nodes[id]; n != nil && n.sess == sess {
		n.lastSeen = now
	}
	h.mu.Unlock()
}

func (h *Hub) store(id string, sess *session, snap protocol.Snapshot) {
	now := h.now()
	h.mu.Lock()
	if n := h.nodes[id]; n != nil && n.sess == sess {
		n.snapshot = snap
		n.hasSnapshot = true
		n.lastSeen = now
		if h.ringPoints > 0 {
			if n.ring == nil {
				n.ring = newSnapshotRing(h.ringPoints)
			}
			n.ring.add(snap)
		}
	}
	h.mu.Unlock()
}

func (h *Hub) statusLocked(n *node) string {
	if n.sess == nil {
		return "offline"
	}
	if h.now().Sub(n.lastSeen) > h.offlineAfter {
		return "offline"
	}
	return "online"
}

// NodeView is one row of GET /api/nodes.
type NodeView struct {
	ID           string             `json:"id"`
	Name         string             `json:"name"`
	Status       string             `json:"status"`
	OS           string             `json:"os"`
	Arch         string             `json:"arch"`
	AgentVersion string             `json:"agent_version"`
	Protocol     int                `json:"protocol"`
	ConnectedAt  time.Time          `json:"connected_at"`
	LastSeen     time.Time          `json:"last_seen"`
	LastSeenSec  float64            `json:"last_seen_sec"`
	Snapshot     *protocol.Snapshot `json:"snapshot,omitempty"`
}

// List returns every known node, ordered by name then id.
func (h *Hub) List() []NodeView {
	now := h.now()
	h.mu.RLock()
	out := make([]NodeView, 0, len(h.nodes))
	for _, n := range h.nodes {
		v := NodeView{
			ID:           n.id,
			Name:         n.name,
			Status:       h.statusLocked(n),
			OS:           n.os,
			Arch:         n.arch,
			AgentVersion: n.version,
			Protocol:     n.protocol,
			ConnectedAt:  n.connectedAt,
			LastSeen:     n.lastSeen,
			LastSeenSec:  now.Sub(n.lastSeen).Seconds(),
		}
		if n.hasSnapshot {
			snap := n.snapshot
			v.Snapshot = &snap
		}
		out = append(out, v)
	}
	h.mu.RUnlock()

	sort.Slice(out, func(i, j int) bool {
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// History returns the node's in-memory snapshots, oldest first. It is the
// data source the monitor module will chart in M1; M0 exposes no endpoint yet,
// but the bound (720 points) and the copy semantics are already enforced here.
func (h *Hub) History(id string) []protocol.Snapshot {
	h.mu.RLock()
	defer h.mu.RUnlock()
	if n := h.nodes[id]; n != nil {
		return n.ring.list()
	}
	return nil
}

// Call sends one tool call to the most recently active online node.
func (h *Hub) Call(ctx context.Context, name string, args json.RawMessage) (string, json.RawMessage, error) {
	id, sess, why := h.pick()
	if sess == nil {
		return "", nil, &LinkError{CodeName: CodeNodeOffline, Msg: why}
	}

	reqID := fmt.Sprintf("c%d", h.seq.Add(1))
	ch := make(chan protocol.ToolResult, 1)
	sess.expect(reqID, ch)
	defer sess.forget(reqID)

	if !sess.send(protocol.Frame{Type: protocol.TypeToolCall, ID: reqID, ToolCall: &protocol.ToolCall{
		Tool: name, Args: args,
	}}) {
		return id, nil, &LinkError{CodeName: CodeNodeOffline, Msg: "node link is closed"}
	}

	select {
	case <-ctx.Done():
		return id, nil, ctx.Err()
	case res := <-ch:
		if !res.OK {
			code := res.Code
			if code == "" {
				code = "internal"
			}
			return id, nil, &LinkError{CodeName: code, Msg: res.Msg}
		}
		return id, res.Data, nil
	}
}

// pick returns the session of the freshest node that is still online, plus a
// reason when there is none (so the AI gets "stale" rather than "missing").
func (h *Hub) pick() (string, *session, string) {
	now := h.now()
	h.mu.RLock()
	defer h.mu.RUnlock()

	var best *node
	var stale *node
	for _, n := range h.nodes {
		if n.sess == nil {
			continue
		}
		if now.Sub(n.lastSeen) > h.offlineAfter {
			if stale == nil || n.lastSeen.After(stale.lastSeen) {
				stale = n
			}
			continue
		}
		if best == nil || n.lastSeen.After(best.lastSeen) {
			best = n
		}
	}
	switch {
	case best != nil:
		return best.id, best.sess, ""
	case stale != nil:
		return stale.id, nil, fmt.Sprintf("node %s is offline (last seen %.0fs ago)",
			stale.name, now.Sub(stale.lastSeen).Seconds())
	default:
		return "", nil, "no node is connected"
	}
}

// Sweep closes sockets that have been silent far longer than the offline
// threshold, so a half-open TCP connection stops holding a slot forever.
func (h *Hub) Sweep() {
	limit := h.offlineAfter * sweepFactor
	now := h.now()

	var stale []*session
	h.mu.Lock()
	for _, n := range h.nodes {
		if n.sess != nil && now.Sub(n.lastSeen) > limit {
			stale = append(stale, n.sess)
			n.sess = nil
		}
	}
	h.mu.Unlock()

	for _, s := range stale {
		s.close()
	}
	if len(stale) > 0 {
		h.log.Info("closed stale agent sockets", "count", len(stale))
	}
}

// SweepLoop runs Sweep until ctx is cancelled.
func (h *Hub) SweepLoop(ctx context.Context) {
	t := time.NewTicker(h.heartbeat)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			h.Sweep()
		}
	}
}

// RegisterTools publishes the node-level tools into the registry under the
// "host" namespace (tools are always <namespace>.<verb>; "host" is the node
// itself, not a sidebar module).
func (h *Hub) RegisterTools(reg *registry.Registry) error {
	return reg.RegisterToolProvider("host", h.Tools()...)
}

// Tools is the node capability set available in M0-3.
func (h *Hub) Tools() []tool.Tool {
	return []tool.Tool{{
		Name:       "host.info",
		Title:      "节点主机信息",
		Desc:       "通过节点 agent 读取 /proc 的主机快照：CPU、内存、负载、磁盘、运行时长（只读、不 fork）",
		Risk:       tool.RiskRead,
		Idempotent: true,
		Timeout:    5 * time.Second,
		Call:       h.hostInfo,
	}}
}

// HostInfo is the host.info result: which node answered plus its snapshot.
type HostInfo struct {
	NodeID   string            `json:"node_id"`
	Snapshot protocol.Snapshot `json:"snapshot"`
}

func (h *Hub) hostInfo(ctx context.Context, args json.RawMessage) (any, error) {
	id, raw, err := h.Call(ctx, "host.info", args)
	if err != nil {
		return nil, err
	}
	var snap protocol.Snapshot
	if err := json.Unmarshal(raw, &snap); err != nil {
		return nil, fmt.Errorf("host.info: decode snapshot: %w", err)
	}
	return HostInfo{NodeID: id, Snapshot: snap}, nil
}

func isNormalClose(err error) bool {
	return websocket.IsCloseError(err, websocket.CloseNormalClosure, websocket.CloseGoingAway, websocket.CloseNoStatusReceived)
}
