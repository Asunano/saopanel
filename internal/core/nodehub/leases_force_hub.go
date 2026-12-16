package nodehub

// Hub half of the P8-4b2 admin takeover. The hub is the only node surface the
// HTTP layer holds, and the lease lives in the registry it owns; this method is
// the one delegation so internal/api never imports the durable table. The
// repository still owns every rule (epoch bump, audit event) and returns
// ErrNodeNotFound for an unknown id.

import (
	"context"
	"time"
)

// ForceWriterLease hands nodeID's write lease to panelID with a fresh epoch and
// records the actor's takeover on the audit sink. A nil registry is not wired.
func (h *Hub) ForceWriterLease(ctx context.Context, nodeID, panelID string, ttl time.Duration, actor string) (WriterLease, error) {
	if h == nil || h.registry == nil {
		return WriterLease{}, ErrRegistryDisabled
	}
	return h.registry.ForceWriterLease(ctx, nodeID, panelID, ttl, actor)
}
