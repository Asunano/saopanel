package main

// Composition-root adapter between the BFF's writer-lease guard and the node
// registry. internal/bff declares the three calls it needs and its own typed
// errors; this file is the only place that knows both sides, so the data plane
// never imports database/sql or the control plane.

import (
	"context"
	"errors"
	"fmt"
	"time"

	"saopanel/internal/bff"
	"saopanel/internal/core/nodehub"
)

// nodeLeaseStore adapts *nodehub.Registry to bff.WriterLeaseStore.
type nodeLeaseStore struct{ reg *nodehub.Registry }

var _ bff.WriterLeaseStore = nodeLeaseStore{}

func (s nodeLeaseStore) AcquireWriterLease(ctx context.Context, nodeID, panelID string, ttl time.Duration) (bff.WriterLease, error) {
	if s.reg == nil {
		return bff.WriterLease{}, fmt.Errorf("%w: node registry is not wired", bff.ErrWriterLeaseUnavailable)
	}
	lease, err := s.reg.AcquireWriterLease(ctx, nodeID, panelID, ttl)
	if err != nil {
		return bff.WriterLease{}, adaptLeaseError(err)
	}
	return adaptLease(lease), nil
}

func (s nodeLeaseStore) RenewWriterLease(ctx context.Context, nodeID, panelID string, epoch int64, ttl time.Duration) (bff.WriterLease, error) {
	if s.reg == nil {
		return bff.WriterLease{}, fmt.Errorf("%w: node registry is not wired", bff.ErrWriterLeaseUnavailable)
	}
	lease, err := s.reg.RenewWriterLease(ctx, nodeID, panelID, epoch, ttl)
	if err != nil {
		return bff.WriterLease{}, adaptLeaseError(err)
	}
	return adaptLease(lease), nil
}

func (s nodeLeaseStore) ReleaseWriterLease(ctx context.Context, nodeID, panelID string, epoch int64) error {
	if s.reg == nil {
		return fmt.Errorf("%w: node registry is not wired", bff.ErrWriterLeaseUnavailable)
	}
	err := s.reg.ReleaseWriterLease(ctx, nodeID, panelID, epoch)
	if errors.Is(err, nodehub.ErrWriterLeaseNotFound) {
		// The row is already gone; a shutdown release has nothing to do.
		return nil
	}
	if err != nil {
		return adaptLeaseError(err)
	}
	return nil
}

// adaptLease converts the repository row to the data-plane copy. It never
// carries the node id from a request: the caller supplies nodeID only after the
// API resolved it from the registry.
func adaptLease(l nodehub.WriterLease) bff.WriterLease {
	return bff.WriterLease{
		NodeID:        l.NodeID,
		HolderPanelID: l.HolderPanelID,
		Epoch:         l.Epoch,
		ExpiresAt:     l.ExpiresAt,
	}
}

// adaptLeaseError keeps the conflict payload (holder, epoch, expiry) and turns
// every other repository failure into the fail-closed 503 class. ErrNodeNotFound
// and ErrRegistryDisabled must not look like a conflict: no lease can be
// granted for a node that does not exist.
func adaptLeaseError(err error) error {
	if err == nil {
		return nil
	}
	var conflict *nodehub.LeaseConflictError
	if errors.As(err, &conflict) {
		return &bff.WriterLeaseConflictError{
			NodeID:        conflict.NodeID,
			HolderPanelID: conflict.HolderPanelID,
			Epoch:         conflict.Epoch,
			ExpiresAt:     conflict.ExpiresAt,
		}
	}
	return fmt.Errorf("%w: %v", bff.ErrWriterLeaseUnavailable, err)
}
