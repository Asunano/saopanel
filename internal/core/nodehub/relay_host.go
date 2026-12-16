package nodehub

// Host-based Relay-Panel lookup (P8-4b2b). A Relay-Panel is reached on its own
// Host/subdomain, so the proxy must answer one question before the master's own
// router runs: "is this inbound Host owned by a node?" The registry already
// holds every row in memory, and a node count is small, so the scan is cheaper
// than a second index that Load would have to keep consistent.
//
// Matching deliberately ignores the port and a trailing root dot, exactly the
// normalisation an inbound Host header needs. relay_host itself may store a
// port for display/deployment, but two nodes that differ only by port must
// still be a conflict (SetEntryMode uses the same key).

import (
	"net"
	"strings"
)

// RelayHostNode is the narrow projection the Host proxy needs. It is not a
// NodeView: the proxy must not gain the authority to read snapshots, leases or
// credentials just to forward a request.
type RelayHostNode struct {
	NodeID    string
	EntryMode string
	PublicURL string
	RelayHost string
}

// RelayHostMatchKey normalises a configured relay_host or an inbound Host
// header for comparison: lowercase, without port, without a trailing dot.
// An unparsable value is returned lowercased rather than dropped, so a
// malformed stored row simply matches nothing.
func RelayHostMatchKey(raw string) string {
	host := strings.TrimSpace(raw)
	if host == "" {
		return ""
	}
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.TrimPrefix(host, "[")
	host = strings.TrimSuffix(host, "]")
	return strings.ToLower(strings.TrimSuffix(host, "."))
}

// RelayHostNode returns the relay entry that owns host. A direct row, an empty
// relay_host or a row without a public URL is not an entry: the caller still
// validates entry_mode/public_url, this lookup only resolves the Host.
func (r *Registry) RelayHostNode(host string) (RelayHostNode, bool) {
	key := RelayHostMatchKey(host)
	if key == "" {
		return RelayHostNode{}, false
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	for _, rec := range r.rows {
		if rec.RelayHost == "" || RelayHostMatchKey(rec.RelayHost) != key {
			continue
		}
		return RelayHostNode{
			NodeID:    rec.NodeID,
			EntryMode: rec.EntryMode,
			PublicURL: rec.PublicURL,
			RelayHost: rec.RelayHost,
		}, true
	}
	return RelayHostNode{}, false
}

// RelayHostNode is the hub half: the Host proxy talks to the hub, never to the
// registry directly, so a build without a registry answers "no such Host".
func (h *Hub) RelayHostNode(host string) (RelayHostNode, bool) {
	if h == nil || h.registry == nil {
		return RelayHostNode{}, false
	}
	return h.registry.RelayHostNode(host)
}
