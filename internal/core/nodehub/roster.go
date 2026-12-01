package nodehub

import (
	"context"
	"sort"
	"time"

	"saopanel/internal/core/rt"
	"saopanel/pkg/protocol"
)

// This file owns the node table: who is connected, how fresh their last frame
// is, and what history the panel keeps in memory.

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
		rt.Go("nodehub.retire", func(context.Context) { old.close() })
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
		out = append(out, NodeView{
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
			Snapshot:     snapshotOf(n),
		})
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
