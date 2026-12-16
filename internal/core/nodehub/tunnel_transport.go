package nodehub

// P8-7 routing decision: a successful /agent/tunnel connection is the panel's
// proof that the node is reachable through the data plane, not through the
// panel's own loopback. Record it durably so a panel restart, or a later
// disconnect, cannot send that node's calls back to an api_addr that is the
// node's own 127.0.0.1 and would resolve inside the panel container.

import (
	"context"
	"strings"
)

// noteTunnel records one successful tunnel connection. The in-memory mark is
// immediate and authoritative for this process; the durable write is best
// effort because a working tunnel must not be refused by a database hiccup.
// The in-memory mark still prevents a loopback fallback until the next restart.
func (h *TunnelHub) noteTunnel(nodeID string) {
	nodeID = strings.TrimSpace(nodeID)
	if h == nil || nodeID == "" {
		return
	}
	h.mu.Lock()
	h.everTunneled[nodeID] = true
	h.mu.Unlock()
	h.persistTunnelTransport(nodeID)
}

// persistTunnelTransport writes api_transport=tunnel for a node that just
// connected. A row that already says tunnel is left alone, and an explicit
// mtls choice is never downgraded by a tunnel that happens to be up.
//
// The panel's built-in node stays loopback: its global token is refused by
// /agent/tunnel, so it never reaches this path. A home node that really
// establishes a tunnel is a tunnel node and is marked like any other; that is
// what keeps a remote home node from resolving its own 127.0.0.1 here.
func (h *TunnelHub) persistTunnelTransport(nodeID string) {
	if h.registry == nil {
		return
	}
	rec, ok := h.registry.Get(nodeID)
	if !ok {
		return
	}
	if rec.APITransport == APITransportTunnel || rec.APITransport == APITransportMTLS {
		return
	}
	if err := h.registry.SetAPITransport(context.Background(), nodeID, APITransportTunnel); err != nil {
		h.log.Warn("persist node api transport failed", "node", nodeID, "err", err)
	}
}

// TunnelRequired reports whether nodeID must be reached over the tunnel: it has
// established one at least once in this process, or its durable row names
// tunnel/mtls. A node that is still loopback and has never tunneled may use the
// loopback fallback; every other node must answer 503 instead, because its
// persisted api_addr is its own loopback and resolving it here would reach the
// wrong machine.
func (h *TunnelHub) TunnelRequired(nodeID string) bool {
	if h == nil {
		return false
	}
	nodeID = strings.TrimSpace(nodeID)
	if nodeID == "" {
		return false
	}
	h.mu.RLock()
	ever := h.everTunneled[nodeID]
	h.mu.RUnlock()
	if ever {
		return true
	}
	if h.registry == nil {
		return false
	}
	rec, ok := h.registry.Get(nodeID)
	if !ok {
		return false
	}
	return rec.APITransport == APITransportTunnel || rec.APITransport == APITransportMTLS
}
