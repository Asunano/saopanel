package bff

// Shared doubles for the writer-lease guard tests: an in-memory repository that
// mirrors nodehub's conflict/expiry/epoch rules and an injectable clock. The
// fake transport lives in transport_test.go because the other BFF tests use it
// too.

import (
	"context"
	"fmt"
	"net/http"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

type testClock struct {
	at time.Time
}

func (c *testClock) Now() time.Time          { return c.at }
func (c *testClock) Advance(d time.Duration) { c.at = c.at.Add(d) }

// fakeLeaseRepo is the in-memory node_writer_leases table. Every mutation is
// mutex-guarded so a concurrency assertion cannot race.
type fakeLeaseRepo struct {
	mu   sync.Mutex
	now  func() time.Time
	rows map[string]WriterLease
	last map[string]int64

	acquires int
	renews   int
	releases int

	// err, when set, makes every mutation fail: a database outage must fail
	// the write closed without reaching the agent.
	err error
}

func newFakeLeaseRepo(now func() time.Time) *fakeLeaseRepo {
	return &fakeLeaseRepo{now: now, rows: map[string]WriterLease{}, last: map[string]int64{}}
}

func (f *fakeLeaseRepo) AcquireWriterLease(_ context.Context, nodeID, panelID string, ttl time.Duration) (WriterLease, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.acquires++
	if f.err != nil {
		return WriterLease{}, f.err
	}
	now := f.now()
	if row, ok := f.rows[nodeID]; ok && !row.Expired(now) {
		return WriterLease{}, &WriterLeaseConflictError{
			NodeID: nodeID, HolderPanelID: row.HolderPanelID,
			Epoch: row.Epoch, ExpiresAt: row.ExpiresAt,
		}
	}
	epoch := f.last[nodeID] + 1
	f.last[nodeID] = epoch
	lease := WriterLease{NodeID: nodeID, HolderPanelID: panelID, Epoch: epoch, ExpiresAt: now.Add(ttl)}
	f.rows[nodeID] = lease
	return lease, nil
}

func (f *fakeLeaseRepo) RenewWriterLease(_ context.Context, nodeID, panelID string, epoch int64, ttl time.Duration) (WriterLease, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.renews++
	if f.err != nil {
		return WriterLease{}, f.err
	}
	row, ok := f.rows[nodeID]
	if !ok {
		return WriterLease{}, fmt.Errorf("%w: no lease row", ErrWriterLeaseUnavailable)
	}
	now := f.now()
	if row.HolderPanelID != panelID || row.Epoch != epoch || row.Expired(now) {
		return WriterLease{}, &WriterLeaseConflictError{
			NodeID: nodeID, HolderPanelID: row.HolderPanelID,
			Epoch: row.Epoch, ExpiresAt: row.ExpiresAt,
		}
	}
	row.ExpiresAt = now.Add(ttl)
	f.rows[nodeID] = row
	return row, nil
}

func (f *fakeLeaseRepo) ReleaseWriterLease(_ context.Context, nodeID, panelID string, epoch int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.releases++
	if f.err != nil {
		return f.err
	}
	row, ok := f.rows[nodeID]
	if !ok {
		return fmt.Errorf("%w: no lease row", ErrWriterLeaseUnavailable)
	}
	if row.HolderPanelID != panelID || row.Epoch != epoch {
		return &WriterLeaseConflictError{
			NodeID: nodeID, HolderPanelID: row.HolderPanelID,
			Epoch: row.Epoch, ExpiresAt: row.ExpiresAt,
		}
	}
	delete(f.rows, nodeID)
	return nil
}

// force mirrors the explicit takeover: new holder, new epoch, live TTL.
func (f *fakeLeaseRepo) force(nodeID, panelID string, ttl time.Duration) WriterLease {
	f.mu.Lock()
	defer f.mu.Unlock()
	epoch := f.last[nodeID] + 1
	f.last[nodeID] = epoch
	lease := WriterLease{NodeID: nodeID, HolderPanelID: panelID, Epoch: epoch, ExpiresAt: f.now().Add(ttl)}
	f.rows[nodeID] = lease
	return lease
}

func (f *fakeLeaseRepo) row(nodeID string) (WriterLease, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	row, ok := f.rows[nodeID]
	return row, ok
}

func (f *fakeLeaseRepo) counts() (acquire, renew, release int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.acquires, f.renews, f.releases
}

// newGuardedClient builds a client whose transport is a fake, then wraps it in
// the lease guard exactly as the composition root does.
func newGuardedClient(t *testing.T, keeper *LeaseKeeper) (*Client, *fakeTransport) {
	t.Helper()
	c := New(filepath.Join(t.TempDir(), "absent.token"), testLogger())
	fake := &fakeTransport{resp: Response{Status: http.StatusOK, Body: []byte(`{"ok":true}`)}}
	c.installTransport(fake)
	c.UseWriterLease(keeper)
	return c, fake
}
