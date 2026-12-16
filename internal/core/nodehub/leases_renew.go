package nodehub

// Renew and release. Both are holder-and-epoch guarded: a panel that lost the
// lease (expired takeover or force) cannot extend or delete the new holder's
// row with its stale identity. A renew after expiry is refused even for the
// same panel; the caller must acquire again and take a new epoch.

import (
	"context"
	"fmt"
	"time"
)

// RenewWriterLease extends the current lease without changing holder or epoch.
// The caller (a 30s renew loop) supplies ttl. An expired lease, a different
// panel and a stale epoch each return *LeaseConflictError with the live row.
func (r *Registry) RenewWriterLease(ctx context.Context, nodeID, panelID string, epoch int64, ttl time.Duration) (WriterLease, error) {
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
		return WriterLease{}, fmt.Errorf("renew writer lease: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	current, ok, err := queryWriterLease(ctx, tx, nodeID)
	if err != nil {
		return WriterLease{}, fmt.Errorf("read node writer lease: %w", err)
	}
	if !ok {
		return WriterLease{}, ErrWriterLeaseNotFound
	}
	if conflict := leaseGuard(current, panelID, epoch, now); conflict != nil {
		return WriterLease{}, conflict
	}

	current.ExpiresAt = now.Add(ttl).UTC()
	if _, err := tx.ExecContext(ctx,
		`UPDATE node_writer_leases SET expires_at = ? WHERE node_id = ?`,
		current.ExpiresAt.Unix(), nodeID); err != nil {
		return WriterLease{}, fmt.Errorf("renew node writer lease: %w", err)
	}
	if err := writeWriterMirror(ctx, tx, current); err != nil {
		return WriterLease{}, err
	}
	if err := tx.Commit(); err != nil {
		return WriterLease{}, fmt.Errorf("commit writer lease renew: %w", err)
	}
	return current, nil
}

// ReleaseWriterLease drops the row when holder and epoch still match. Releasing
// an expired row the same holder still owns is allowed: it is a cleanup, not a
// write grant, and no other panel can have taken it without changing epoch.
// nodes.writer_epoch is deliberately kept so the next acquire does not reuse an
// old epoch.
func (r *Registry) ReleaseWriterLease(ctx context.Context, nodeID, panelID string, epoch int64) error {
	if r == nil || r.db == nil {
		return ErrRegistryDisabled
	}
	nodeID, panelID, err := leaseIdentity(nodeID, panelID)
	if err != nil {
		return err
	}
	now := r.now().UTC()

	ctx, cancel := context.WithTimeout(ctx, nodeWriteTimeout)
	defer cancel()
	tx, err := r.db.SQL().BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("release writer lease: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	current, ok, err := queryWriterLease(ctx, tx, nodeID)
	if err != nil {
		return fmt.Errorf("read node writer lease: %w", err)
	}
	if !ok {
		return ErrWriterLeaseNotFound
	}
	if conflict := leaseGuard(current, panelID, epoch, now); conflict != nil {
		return conflict
	}
	if _, err := tx.ExecContext(ctx,
		`DELETE FROM node_writer_leases WHERE node_id = ?`, nodeID); err != nil {
		return fmt.Errorf("delete node writer lease: %w", err)
	}
	current.HolderPanelID = ""
	if err := writeWriterMirror(ctx, tx, current); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit writer lease release: %w", err)
	}
	r.cacheWriter(nodeID, "", current.Epoch)
	return nil
}

// leaseGuard is the shared holder/epoch/expiry check. Ordering is deliberate:
// identity first (a foreign panel learns the holder but not whether its guess
// was timely), then epoch, then expiry for the true holder.
func leaseGuard(current WriterLease, panelID string, epoch int64, now time.Time) *LeaseConflictError {
	switch {
	case current.HolderPanelID != panelID:
		return leaseConflict(current, LeaseConflictNotHolder)
	case current.Epoch != epoch:
		return leaseConflict(current, LeaseConflictEpochStale)
	case current.Expired(now):
		return leaseConflict(current, LeaseConflictExpired)
	}
	return nil
}
