package bff

// Writer-lease guard behaviour for the common paths: reads bypass the gate, the
// first write acquires, a second write renews, and another panel is refused
// with the typed conflict before its transport is reached.

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"testing"
	"time"
)

func TestWriterLeaseReadsBypassTheGuard(t *testing.T) {
	clock := &testClock{at: time.Unix(1_700_000_000, 0).UTC()}
	repo := newFakeLeaseRepo(clock.Now)
	keeper, err := NewLeaseKeeper(LeaseKeeperOptions{
		Store: repo, PanelID: "panel-a",
		TTL: DefaultWriterLeaseTTL, RenewEvery: DefaultWriterLeaseRenewEvery,
		Now: clock.Now, Logger: testLogger(),
	})
	if err != nil {
		t.Fatal(err)
	}
	c, fake := newGuardedClient(t, keeper)

	for _, method := range []string{http.MethodGet, http.MethodHead, "", "OPTIONS"} {
		if _, err := c.Do(context.Background(), "http://127.0.0.1:7443", ProxyRequest{
			Method: method, NodeID: "n1", Path: "/v1/jobs",
		}); err != nil {
			t.Fatalf("%s read: %v", method, err)
		}
	}
	// The streaming read (log tail) is a GET too.
	streamFake := &fakeTransport{streamResp: &http.Response{StatusCode: http.StatusOK, Body: http.NoBody}}
	c.installTransport(streamFake)
	c.UseWriterLease(keeper)
	if _, err := c.Stream(context.Background(), "http://127.0.0.1:7443", ProxyRequest{
		Method: http.MethodGet, NodeID: "n1", Path: "/v1/logs/tail/stream",
	}); err != nil {
		t.Fatalf("stream read: %v", err)
	}

	if acquire, renew, release := repo.counts(); acquire != 0 || renew != 0 || release != 0 {
		t.Fatalf("read touched the lease repository: acquire=%d renew=%d release=%d", acquire, renew, release)
	}
	if fake.calls == 0 {
		t.Fatal("read did not reach the inner transport")
	}
}

func TestWriterLeaseFirstWriteAcquiresThenRenews(t *testing.T) {
	clock := &testClock{at: time.Unix(1_700_000_000, 0).UTC()}
	repo := newFakeLeaseRepo(clock.Now)
	keeper, err := NewLeaseKeeper(LeaseKeeperOptions{
		Store: repo, PanelID: "panel-a",
		TTL: DefaultWriterLeaseTTL, RenewEvery: DefaultWriterLeaseRenewEvery,
		Now: clock.Now, Logger: testLogger(),
	})
	if err != nil {
		t.Fatal(err)
	}
	c, fake := newGuardedClient(t, keeper)

	write := func() {
		t.Helper()
		if _, err := c.Do(context.Background(), "http://127.0.0.1:7443", ProxyRequest{
			Method: http.MethodPost, NodeID: "n1", Path: "/v1/files/directories",
		}); err != nil {
			t.Fatalf("write: %v", err)
		}
	}
	write()
	acquire, renew, _ := repo.counts()
	if acquire != 1 || renew != 0 {
		t.Fatalf("first write acquire/renew = %d/%d, want 1/0", acquire, renew)
	}
	first, ok := keeper.Held("n1")
	if !ok || first.Epoch != 1 || first.HolderPanelID != "panel-a" {
		t.Fatalf("held lease = %+v/%v, want panel-a epoch 1", first, ok)
	}

	clock.Advance(30 * time.Second)
	write()
	acquire, renew, _ = repo.counts()
	if acquire != 1 || renew != 1 {
		t.Fatalf("second write acquire/renew = %d/%d, want 1/1", acquire, renew)
	}
	second, _ := keeper.Held("n1")
	if second.Epoch != first.Epoch || !second.ExpiresAt.Equal(clock.Now().Add(DefaultWriterLeaseTTL)) {
		t.Fatalf("renewed lease = %+v, want same epoch and a new deadline", second)
	}
	if fake.calls != 2 {
		t.Fatalf("inner transport calls = %d, want 2", fake.calls)
	}
}

func TestWriterLeaseSecondPanelConflicts(t *testing.T) {
	clock := &testClock{at: time.Unix(1_700_000_000, 0).UTC()}
	repo := newFakeLeaseRepo(clock.Now)
	keeperA, err := NewLeaseKeeper(LeaseKeeperOptions{Store: repo, PanelID: "panel-a",
		TTL: DefaultWriterLeaseTTL, RenewEvery: DefaultWriterLeaseRenewEvery, Now: clock.Now, Logger: testLogger()})
	if err != nil {
		t.Fatal(err)
	}
	keeperB, err := NewLeaseKeeper(LeaseKeeperOptions{Store: repo, PanelID: "panel-b",
		TTL: DefaultWriterLeaseTTL, RenewEvery: DefaultWriterLeaseRenewEvery, Now: clock.Now, Logger: testLogger()})
	if err != nil {
		t.Fatal(err)
	}
	clientA, _ := newGuardedClient(t, keeperA)
	clientB, fakeB := newGuardedClient(t, keeperB)
	write := func(c *Client) error {
		_, err := c.Do(context.Background(), "http://127.0.0.1:7443", ProxyRequest{
			Method: http.MethodPut, NodeID: "n1", Path: "/v1/files/content",
		})
		return err
	}
	if err := write(clientA); err != nil {
		t.Fatalf("panel A write: %v", err)
	}
	err = write(clientB)
	if !errors.Is(err, ErrWriterLeaseConflict) {
		t.Fatalf("panel B err = %v, want ErrWriterLeaseConflict", err)
	}
	var conflict *WriterLeaseConflictError
	if !errors.As(err, &conflict) {
		t.Fatalf("panel B err = %T, want *WriterLeaseConflictError", err)
	}
	if conflict.HolderPanelID != "panel-a" || conflict.Epoch != 1 || conflict.NodeID != "n1" {
		t.Fatalf("conflict = %+v, want holder panel-a epoch 1 node n1", conflict)
	}
	if fakeB.calls != 0 {
		t.Fatalf("panel B reached the agent %d time(s), want 0", fakeB.calls)
	}
}

// TestWriterLeaseConcurrentWritesDoNotDeadlock: the keeper serialises the
// acquire decision, so a burst of writes produces one acquire and N-1 renews
// instead of racing to create duplicate epochs. A regression that re-locks the
// mutex from a locked helper would hang here rather than pass.
func TestWriterLeaseConcurrentWritesDoNotDeadlock(t *testing.T) {
	clock := &testClock{at: time.Unix(1_700_000_000, 0).UTC()}
	repo := newFakeLeaseRepo(clock.Now)
	keeper, err := NewLeaseKeeper(LeaseKeeperOptions{
		Store: repo, PanelID: "panel-a",
		TTL: DefaultWriterLeaseTTL, RenewEvery: DefaultWriterLeaseRenewEvery,
		Now: clock.Now, Logger: testLogger(),
	})
	if err != nil {
		t.Fatal(err)
	}
	const writers = 8
	var wg sync.WaitGroup
	errs := make(chan error, writers)
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- keeper.EnsureWrite(context.Background(), "n1")
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent EnsureWrite: %v", err)
		}
	}
	acquire, renew, _ := repo.counts()
	if acquire != 1 || renew != writers-1 {
		t.Fatalf("acquire/renew = %d/%d, want 1/%d", acquire, renew, writers-1)
	}
	if held, ok := keeper.Held("n1"); !ok || held.Epoch != 1 {
		t.Fatalf("held = %+v/%v, want one epoch-1 lease", held, ok)
	}
}

// TestWriterLeaseRepositoryFailureFailsClosed: when the panel cannot read or
// write the lease row, the mutation must stop at the guard (503), not fall
// through to the agent on the assumption that no lease means no owner.
func TestWriterLeaseRepositoryFailureFailsClosed(t *testing.T) {
	clock := &testClock{at: time.Unix(1_700_000_000, 0).UTC()}
	repo := newFakeLeaseRepo(clock.Now)
	repo.err = ErrWriterLeaseUnavailable
	keeper, err := NewLeaseKeeper(LeaseKeeperOptions{
		Store: repo, PanelID: "panel-a",
		TTL: DefaultWriterLeaseTTL, RenewEvery: DefaultWriterLeaseRenewEvery,
		Now: clock.Now, Logger: testLogger(),
	})
	if err != nil {
		t.Fatal(err)
	}
	c, fake := newGuardedClient(t, keeper)
	if _, err := c.Do(context.Background(), "http://127.0.0.1:7443", ProxyRequest{
		Method: http.MethodPost, NodeID: "n1", Path: "/v1/files/mkdir",
	}); !errors.Is(err, ErrWriterLeaseUnavailable) {
		t.Fatalf("write with a dead lease repository = %v, want ErrWriterLeaseUnavailable", err)
	}
	if fake.calls != 0 {
		t.Fatalf("write reached the agent %d time(s) with no lease proof", fake.calls)
	}
}
