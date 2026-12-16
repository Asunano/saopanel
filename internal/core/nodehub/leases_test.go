package nodehub

// Writer-lease repository tests against real SQLite. The clock is injected so
// expiry is a pure function of the test: no sleeps and no wall-clock flake.
// Every conflict assertion checks the typed error carries the live holder and
// epoch, because that payload becomes the 409/423 body.

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

const testLeaseTTL = 90 * time.Second

func newClockRegistry(t *testing.T, clock *time.Time) *Registry {
	t.Helper()
	db := openTestStore(t, filepath.Join(t.TempDir(), "panel.db"))
	t.Cleanup(func() { _ = db.Close() })
	reg := NewRegistry(RegistryOptions{
		DB:     db,
		Logger: testLogger(),
		Now:    func() time.Time { return *clock },
	})
	if err := reg.Load(context.Background()); err != nil {
		t.Fatalf("load registry: %v", err)
	}
	return reg
}

func wantConflict(t *testing.T, err error, reason LeaseConflictReason, holder string, epoch int64) *LeaseConflictError {
	t.Helper()
	var conflict *LeaseConflictError
	if !errors.As(err, &conflict) {
		t.Fatalf("error = %v (%T), want *LeaseConflictError", err, err)
	}
	if !errors.Is(err, ErrWriterLeaseConflict) {
		t.Fatalf("error %v does not unwrap to ErrWriterLeaseConflict", err)
	}
	if conflict.Reason != reason || conflict.HolderPanelID != holder || conflict.Epoch != epoch {
		t.Fatalf("conflict = %+v, want reason %s holder %s epoch %d",
			conflict, reason, holder, epoch)
	}
	return conflict
}

func TestLeaseAcquireRenewRelease(t *testing.T) {
	ctx := context.Background()
	now := time.Unix(1_700_000_000, 0).UTC()
	reg := newClockRegistry(t, &now)
	attachTestNode(t, reg, "node-1")

	lease, err := reg.AcquireWriterLease(ctx, "node-1", "panel-a", testLeaseTTL)
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}
	if lease.HolderPanelID != "panel-a" || lease.Epoch != 1 ||
		!lease.ExpiresAt.Equal(now.Add(testLeaseTTL)) {
		t.Fatalf("lease = %+v, want panel-a epoch 1 expires %s", lease, now.Add(testLeaseTTL))
	}
	stored, err := reg.WriterLease(ctx, "node-1")
	if err != nil || stored.NodeID != lease.NodeID || stored.HolderPanelID != lease.HolderPanelID ||
		stored.Epoch != lease.Epoch || !stored.ExpiresAt.Equal(lease.ExpiresAt) {
		t.Fatalf("WriterLease = %+v/%v, want %+v", stored, err, lease)
	}
	rec, _ := reg.Get("node-1")
	if rec.WriterPanelID != "panel-a" || rec.WriterEpoch != 1 {
		t.Fatalf("node mirror = %q/epoch %d, want panel-a/1", rec.WriterPanelID, rec.WriterEpoch)
	}

	now = now.Add(30 * time.Second)
	renewed, err := reg.RenewWriterLease(ctx, "node-1", "panel-a", lease.Epoch, testLeaseTTL)
	if err != nil {
		t.Fatalf("renew: %v", err)
	}
	if renewed.Epoch != 1 || renewed.HolderPanelID != "panel-a" ||
		!renewed.ExpiresAt.Equal(now.Add(testLeaseTTL)) {
		t.Fatalf("renewed = %+v, want same holder/epoch with later expiry", renewed)
	}

	if err := reg.ReleaseWriterLease(ctx, "node-1", "panel-a", renewed.Epoch); err != nil {
		t.Fatalf("release: %v", err)
	}
	if _, err := reg.WriterLease(ctx, "node-1"); !errors.Is(err, ErrWriterLeaseNotFound) {
		t.Fatalf("read after release = %v, want ErrWriterLeaseNotFound", err)
	}
	rec, _ = reg.Get("node-1")
	if rec.WriterPanelID != "" || rec.WriterEpoch != 1 {
		t.Fatalf("mirror after release = %q/epoch %d, want empty/epoch 1 kept", rec.WriterPanelID, rec.WriterEpoch)
	}

	// A release keeps the epoch counter, so the next holder does not reuse 1.
	again, err := reg.AcquireWriterLease(ctx, "node-1", "panel-b", testLeaseTTL)
	if err != nil {
		t.Fatalf("reacquire: %v", err)
	}
	if again.Epoch != 2 || again.HolderPanelID != "panel-b" {
		t.Fatalf("reacquired = %+v, want panel-b epoch 2", again)
	}
}

func TestLeaseExpiredNotRenewableAndTakeover(t *testing.T) {
	ctx := context.Background()
	now := time.Unix(1_700_100_000, 0).UTC()
	reg := newClockRegistry(t, &now)
	attachTestNode(t, reg, "node-1")

	first, err := reg.AcquireWriterLease(ctx, "node-1", "panel-a", testLeaseTTL)
	if err != nil {
		t.Fatal(err)
	}
	now = first.ExpiresAt
	stored, err := reg.WriterLease(ctx, "node-1")
	if err != nil {
		t.Fatal(err)
	}
	if !stored.Expired(now) {
		t.Fatalf("lease %+v not expired at %s", stored, now)
	}
	// The old holder cannot resurrect an expired lease; it must acquire again,
	// which may race another panel and take a new epoch.
	_, err = reg.RenewWriterLease(ctx, "node-1", "panel-a", first.Epoch, testLeaseTTL)
	wantConflict(t, err, LeaseConflictExpired, "panel-a", first.Epoch)

	taken, err := reg.AcquireWriterLease(ctx, "node-1", "panel-b", testLeaseTTL)
	if err != nil {
		t.Fatalf("takeover after expiry: %v", err)
	}
	if taken.HolderPanelID != "panel-b" || taken.Epoch != first.Epoch+1 {
		t.Fatalf("takeover = %+v, want panel-b epoch %d", taken, first.Epoch+1)
	}
	_, err = reg.RenewWriterLease(ctx, "node-1", "panel-a", first.Epoch, testLeaseTTL)
	wantConflict(t, err, LeaseConflictNotHolder, "panel-b", taken.Epoch)
	if err := reg.ReleaseWriterLease(ctx, "node-1", "panel-a", first.Epoch); err == nil {
		t.Fatal("stale holder released the new holder's lease")
	}
}

func TestLeaseWrongPanelAndStaleEpoch(t *testing.T) {
	ctx := context.Background()
	now := time.Unix(1_700_200_000, 0).UTC()
	reg := newClockRegistry(t, &now)
	attachTestNode(t, reg, "node-1")

	lease, err := reg.AcquireWriterLease(ctx, "node-1", "panel-a", testLeaseTTL)
	if err != nil {
		t.Fatal(err)
	}
	_, err = reg.RenewWriterLease(ctx, "node-1", "panel-b", lease.Epoch, testLeaseTTL)
	wantConflict(t, err, LeaseConflictNotHolder, "panel-a", lease.Epoch)
	if err := reg.ReleaseWriterLease(ctx, "node-1", "panel-b", lease.Epoch); err == nil {
		t.Fatal("wrong panel released the lease")
	}

	_, err = reg.RenewWriterLease(ctx, "node-1", "panel-a", lease.Epoch+1, testLeaseTTL)
	wantConflict(t, err, LeaseConflictEpochStale, "panel-a", lease.Epoch)
	if err := reg.ReleaseWriterLease(ctx, "node-1", "panel-a", lease.Epoch+1); err == nil {
		t.Fatal("stale epoch released the lease")
	}

	if err := reg.ReleaseWriterLease(ctx, "node-1", "panel-a", lease.Epoch); err != nil {
		t.Fatalf("correct holder release: %v", err)
	}
	if _, err := reg.RenewWriterLease(ctx, "node-1", "panel-a", lease.Epoch, testLeaseTTL); !errors.Is(err, ErrWriterLeaseNotFound) {
		t.Fatalf("renew after release = %v, want ErrWriterLeaseNotFound", err)
	}
	if err := reg.ReleaseWriterLease(ctx, "node-1", "panel-a", lease.Epoch); !errors.Is(err, ErrWriterLeaseNotFound) {
		t.Fatalf("release after release = %v, want ErrWriterLeaseNotFound", err)
	}
}

func TestLeaseAcquireConflictIsTyped(t *testing.T) {
	ctx := context.Background()
	now := time.Unix(1_700_300_000, 0).UTC()
	reg := newClockRegistry(t, &now)
	attachTestNode(t, reg, "node-1")

	lease, err := reg.AcquireWriterLease(ctx, "node-1", "panel-a", testLeaseTTL)
	if err != nil {
		t.Fatal(err)
	}
	_, err = reg.AcquireWriterLease(ctx, "node-1", "panel-b", testLeaseTTL)
	conflict := wantConflict(t, err, LeaseConflictHeld, "panel-a", lease.Epoch)
	if !conflict.ExpiresAt.Equal(lease.ExpiresAt) {
		t.Fatalf("conflict expires = %s, want %s", conflict.ExpiresAt, lease.ExpiresAt)
	}
}

type leaseContenderResult struct {
	panel string
	lease WriterLease
	err   error
}

func TestLeaseConcurrentAcquireOneWinner(t *testing.T) {
	now := time.Unix(1_700_400_000, 0).UTC()
	reg := newClockRegistry(t, &now)
	attachTestNode(t, reg, "node-1")

	results := runLeaseContenders(t, reg, 8)
	assertLeaseSingleWinner(t, reg, results)
}

// runLeaseContenders releases every goroutine at once so the acquire window
// really overlaps; the store's single connection then serialises the checks.
func runLeaseContenders(t *testing.T, reg *Registry, contenders int) []leaseContenderResult {
	t.Helper()
	ctx := context.Background()
	start := make(chan struct{})
	results := make(chan leaseContenderResult, contenders)
	var wg sync.WaitGroup
	for i := 0; i < contenders; i++ {
		panel := fmt.Sprintf("panel-%d", i)
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			lease, err := reg.AcquireWriterLease(ctx, "node-1", panel, testLeaseTTL)
			results <- leaseContenderResult{panel: panel, lease: lease, err: err}
		}()
	}
	close(start)
	wg.Wait()
	close(results)

	all := make([]leaseContenderResult, 0, contenders)
	for res := range results {
		all = append(all, res)
	}
	return all
}

func assertLeaseSingleWinner(t *testing.T, reg *Registry, results []leaseContenderResult) {
	t.Helper()
	winner := ""
	for _, res := range results {
		if res.err == nil {
			if winner != "" {
				t.Fatalf("two winners: %s and %s", winner, res.panel)
			}
			winner = res.panel
			if res.lease.Epoch != 1 {
				t.Fatalf("winner lease = %+v, want epoch 1", res.lease)
			}
		}
	}
	if winner == "" {
		t.Fatal("no contender acquired the lease")
	}
	conflicts := 0
	for _, res := range results {
		if res.err == nil {
			continue
		}
		conflicts++
		wantConflict(t, res.err, LeaseConflictHeld, winner, 1)
	}
	if conflicts != len(results)-1 {
		t.Fatalf("conflicts = %d, want %d", conflicts, len(results)-1)
	}
	stored, err := reg.WriterLease(context.Background(), "node-1")
	if err != nil || stored.HolderPanelID != winner {
		t.Fatalf("stored lease = %+v/%v, want holder %s", stored, err, winner)
	}
}

func TestLeaseValidation(t *testing.T) {
	ctx := context.Background()
	now := time.Unix(1_700_500_000, 0).UTC()
	reg := newClockRegistry(t, &now)
	attachTestNode(t, reg, "node-1")

	if _, err := reg.AcquireWriterLease(ctx, "node-1", "", testLeaseTTL); !errors.Is(err, ErrPanelIDRequired) {
		t.Fatalf("empty panel = %v, want ErrPanelIDRequired", err)
	}
	if _, err := reg.AcquireWriterLease(ctx, "node-1", "panel-a", 999*time.Millisecond); !errors.Is(err, ErrInvalidLeaseTTL) {
		t.Fatalf("sub-second ttl = %v, want ErrInvalidLeaseTTL", err)
	}
	if _, err := reg.AcquireWriterLease(ctx, "ghost", "panel-a", testLeaseTTL); !errors.Is(err, ErrNodeNotFound) {
		t.Fatalf("unknown node = %v, want ErrNodeNotFound", err)
	}
	if _, err := reg.WriterLease(ctx, "node-1"); !errors.Is(err, ErrWriterLeaseNotFound) {
		t.Fatalf("fresh node lease = %v, want ErrWriterLeaseNotFound", err)
	}
}
