package nodehub

// The durable half of the P8-7 routing decision: which transport the panel uses
// to reach one node's agent API. The tunnel hub writes it on the first
// successful tunnel connection; an operator-facing switch (P8-4b/P8-7) may set
// it explicitly. The column is TEXT, so this repository is the one place that
// keeps a typo from becoming a routing state.

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// ErrInvalidAPITransport rejects anything outside loopback|tunnel|mtls.
var ErrInvalidAPITransport = errors.New("invalid node api transport")

// SetAPITransport persists how the panel reaches the node's agent API. A
// missing node is ErrNodeNotFound: an UPDATE that matched zero rows must not
// look like an accepted routing decision.
func (r *Registry) SetAPITransport(ctx context.Context, nodeID, transport string) error {
	if r == nil || r.db == nil {
		return ErrRegistryDisabled
	}
	nodeID = strings.TrimSpace(nodeID)
	transport = strings.TrimSpace(transport)
	if nodeID == "" {
		return errors.New("node_id is required")
	}
	if !validAPITransport(transport) {
		return fmt.Errorf("%w: %q", ErrInvalidAPITransport, transport)
	}
	now := r.now().UTC().Format(nodeTimeLayout)

	ctx, cancel := context.WithTimeout(ctx, nodeWriteTimeout)
	defer cancel()
	res, err := r.db.SQL().ExecContext(ctx,
		`UPDATE nodes SET api_transport = ?, updated_at = ? WHERE node_id = ?`,
		transport, now, nodeID)
	if err != nil {
		return fmt.Errorf("set node api transport: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNodeNotFound
	}

	r.mu.Lock()
	if rec, ok := r.rows[nodeID]; ok {
		rec.APITransport = transport
		rec.UpdatedAt = now
		r.rows[nodeID] = rec
	}
	r.mu.Unlock()
	return nil
}

func validAPITransport(transport string) bool {
	switch transport {
	case APITransportLoopback, APITransportTunnel, APITransportMTLS:
		return true
	default:
		return false
	}
}
