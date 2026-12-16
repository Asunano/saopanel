package nodehub

import (
	"context"
	"sort"
	"strings"
	"time"

	"saopanel/internal/core/rt"
	"saopanel/pkg/protocol"
)

// This file owns the node table: who is connected, how fresh their last frame
// is, and what history the panel keeps in memory.

func (h *Hub) attach(hello *protocol.Hello, sess *session, remoteIP string) (*node, error) {
	persistAt := h.now()
	if h.registry != nil {
		// The durable row is written before the node becomes visible in memory.
		// A retired/revoked row must reject the connection outright: closing the
		// socket is not enough because the agent reconnects automatically.
		rec, err := h.registry.AttachHello(context.Background(), hello, remoteIP)
		if err != nil {
			return nil, err
		}
		// A reconnect inside the 10s budget kept the old DB timestamp; the next
		// heartbeat must count from that timestamp, not from this Hello.
		if t := rec.LastSeenTime(); !t.IsZero() && t.Before(persistAt) {
			persistAt = t
		}
	}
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
		rt.Go("nodehub.retire", func(context.Context) { old.close() })
	}
	n.name = hello.Name
	n.os = hello.OS
	n.arch = hello.Arch
	n.version = hello.AgentVersion
	n.protocol = hello.Protocol
	n.connectedAt = now
	n.lastSeen = now
	n.lastSeenPersist = persistAt
	n.sess = sess
	if addr, ok := NormalizeAPIAddr(hello.APIAddr); ok {
		h.apiAddrs[hello.NodeID] = addr
		h.persistAPIAddr(hello.NodeID, addr)
	} else {
		if strings.TrimSpace(hello.APIAddr) != "" {
			h.log.Warn("ignored invalid agent api address",
				"node", hello.NodeID, "api_addr", hello.APIAddr)
		}
		delete(h.apiAddrs, hello.NodeID)
	}
	h.mu.Unlock()

	// Single-node deployments need a home without an operator step; the
	// registry only acts when exactly one non-retired row exists.
	if h.registry != nil {
		h.registry.MaybeAutoHome(context.Background(), hello.NodeID)
	}
	return n, nil
}

func (h *Hub) detach(id string, sess *session) {
	h.mu.Lock()
	if n := h.nodes[id]; n != nil && n.sess == sess {
		n.sess = nil
		delete(h.apiAddrs, id)
	}
	h.mu.Unlock()
}

func (h *Hub) touch(id string, sess *session) {
	now := h.now()
	persist := false
	h.mu.Lock()
	if n := h.nodes[id]; n != nil && n.sess == sess {
		n.lastSeen = now
		if h.registry != nil && now.Sub(n.lastSeenPersist) >= lastSeenWriteEvery {
			n.lastSeenPersist = now
			persist = true
		}
	}
	h.mu.Unlock()
	if persist {
		if err := h.registry.TouchLastSeen(context.Background(), id, now); err != nil {
			h.log.Warn("persist node last_seen failed", "node", id, "err", err)
		}
	}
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
//
// status/presence are both the live online|offline verdict; status is kept for
// web/monitor/AI clients written before P1, presence is the name new code uses.
// lifecycle is the durable row status (pending|active|retired|...). This split
// is a deliberate P1 compatibility deviation (P1-5 risks, docs/plan/13).
type NodeView struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Status       string `json:"status"`
	Presence     string `json:"presence"`
	Lifecycle    string `json:"lifecycle"`
	Hostname     string `json:"hostname"`
	OS           string `json:"os"`
	Arch         string `json:"arch"`
	AgentVersion string `json:"agent_version"`
	Protocol     int    `json:"protocol"`
	Mode         string `json:"mode,omitempty"`
	Transport    string `json:"transport,omitempty"`
	// P8 routing metadata. Transport above is the legacy 0041 value; these are
	// additive read fields, not an entry-mode switch (P8-4b owns routing).
	APITransport string `json:"api_transport,omitempty"`
	// entry_mode/public_url are always present so a client can render the
	// entry choice without guessing an omitted default. transport above stays
	// the legacy 0041 field.
	EntryMode string `json:"entry_mode"`
	PublicURL string `json:"public_url"`
	// RelayHost is the independent Host a Relay-Panel is served on. It is
	// always present (empty for Relay-Agent/direct) so a client never has to
	// guess whether a missing key means "not configured".
	RelayHost      string `json:"relay_host"`
	ControlPanelID string `json:"control_panel_id,omitempty"`
	// WriterLease is the P8-4 single-writer owner as displayed on the node
	// card. Omitted when the node has never been leased; an expired row stays
	// visible with expired=true so the operator sees who wrote it last.
	WriterLease *NodeWriterLeaseView `json:"writer_lease,omitempty"`
	ConnectedAt time.Time            `json:"connected_at"`
	LastSeen    time.Time            `json:"last_seen"`
	LastSeenSec float64              `json:"last_seen_sec"`
	Snapshot    *protocol.Snapshot   `json:"snapshot,omitempty"`
	// Identity metadata. credential_prefix/epoch are safe to display; the hash
	// and any token never leave the registry.
	CredentialPrefix string `json:"credential_prefix,omitempty"`
	CredentialEpoch  int    `json:"credential_epoch"`
	EnrolledAt       string `json:"enrolled_at,omitempty"`
	RevokedAt        string `json:"revoked_at,omitempty"`
	Home             bool   `json:"home"`
	HasAgentAPI      bool   `json:"has_agent_api"`
}

// List merges the durable rows with live presence. The DB is the source of
// truth for identity and lifecycle; the in-memory node adds last_seen,
// snapshot and the online verdict. A node present only in memory (registry
// disabled, or a row write that failed) is still listed so GET never hides a
// connected agent.
func (h *Hub) List() []NodeView {
	now := h.now()
	var records []NodeRecord
	home := ""
	if h.registry != nil {
		records = h.registry.List()
		if id, ok := h.registry.HomeID(); ok {
			home = id
		}
	}

	// One lease query serves the whole roster. It runs before the hub lock so a
	// slow database never blocks a WebSocket reader behind the list snapshot.
	leases := h.writerLeaseViews(now)

	h.mu.RLock()
	views := make(map[string]NodeView, len(records)+len(h.nodes))
	for _, rec := range records {
		var lease *NodeWriterLeaseView
		if lv, ok := leases[rec.NodeID]; ok {
			lease = leaseViewPtr(lv)
		}
		views[rec.NodeID] = recordView(rec, home, now, lease)
	}
	for id, n := range h.nodes {
		v, ok := views[id]
		if !ok {
			v = memoryView(n, now)
		}
		overlayLive(&v, n, h.statusLocked(n), now)
		_, hasAddr := h.apiAddrs[id]
		v.HasAgentAPI = hasAddr && v.Presence == "online"
		views[id] = v
	}
	out := make([]NodeView, 0, len(views))
	for _, v := range views {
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

func recordView(rec NodeRecord, home string, now time.Time, lease *NodeWriterLeaseView) NodeView {
	lastSeen := rec.LastSeenTime()
	v := NodeView{
		ID:               rec.NodeID,
		Name:             rec.Name,
		Status:           "offline",
		Presence:         "offline",
		Lifecycle:        rec.Status,
		Hostname:         rec.Hostname,
		OS:               rec.OS,
		Arch:             rec.Arch,
		AgentVersion:     rec.AgentVersion,
		Protocol:         rec.ProtocolVersion,
		Mode:             rec.Mode,
		Transport:        rec.Transport,
		APITransport:     rec.APITransport,
		EntryMode:        rec.EntryMode,
		PublicURL:        rec.PublicURL,
		RelayHost:        rec.RelayHost,
		ControlPanelID:   rec.ControlPanelID,
		WriterLease:      lease,
		LastSeen:         lastSeen,
		CredentialPrefix: rec.CredentialPrefix,
		CredentialEpoch:  rec.CredentialEpoch,
		EnrolledAt:       rec.EnrolledAt,
		RevokedAt:        rec.RevokedAt,
		Home:             home != "" && home == rec.NodeID,
	}
	if !lastSeen.IsZero() {
		v.LastSeenSec = now.Sub(lastSeen).Seconds()
	}
	return v
}

// memoryView is the pre-registry projection, kept for nil-registry hubs and
// the API transport tests.
func memoryView(n *node, now time.Time) NodeView {
	return NodeView{
		ID:           n.id,
		Name:         n.name,
		OS:           n.os,
		Arch:         n.arch,
		AgentVersion: n.version,
		Protocol:     n.protocol,
		APITransport: APITransportLoopback,
		EntryMode:    EntryModeRelay,
		ConnectedAt:  n.connectedAt,
		LastSeen:     n.lastSeen,
		LastSeenSec:  now.Sub(n.lastSeen).Seconds(),
	}
}

// overlayLive copies the live half of a node onto a durable row. Agent-reported
// machine facts win only while the session exists; the panel-owned fields
// (name, mode, lifecycle) stay from the row.
func overlayLive(v *NodeView, n *node, presence string, now time.Time) {
	v.Presence = presence
	v.Status = presence
	v.ConnectedAt = n.connectedAt
	v.LastSeen = n.lastSeen
	v.LastSeenSec = now.Sub(n.lastSeen).Seconds()
	if n.os != "" {
		v.OS = n.os
	}
	if n.arch != "" {
		v.Arch = n.arch
	}
	if n.version != "" {
		v.AgentVersion = n.version
	}
	if n.protocol != 0 {
		v.Protocol = n.protocol
	}
	if v.Name == "" {
		v.Name = n.name
	}
	v.Snapshot = snapshotOf(n)
}

func snapshotOf(n *node) *protocol.Snapshot {
	if !n.hasSnapshot {
		return nil
	}
	snap := n.snapshot
	return &snap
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

// HistorySince returns the in-memory ring points at or after since, oldest
// first. It is a read-only projection: the ring's bound and copy semantics are
// unchanged, so a metrics consumer can render a short window before SQLite has
// its first durable sample.
func (h *Hub) HistorySince(id string, since time.Time) []protocol.Snapshot {
	points := h.History(id)
	if since.IsZero() {
		return points
	}
	cutoff := since.Unix()
	out := make([]protocol.Snapshot, 0, len(points))
	for _, snap := range points {
		if snap.TakenAt >= cutoff {
			out = append(out, snap)
		}
	}
	return out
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
			delete(h.apiAddrs, n.id)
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
