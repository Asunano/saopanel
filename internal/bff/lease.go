package bff

// P8-4 writer-lease enforcement for the panel data plane. A node may be written
// by one panel at a time; the authoritative row lives in node_writer_leases
// (internal/core/nodehub/leases.go). This package does not import that control
// plane: it declares the three calls it needs and the composition root adapts
// nodehub.Registry to them, exactly as TunnelHub is adapted.
//
// The guard deliberately has no policy beyond "a write needs this panel's
// lease": authentication, RBAC and approvals stay in internal/api; the lease is
// checked before the transport reads a credential or builds an agent request,
// so a refused write has no side effect on the node.

import (
	"context"
	"errors"
	"fmt"
	"time"
)

var (
	// ErrWriterLeaseConflict is the sentinel every *WriterLeaseConflictError
	// unwraps to. The API maps it to 423 node_write_lease_conflict.
	ErrWriterLeaseConflict = errors.New("node writer lease conflict")
	// ErrWriterLeaseUnavailable means the panel could not evaluate the lease
	// (registry/database unavailable, bad panel identity). Mapped to 503: the
	// panel must not guess that a write is safe.
	ErrWriterLeaseUnavailable = errors.New("node writer lease unavailable")
)

const (
	// DefaultWriterLeaseTTL is §10.5's frozen default: a lease that was not
	// renewed for 90s is free for another panel.
	DefaultWriterLeaseTTL = 90 * time.Second
	// DefaultWriterLeaseRenewEvery is the 30s renew cadence: three renewals
	// fit inside one TTL, so one lost tick is not a lost lease.
	DefaultWriterLeaseRenewEvery = 30 * time.Second
)

// WriterLease is the part of a node_writer_leases row the guard uses.
type WriterLease struct {
	NodeID        string
	HolderPanelID string
	Epoch         int64
	ExpiresAt     time.Time
}

// Expired reports whether the lease is no longer live at now, matching the
// repository's integer comparison (live while now < ExpiresAt).
func (l WriterLease) Expired(now time.Time) bool { return !now.Before(l.ExpiresAt) }

// WriterLeaseConflictError carries the blocking holder and epoch so the API
// can answer "who owns this node" without a second read. Its shape mirrors
// nodehub.LeaseConflictError; the adapter at the composition root converts one
// to the other so internal/bff never imports the control plane.
type WriterLeaseConflictError struct {
	NodeID        string
	HolderPanelID string
	Epoch         int64
	ExpiresAt     time.Time
}

func (e *WriterLeaseConflictError) Error() string {
	if e == nil {
		return ErrWriterLeaseConflict.Error()
	}
	return fmt.Sprintf("node %s writer lease held by panel %s (epoch %d, expires %s)",
		e.NodeID, e.HolderPanelID, e.Epoch, e.ExpiresAt.UTC().Format(time.RFC3339))
}

// Unwrap makes errors.Is(err, ErrWriterLeaseConflict) true for every conflict.
func (e *WriterLeaseConflictError) Unwrap() error { return ErrWriterLeaseConflict }

// WriterLeaseStore is the narrow repository surface the keeper needs. It is
// implemented by nodehub.Registry through the composition-root adapter. Errors
// must already be in this package's vocabulary: a *WriterLeaseConflictError for
// a live foreign/self holder, and ErrWriterLeaseUnavailable for anything else.
type WriterLeaseStore interface {
	AcquireWriterLease(ctx context.Context, nodeID, panelID string, ttl time.Duration) (WriterLease, error)
	RenewWriterLease(ctx context.Context, nodeID, panelID string, epoch int64, ttl time.Duration) (WriterLease, error)
	ReleaseWriterLease(ctx context.Context, nodeID, panelID string, epoch int64) error
}
