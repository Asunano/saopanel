package main

import (
	"errors"
	"testing"
	"time"

	"saopanel/internal/bff"
	"saopanel/internal/core/nodehub"
)

// TestAdaptLeaseErrorKeepsConflictPayload pins the one conversion where losing
// a field would degrade the 423 body: holder, epoch and expiry must survive the
// nodehub -> bff boundary.
func TestAdaptLeaseErrorKeepsConflictPayload(t *testing.T) {
	expires := time.Unix(1_700_000_090, 0).UTC()
	in := &nodehub.LeaseConflictError{
		NodeID: "n1", HolderPanelID: "panel-b", Epoch: 7, ExpiresAt: expires,
	}
	err := adaptLeaseError(in)
	if !errors.Is(err, bff.ErrWriterLeaseConflict) {
		t.Fatalf("err = %v, want the bff conflict sentinel", err)
	}
	var out *bff.WriterLeaseConflictError
	if !errors.As(err, &out) {
		t.Fatalf("err = %T, want *bff.WriterLeaseConflictError", err)
	}
	if out.NodeID != "n1" || out.HolderPanelID != "panel-b" || out.Epoch != 7 ||
		!out.ExpiresAt.Equal(expires) {
		t.Fatalf("converted conflict = %+v", out)
	}
}

// TestAdaptLeaseErrorFailsClosed keeps every non-conflict repository failure in
// the 503 class: a missing node or database error must never look like a lease
// that can simply be acquired.
func TestAdaptLeaseErrorFailsClosed(t *testing.T) {
	for _, in := range []error{
		nodehub.ErrNodeNotFound,
		nodehub.ErrRegistryDisabled,
		nodehub.ErrWriterLeaseNotFound,
		nodehub.ErrInvalidLeaseTTL,
	} {
		err := adaptLeaseError(in)
		if !errors.Is(err, bff.ErrWriterLeaseUnavailable) {
			t.Fatalf("adaptLeaseError(%v) = %v, want ErrWriterLeaseUnavailable", in, err)
		}
		if errors.Is(err, bff.ErrWriterLeaseConflict) {
			t.Fatalf("adaptLeaseError(%v) reported a conflict", in)
		}
	}
}

func TestAdaptLeaseCopiesFields(t *testing.T) {
	expires := time.Unix(1_700_000_090, 0).UTC()
	got := adaptLease(nodehub.WriterLease{
		NodeID: "n1", HolderPanelID: "panel-a", Epoch: 3, ExpiresAt: expires,
	})
	if got.NodeID != "n1" || got.HolderPanelID != "panel-a" || got.Epoch != 3 ||
		!got.ExpiresAt.Equal(expires) {
		t.Fatalf("adaptLease = %+v", got)
	}
}
