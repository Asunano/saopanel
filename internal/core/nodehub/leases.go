package nodehub

// Node-level writer leases (P8-4). One panel at a time may write a node; every
// other panel is read-only. node_writer_leases is authoritative and
// nodes.writer_panel_id/writer_epoch is the list-view copy written in the same
// transaction.
//
// Time is Unix seconds (expires_at is INTEGER, per migration 0043). TTL is
// always explicit: the 90s default and the 30s renew interval are caller
// policy (docs/plan/20 §10.5), not hidden constants here. An expired lease is
// free for another panel to acquire, while the old holder can neither renew nor
// release the new holder's row because both checks compare holder and epoch.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

var (
	// ErrWriterLeaseNotFound means the node currently has no lease row. It is
	// not a conflict: acquiring is the normal next step.
	ErrWriterLeaseNotFound = errors.New("node writer lease not found")
	// ErrWriterLeaseConflict is the sentinel every LeaseConflictError unwraps
	// to, so a caller can errors.Is without knowing the reason.
	ErrWriterLeaseConflict = errors.New("node writer lease conflict")
	// ErrInvalidLeaseTTL rejects a TTL that Unix-second storage cannot
	// represent as a live lease.
	ErrInvalidLeaseTTL = errors.New("writer lease ttl must be at least one second")
	// ErrPanelIDRequired rejects an empty holder identity.
	ErrPanelIDRequired = errors.New("panel_id is required")
)

// LeaseConflictReason names which invariant failed. The HTTP mapping in a later
// phase is expected to be 409 for held/not_holder/epoch_stale and 423 for a
// held lease the caller wanted to write through; keeping the reason explicit
// stops that decision from being re-derived from prose.
type LeaseConflictReason string

const (
	LeaseConflictHeld       LeaseConflictReason = "held"
	LeaseConflictExpired    LeaseConflictReason = "expired"
	LeaseConflictNotHolder  LeaseConflictReason = "not_holder"
	LeaseConflictEpochStale LeaseConflictReason = "epoch_stale"
)

// WriterLease is one row of node_writer_leases.
type WriterLease struct {
	NodeID        string
	HolderPanelID string
	Epoch         int64
	ExpiresAt     time.Time
}

// Expired reports whether the lease is no longer live at now. A lease is live
// while now < ExpiresAt, matching the SQL integer comparison.
func (l WriterLease) Expired(now time.Time) bool {
	return !now.Before(l.ExpiresAt)
}

// LeaseConflictError carries the current holder and epoch so an API layer can
// answer "who holds it" without a second read. It also carries the reason and
// the expiry, so a 409/423 body and an audit line can both be built from it.
type LeaseConflictError struct {
	NodeID        string
	HolderPanelID string
	Epoch         int64
	ExpiresAt     time.Time
	Reason        LeaseConflictReason
}

func (e *LeaseConflictError) Error() string {
	if e == nil {
		return ErrWriterLeaseConflict.Error()
	}
	return fmt.Sprintf("node %s writer lease conflict: %s (holder %s, epoch %d, expires %s)",
		e.NodeID, e.Reason, e.HolderPanelID, e.Epoch, e.ExpiresAt.UTC().Format(nodeTimeLayout))
}

// Unwrap makes errors.Is(err, ErrWriterLeaseConflict) true for every reason.
func (e *LeaseConflictError) Unwrap() error { return ErrWriterLeaseConflict }

// WriterLease reads the current row, expired or not. An expired row is still
// returned so a caller can show "last holder" and the exact expiry; it must
// check Expired before treating the holder as writable.
func (r *Registry) WriterLease(ctx context.Context, nodeID string) (WriterLease, error) {
	if r == nil || r.db == nil {
		return WriterLease{}, ErrRegistryDisabled
	}
	nodeID = strings.TrimSpace(nodeID)
	if nodeID == "" {
		return WriterLease{}, errors.New("node_id is required")
	}
	ctx, cancel := context.WithTimeout(ctx, nodeWriteTimeout)
	defer cancel()
	l, ok, err := queryWriterLease(ctx, r.db.SQL(), nodeID)
	if err != nil {
		return WriterLease{}, fmt.Errorf("read node writer lease: %w", err)
	}
	if !ok {
		return WriterLease{}, ErrWriterLeaseNotFound
	}
	return l, nil
}

// leaseQueryer is the shared read shape of *sql.DB and *sql.Tx, so the same
// query serves the plain read and the transactional mutations.
type leaseQueryer interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func queryWriterLease(ctx context.Context, q leaseQueryer, nodeID string) (WriterLease, bool, error) {
	var (
		l   WriterLease
		exp int64
	)
	err := q.QueryRowContext(ctx, `
		SELECT holder_panel_id, epoch, expires_at
		FROM node_writer_leases WHERE node_id = ?`, nodeID).
		Scan(&l.HolderPanelID, &l.Epoch, &exp)
	if errors.Is(err, sql.ErrNoRows) {
		return WriterLease{}, false, nil
	}
	if err != nil {
		return WriterLease{}, false, err
	}
	l.NodeID = nodeID
	l.ExpiresAt = time.Unix(exp, 0).UTC()
	return l, true, nil
}

// queryNodeWriterEpoch reads nodes.writer_epoch, which is the monotonic counter
// even when the lease row has been released. A missing node is ErrNodeNotFound
// so a lease can never point at a row that does not exist.
func queryNodeWriterEpoch(ctx context.Context, q leaseQueryer, nodeID string) (int64, error) {
	var epoch int64
	err := q.QueryRowContext(ctx,
		`SELECT writer_epoch FROM nodes WHERE node_id = ?`, nodeID).Scan(&epoch)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNodeNotFound
	}
	if err != nil {
		return 0, err
	}
	return epoch, nil
}

// cacheWriter mirrors a committed lease change into the in-memory row. A cache
// miss is not an error: Load may not have seen a row created concurrently.
func (r *Registry) cacheWriter(nodeID, holder string, epoch int64) {
	r.mu.Lock()
	if rec, ok := r.rows[nodeID]; ok {
		rec.WriterPanelID = holder
		rec.WriterEpoch = epoch
		r.rows[nodeID] = rec
	}
	r.mu.Unlock()
}

// nextLeaseEpoch advances past both the node counter and any live/stale row, so
// an epoch is never reused after a release or a forced takeover.
func nextLeaseEpoch(nodeEpoch int64, current WriterLease, hasCurrent bool) int64 {
	next := nodeEpoch + 1
	if hasCurrent && current.Epoch >= next {
		next = current.Epoch + 1
	}
	return next
}

// leaseConflict snapshots the row that blocked the caller. The pointer type is
// what callers errors.As into; the embedded reason decides 409 vs 423 later.
func leaseConflict(l WriterLease, reason LeaseConflictReason) *LeaseConflictError {
	return &LeaseConflictError{
		NodeID:        l.NodeID,
		HolderPanelID: l.HolderPanelID,
		Epoch:         l.Epoch,
		ExpiresAt:     l.ExpiresAt,
		Reason:        reason,
	}
}

// leaseIdentity trims and validates the two identities every mutation shares.
func leaseIdentity(nodeID, panelID string) (string, string, error) {
	nodeID = strings.TrimSpace(nodeID)
	panelID = strings.TrimSpace(panelID)
	if nodeID == "" {
		return "", "", errors.New("node_id is required")
	}
	if panelID == "" {
		return "", "", ErrPanelIDRequired
	}
	return nodeID, panelID, nil
}

// leaseRequest adds the TTL validation every time-based mutation needs. The
// floor is one second because expires_at is Unix seconds: a sub-second TTL
// would round to "already expired" and silently hand the node to someone else.
func leaseRequest(nodeID, panelID string, ttl time.Duration) (string, string, error) {
	nodeID, panelID, err := leaseIdentity(nodeID, panelID)
	if err != nil {
		return "", "", err
	}
	if ttl < time.Second {
		return "", "", ErrInvalidLeaseTTL
	}
	return nodeID, panelID, nil
}
