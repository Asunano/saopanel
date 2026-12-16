package nodehub

import (
	"context"
	"strings"
)

// persistAPIAddr is the attach-path best-effort write: a failed durable copy
// must not reject a working session, but it is logged.
func (h *Hub) persistAPIAddr(nodeID, addr string) {
	if h.registry == nil {
		return
	}
	if err := h.registry.SetAgentAPIAddr(context.Background(), nodeID, addr); err != nil {
		h.log.Warn("persist agent api address", "node", nodeID, "err", err)
	}
}

// SetAgentAPIAddr persists the loopback base URL from the last Hello. The
// in-memory map is still authoritative for the current session; this row lets a
// second panel sharing the database address the same node after a restart.
func (r *Registry) SetAgentAPIAddr(ctx context.Context, nodeID, addr string) error {
	if r == nil || r.db == nil {
		return ErrRegistryDisabled
	}
	addr, ok := NormalizeAPIAddr(addr)
	if !ok {
		return nil
	}
	now := r.now().UTC().Format(nodeTimeLayout)
	ctx, cancel := context.WithTimeout(ctx, nodeWriteTimeout)
	defer cancel()
	_, err := r.db.SQL().ExecContext(ctx, `
		INSERT INTO node_api_addrs (node_id, addr, updated_at) VALUES (?, ?, ?)
		ON CONFLICT(node_id) DO UPDATE SET addr = excluded.addr, updated_at = excluded.updated_at`,
		strings.TrimSpace(nodeID), addr, now)
	return err
}

// DeleteAgentAPIAddr forgets the durable address on an explicit node drop; a
// normal disconnect keeps it so a second panel can still find the node.
func (r *Registry) DeleteAgentAPIAddr(ctx context.Context, nodeID string) error {
	if r == nil || r.db == nil {
		return ErrRegistryDisabled
	}
	ctx, cancel := context.WithTimeout(ctx, nodeWriteTimeout)
	defer cancel()
	_, err := r.db.SQL().ExecContext(ctx, `DELETE FROM node_api_addrs WHERE node_id = ?`, strings.TrimSpace(nodeID))
	return err
}

// AgentAPIAddr returns the persisted address for a node. A missing row is
// simply "not known"; the caller must still handle connect failures.
func (r *Registry) AgentAPIAddr(nodeID string) (string, bool) {
	if r == nil || r.db == nil {
		return "", false
	}
	ctx, cancel := context.WithTimeout(context.Background(), nodeWriteTimeout)
	defer cancel()
	var addr string
	if err := r.db.SQL().QueryRowContext(ctx,
		`SELECT addr FROM node_api_addrs WHERE node_id = ?`, strings.TrimSpace(nodeID)).Scan(&addr); err != nil {
		return "", false
	}
	addr, ok := NormalizeAPIAddr(addr)
	return addr, ok
}
