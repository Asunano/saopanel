package nodehub

// Force-takeover tests. The audit sink is swapped for a recorder so the test
// asserts the security fact (node, previous holder/epoch, new holder/epoch)
// instead of a log string.

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"saopanel/internal/core/audit"
)

type leaseAuditRecorder struct {
	mu     sync.Mutex
	events []audit.Event
}

func (r *leaseAuditRecorder) Emit(_ context.Context, ev audit.Event) {
	r.mu.Lock()
	r.events = append(r.events, ev)
	r.mu.Unlock()
}

func (r *leaseAuditRecorder) list() []audit.Event {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]audit.Event(nil), r.events...)
}

// newForceFixture isolates the process audit sink for one test and restores the
// default log sink afterwards.
func newForceFixture(t *testing.T, clock *time.Time) (*Registry, *leaseAuditRecorder) {
	t.Helper()
	reg := newClockRegistry(t, clock)
	attachTestNode(t, reg, "node-1")
	recorder := &leaseAuditRecorder{}
	audit.SetSink(recorder)
	t.Cleanup(func() { audit.SetSink(audit.NewLogSink(nil)) })
	return reg, recorder
}

func TestForceWriterLeaseBumpsEpochAndAudits(t *testing.T) {
	ctx := context.Background()
	now := time.Unix(1_700_600_000, 0).UTC()
	reg, recorder := newForceFixture(t, &now)

	first, err := reg.AcquireWriterLease(ctx, "node-1", "panel-a", testLeaseTTL)
	if err != nil {
		t.Fatal(err)
	}
	forced, err := reg.ForceWriterLease(ctx, "node-1", "panel-b", testLeaseTTL, "alice")
	if err != nil {
		t.Fatalf("force: %v", err)
	}
	if forced.HolderPanelID != "panel-b" || forced.Epoch != first.Epoch+1 ||
		!forced.ExpiresAt.Equal(now.Add(testLeaseTTL)) {
		t.Fatalf("forced = %+v, want panel-b epoch %d", forced, first.Epoch+1)
	}
	stored, err := reg.WriterLease(ctx, "node-1")
	if err != nil || stored.HolderPanelID != "panel-b" || stored.Epoch != forced.Epoch {
		t.Fatalf("stored after force = %+v/%v", stored, err)
	}
	rec, _ := reg.Get("node-1")
	if rec.WriterPanelID != "panel-b" || rec.WriterEpoch != forced.Epoch {
		t.Fatalf("mirror after force = %q/%d", rec.WriterPanelID, rec.WriterEpoch)
	}

	// A live lease can still be forced, and the previous holder is locked out.
	_, err = reg.RenewWriterLease(ctx, "node-1", "panel-a", first.Epoch, testLeaseTTL)
	wantConflict(t, err, LeaseConflictNotHolder, "panel-b", forced.Epoch)

	events := recorder.list()
	if len(events) != 1 {
		t.Fatalf("audit events = %d, want 1", len(events))
	}
	assertForceAudit(t, events[0], "alice", "panel-a", first.Epoch, "panel-b", forced.Epoch)
}

func TestForceWriterLeaseAfterReleaseKeepsEpoch(t *testing.T) {
	ctx := context.Background()
	now := time.Unix(1_700_700_000, 0).UTC()
	reg, recorder := newForceFixture(t, &now)

	first, err := reg.AcquireWriterLease(ctx, "node-1", "panel-a", testLeaseTTL)
	if err != nil {
		t.Fatal(err)
	}
	if err := reg.ReleaseWriterLease(ctx, "node-1", "panel-a", first.Epoch); err != nil {
		t.Fatal(err)
	}
	// Force after a release starts from the kept epoch rather than reviving 1.
	third, err := reg.ForceWriterLease(ctx, "node-1", "panel-c", testLeaseTTL, "bob")
	if err != nil {
		t.Fatal(err)
	}
	if third.Epoch != first.Epoch+1 {
		t.Fatalf("force after release epoch = %d, want %d", third.Epoch, first.Epoch+1)
	}
	events := recorder.list()
	if len(events) != 1 {
		t.Fatalf("audit events = %d, want 1", len(events))
	}
	assertForceAudit(t, events[0], "bob", "", 0, "panel-c", third.Epoch)
	if events[0].Extra["had_previous_row"] != false {
		t.Fatalf("force-after-release previous flag = %v, want false", events[0].Extra["had_previous_row"])
	}

	if _, err := reg.ForceWriterLease(ctx, "ghost", "panel-c", testLeaseTTL, "bob"); !errors.Is(err, ErrNodeNotFound) {
		t.Fatalf("force unknown node = %v, want ErrNodeNotFound", err)
	}
}

func assertForceAudit(t *testing.T, ev audit.Event, actor, prevHolder string, prevEpoch int64, holder string, epoch int64) {
	t.Helper()
	if ev.Event != "node.writer_lease_force" || ev.Module != "nodehub" || ev.Actor != actor {
		t.Fatalf("audit event header = %q/%q/%q", ev.Event, ev.Module, ev.Actor)
	}
	if ev.Extra["node_id"] != "node-1" || ev.Extra["holder_panel_id"] != holder ||
		ev.Extra["epoch"] != epoch {
		t.Fatalf("audit new holder = %+v", ev.Extra)
	}
	if ev.Extra["previous_holder"] != prevHolder || ev.Extra["previous_epoch"] != prevEpoch {
		t.Fatalf("audit previous holder = %+v, want %s/%d", ev.Extra, prevHolder, prevEpoch)
	}
}
