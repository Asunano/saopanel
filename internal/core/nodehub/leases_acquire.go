package nodehub

// Lease acquisition. A live lease always conflicts, even for the same holder:
// becoming the writer is an explicit state, and an unknown-outcome retry must
// read WriterLease before guessing. An expired row is free to take over, and
// the new holder gets the next epoch.

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

// AcquireWriterLease grants the node's write lease to panelID for ttl, or
// returns a *LeaseConflictError naming the live holder. Expiry is evaluated
// against Registry.Now, so a test or a clock-injecting deployment sees the same
// boundary as the stored integer.
func (r *Registry) AcquireWriterLease(ctx context.Context, nodeID, panelID string, ttl time.Duration) (WriterLease, error) {
	if r == nil || r.db == nil {
		return WriterLease{}, ErrRegistryDisabled
	}
	nodeID, panelID, err := leaseRequest(nodeID, panelID, ttl)
	if err != nil {
		return WriterLease{}, err
	}
	now := r.now().UTC()

	ctx, cancel := context.WithTimeout(ctx, nodeWriteTimeout)
	defer cancel()
	tx, err := r.db.SQL().BeginTx(ctx, nil)
	if err != nil {
		return WriterLease{}, fmt.Errorf("acquire writer lease: %w", err)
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
	if hasCurrent && !current.Expired(now) {
		return WriterLease{}, leaseConflict(current, LeaseConflictHeld)
	}

	lease := WriterLease{
		NodeID:        nodeID,
		HolderPanelID: panelID,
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
		return WriterLease{}, fmt.Errorf("commit writer lease: %w", err)
	}
	r.cacheWriter(nodeID, panelID, lease.Epoch)
	return lease, nil
}

// writeWriterLease upserts the authoritative row. The caller already decided
// that the stored row is absent or expired.
func writeWriterLease(ctx context.Context, tx *sql.Tx, l WriterLease) error {
	_, err := tx.ExecContext(ctx, `
		INSERT INTO node_writer_leases (node_id, holder_panel_id, epoch, expires_at)
		VALUES (?, ?, ?, ?)
		ON CONFLICT(node_id) DO UPDATE SET
			holder_panel_id = excluded.holder_panel_id,
			epoch = excluded.epoch,
			expires_at = excluded.expires_at`,
		l.NodeID, l.HolderPanelID, l.Epoch, l.ExpiresAt.Unix())
	if err != nil {
		return fmt.Errorf("write node writer lease: %w", err)
	}
	return nil
}

// writeWriterMirror updates the list-view copy. It deliberately does not touch
// nodes.updated_at: lease traffic is not a node fact change, and touching it
// would make every renew look like a heartbeat write.
func writeWriterMirror(ctx context.Context, tx *sql.Tx, l WriterLease) error {
	res, err := tx.ExecContext(ctx,
		`UPDATE nodes SET writer_panel_id = ?, writer_epoch = ? WHERE node_id = ?`,
		nullableString(l.HolderPanelID), l.Epoch, l.NodeID)
	if err != nil {
		return fmt.Errorf("mirror node writer lease: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNodeNotFound
	}
	return nil
}
