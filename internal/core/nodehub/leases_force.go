package nodehub

// Explicit takeover. Force is the only path that may move a live lease, and it
// always bumps the epoch so the previous holder's renew/release cannot match.
// It is never automatic: the caller has already taken the "force override"
// confirmation, and the actor travels into the audit event.

import (
	"context"
	"fmt"
	"time"

	"saopanel/internal/core/audit"
)

// ForceWriterLease moves the lease to newPanelID with a new epoch and records
// the change on the process audit sink. The event is data (node, previous
// holder, previous epoch, new holder, new epoch) so a trail reader does not have
// to parse prose. A caller that also owns a per-request audit row should emit
// its own HTTP event with the request id; this one is the security fact.
func (r *Registry) ForceWriterLease(ctx context.Context, nodeID, newPanelID string, ttl time.Duration, actor string) (WriterLease, error) {
	if r == nil || r.db == nil {
		return WriterLease{}, ErrRegistryDisabled
	}
	nodeID, newPanelID, err := leaseRequest(nodeID, newPanelID, ttl)
	if err != nil {
		return WriterLease{}, err
	}
	now := r.now().UTC()

	ctx, cancel := context.WithTimeout(ctx, nodeWriteTimeout)
	defer cancel()
	tx, err := r.db.SQL().BeginTx(ctx, nil)
	if err != nil {
		return WriterLease{}, fmt.Errorf("force writer lease: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	nodeEpoch, err := queryNodeWriterEpoch(ctx, tx, nodeID)
	if err != nil {
		return WriterLease{}, err
	}
	current, hasCurrent, err := queryWriterLease(ctx, tx, nodeID)
	if err != nil {
		return WriterLease{}, fmt.Errorf("read node writer lease: %w", err)
	}

	lease := WriterLease{
		NodeID:        nodeID,
		HolderPanelID: newPanelID,
		Epoch:         nextLeaseEpoch(nodeEpoch, current, hasCurrent),
		ExpiresAt:     now.Add(ttl).UTC(),
	}
	if err := writeWriterLease(ctx, tx, lease); err != nil {
		return WriterLease{}, err
	}
	if err := writeWriterMirror(ctx, tx, lease); err != nil {
		return WriterLease{}, err
	}
	if err := tx.Commit(); err != nil {
		return WriterLease{}, fmt.Errorf("commit forced writer lease: %w", err)
	}
	r.cacheWriter(nodeID, newPanelID, lease.Epoch)
	emitLeaseForced(ctx, lease, current, hasCurrent, actor)
	return lease, nil
}

func emitLeaseForced(ctx context.Context, lease, previous WriterLease, hadPrevious bool, actor string) {
	extra := map[string]any{
		"node_id":          lease.NodeID,
		"holder_panel_id":  lease.HolderPanelID,
		"epoch":            lease.Epoch,
		"previous_holder":  "",
		"previous_epoch":   int64(0),
		"had_previous_row": hadPrevious,
	}
	if hadPrevious {
		extra["previous_holder"] = previous.HolderPanelID
		extra["previous_epoch"] = previous.Epoch
	}
	audit.Emit(ctx, audit.Event{
		Event:  "node.writer_lease_force",
		Module: "nodehub",
		Actor:  actor,
		Extra:  extra,
	})
}
