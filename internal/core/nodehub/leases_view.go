package nodehub

// Read projection of node_writer_leases for GET /api/nodes. The list view is
// the only place a browser learns who writes a node, so the lease travels with
// the node row instead of adding a second request per card. This is a display
// copy: every mutation still compares holder and epoch against the table.

import (
	"context"
	"fmt"
	"time"
)

// NodeWriterLeaseView is one node's live (or last) lease. Expired is computed
// against the hub clock at list time so a browser with a skewed clock still
// sees the server's verdict; expires_at is kept for the exact instant.
type NodeWriterLeaseView struct {
	HolderPanelID string    `json:"holder_panel_id"`
	Epoch         int64     `json:"epoch"`
	ExpiresAt     time.Time `json:"expires_at"`
	Expired       bool      `json:"expired"`
}

// WriterLeases returns every lease row keyed by node id in one query, so the
// roster does not issue one SELECT per node. A node with no row is absent from
// the map rather than zero-valued.
func (r *Registry) WriterLeases(ctx context.Context) (map[string]WriterLease, error) {
	if r == nil || r.db == nil {
		return nil, ErrRegistryDisabled
	}
	ctx, cancel := context.WithTimeout(ctx, nodeWriteTimeout)
	defer cancel()
	rows, err := r.db.SQL().QueryContext(ctx,
		`SELECT node_id, holder_panel_id, epoch, expires_at FROM node_writer_leases`)
	if err != nil {
		return nil, fmt.Errorf("list node writer leases: %w", err)
	}
	defer func() { _ = rows.Close() }()

	out := make(map[string]WriterLease, 16)
	for rows.Next() {
		var (
			l   WriterLease
			exp int64
		)
		if err := rows.Scan(&l.NodeID, &l.HolderPanelID, &l.Epoch, &exp); err != nil {
			return nil, fmt.Errorf("scan node writer lease: %w", err)
		}
		l.ExpiresAt = time.Unix(exp, 0).UTC()
		out[l.NodeID] = l
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list node writer leases: %w", err)
	}
	return out, nil
}

// writerLeaseViews shapes the batch read for the roster. A read failure is not
// fatal: the node list keeps working and simply omits the lease, which is the
// same answer a node without a lease gets. The mutation paths still fail closed
// because they read the table directly.
func (h *Hub) writerLeaseViews(now time.Time) map[string]NodeWriterLeaseView {
	if h == nil || h.registry == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), nodeWriteTimeout)
	defer cancel()
	leases, err := h.registry.WriterLeases(ctx)
	if err != nil {
		return nil
	}
	out := make(map[string]NodeWriterLeaseView, len(leases))
	for id, l := range leases {
		out[id] = NodeWriterLeaseView{
			HolderPanelID: l.HolderPanelID,
			Epoch:         l.Epoch,
			ExpiresAt:     l.ExpiresAt.UTC(),
			Expired:       l.Expired(now),
		}
	}
	return out
}

// leaseViewPtr returns the address of a copy. Callers fill a NodeView after the
// roster unlock, so sharing one map entry's address is safe, but a copy keeps
// the projection value-only and comparable.
func leaseViewPtr(l NodeWriterLeaseView) *NodeWriterLeaseView {
	return &l
}
