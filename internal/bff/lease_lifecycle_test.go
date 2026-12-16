package bff

// Writer-lease lifecycle: expiry/takeover, loss before TTL, the background
// renew tick, shutdown release, restart adoption and the read-only bypass.

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"testing"
	"time"
)

func TestWriterLeaseExpiryAllowsTakeoverAndStopsOldHolder(t *testing.T) {
	clock := &testClock{at: time.Unix(1_700_000_000, 0).UTC()}
	repo := newFakeLeaseRepo(clock.Now)
	keeperA, _ := NewLeaseKeeper(LeaseKeeperOptions{Store: repo, PanelID: "panel-a",
		TTL: DefaultWriterLeaseTTL, RenewEvery: DefaultWriterLeaseRenewEvery, Now: clock.Now, Logger: testLogger()})
	keeperB, _ := NewLeaseKeeper(LeaseKeeperOptions{Store: repo, PanelID: "panel-b",
		TTL: DefaultWriterLeaseTTL, RenewEvery: DefaultWriterLeaseRenewEvery, Now: clock.Now, Logger: testLogger()})
	clientA, fakeA := newGuardedClient(t, keeperA)
	clientB, _ := newGuardedClient(t, keeperB)
	write := func(c *Client) error {
		_, err := c.Do(context.Background(), "http://127.0.0.1:7443", ProxyRequest{
			Method: http.MethodDelete, NodeID: "n1", Path: "/v1/files",
		})
		return err
	}
	if err := write(clientA); err != nil {
		t.Fatalf("panel A write: %v", err)
	}
	clock.Advance(DefaultWriterLeaseTTL + time.Second)

	if err := write(clientB); err != nil {
		t.Fatalf("panel B takeover after expiry: %v", err)
	}
	if lease, _ := repo.row("n1"); lease.HolderPanelID != "panel-b" || lease.Epoch != 2 {
		t.Fatalf("lease after takeover = %+v, want panel-b epoch 2", lease)
	}
	before := fakeA.calls
	err := write(clientA)
	if !errors.Is(err, ErrWriterLeaseConflict) {
		t.Fatalf("expired holder write = %v, want a conflict", err)
	}
	if fakeA.calls != before {
		t.Fatalf("expired holder still reached the agent (%d -> %d)", before, fakeA.calls)
	}
	if _, ok := keeperA.Held("n1"); ok {
		t.Fatal("keeper A still believes it holds a lease it lost")
	}
}

func TestWriterLeaseLostBeforeTTLStopsWritesReadsContinue(t *testing.T) {
	clock := &testClock{at: time.Unix(1_700_000_000, 0).UTC()}
	repo := newFakeLeaseRepo(clock.Now)
	keeperA, _ := NewLeaseKeeper(LeaseKeeperOptions{Store: repo, PanelID: "panel-a",
		TTL: DefaultWriterLeaseTTL, RenewEvery: DefaultWriterLeaseRenewEvery, Now: clock.Now, Logger: testLogger()})
	clientA, fake := newGuardedClient(t, keeperA)
	write := func() error {
		_, err := clientA.Do(context.Background(), "http://127.0.0.1:7443", ProxyRequest{
			Method: http.MethodPatch, NodeID: "n1", Path: "/v1/files/chmod",
		})
		return err
	}
	if err := write(); err != nil {
		t.Fatalf("panel A write: %v", err)
	}
	// Force takeover well before A's TTL would expire.
	repo.force("n1", "panel-b", DefaultWriterLeaseTTL)
	clock.Advance(10 * time.Second)

	before := fake.calls
	err := write()
	if !errors.Is(err, ErrWriterLeaseConflict) {
		t.Fatalf("write after force takeover = %v, want a conflict", err)
	}
	var conflict *WriterLeaseConflictError
	if !errors.As(err, &conflict) || conflict.HolderPanelID != "panel-b" {
		t.Fatalf("conflict = %+v, want the new holder panel-b", conflict)
	}
	if fake.calls != before {
		t.Fatalf("lost lease still reached the agent (%d -> %d)", before, fake.calls)
	}
	if _, ok := keeperA.Held("n1"); ok {
		t.Fatal("keeper A kept the lost lease")
	}
	// Reads never consult the lease and still work.
	if _, err := clientA.Do(context.Background(), "http://127.0.0.1:7443", ProxyRequest{
		Method: http.MethodGet, NodeID: "n1", Path: "/v1/jobs",
	}); err != nil {
		t.Fatalf("read after lease loss: %v", err)
	}
}

func TestWriterLeaseRenewAllAndRelease(t *testing.T) {
	clock := &testClock{at: time.Unix(1_700_000_000, 0).UTC()}
	repo := newFakeLeaseRepo(clock.Now)
	keeperA, _ := NewLeaseKeeper(LeaseKeeperOptions{Store: repo, PanelID: "panel-a",
		TTL: DefaultWriterLeaseTTL, RenewEvery: DefaultWriterLeaseRenewEvery, Now: clock.Now, Logger: testLogger()})
	clientA, _ := newGuardedClient(t, keeperA)
	write := func() error {
		_, err := clientA.Do(context.Background(), "http://127.0.0.1:7443", ProxyRequest{
			Method: http.MethodPost, NodeID: "n1", Path: "/v1/files/directories",
		})
		return err
	}
	if err := write(); err != nil {
		t.Fatalf("panel A write: %v", err)
	}
	clock.Advance(DefaultWriterLeaseRenewEvery)
	keeperA.RenewAll(context.Background())
	lease, _ := repo.row("n1")
	if !lease.ExpiresAt.Equal(clock.Now().Add(DefaultWriterLeaseTTL)) {
		t.Fatalf("renewed expiry = %s, want %s", lease.ExpiresAt, clock.Now().Add(DefaultWriterLeaseTTL))
	}

	// Force takeover, then one background tick must drop A's state.
	repo.force("n1", "panel-b", DefaultWriterLeaseTTL)
	keeperA.RenewAll(context.Background())
	if _, ok := keeperA.Held("n1"); ok {
		t.Fatal("RenewAll kept a lease that now belongs to panel-b")
	}

	keeperA.ReleaseAll(context.Background())
	// A's held map is empty, so release is a no-op; B still owns the row.
	if row, ok := repo.row("n1"); !ok || row.HolderPanelID != "panel-b" {
		t.Fatalf("release removed the new holder's row: %+v/%v", row, ok)
	}
}

func TestWriterLeaseReleaseOnShutdownFreesNode(t *testing.T) {
	clock := &testClock{at: time.Unix(1_700_000_000, 0).UTC()}
	repo := newFakeLeaseRepo(clock.Now)
	keeperA, _ := NewLeaseKeeper(LeaseKeeperOptions{Store: repo, PanelID: "panel-a",
		TTL: DefaultWriterLeaseTTL, RenewEvery: DefaultWriterLeaseRenewEvery, Now: clock.Now, Logger: testLogger()})
	keeperB, _ := NewLeaseKeeper(LeaseKeeperOptions{Store: repo, PanelID: "panel-b",
		TTL: DefaultWriterLeaseTTL, RenewEvery: DefaultWriterLeaseRenewEvery, Now: clock.Now, Logger: testLogger()})
	clientA, _ := newGuardedClient(t, keeperA)
	clientB, _ := newGuardedClient(t, keeperB)
	write := func(c *Client) error {
		_, err := c.Do(context.Background(), "http://127.0.0.1:7443", ProxyRequest{
			Method: http.MethodPost, NodeID: "n1", Path: "/v1/files/mkdir",
		})
		return err
	}
	if err := write(clientA); err != nil {
		t.Fatalf("panel A write: %v", err)
	}
	keeperA.ReleaseAll(context.Background())
	if _, ok := repo.row("n1"); ok {
		t.Fatal("release left the lease row behind")
	}
	if err := write(clientB); err != nil {
		t.Fatalf("panel B write after release: %v", err)
	}
	lease, _ := repo.row("n1")
	if lease.HolderPanelID != "panel-b" || lease.Epoch != 2 {
		t.Fatalf("lease after handoff = %+v, want panel-b epoch 2", lease)
	}
}

func TestWriterLeaseAdoptsOwnLeaseAcrossRestart(t *testing.T) {
	clock := &testClock{at: time.Unix(1_700_000_000, 0).UTC()}
	repo := newFakeLeaseRepo(clock.Now)
	first, _ := NewLeaseKeeper(LeaseKeeperOptions{Store: repo, PanelID: "panel-a",
		TTL: DefaultWriterLeaseTTL, RenewEvery: DefaultWriterLeaseRenewEvery, Now: clock.Now, Logger: testLogger()})
	client, _ := newGuardedClient(t, first)
	write := func(c *Client) error {
		_, err := c.Do(context.Background(), "http://127.0.0.1:7443", ProxyRequest{
			Method: http.MethodPost, NodeID: "n1", Path: "/v1/files/mkdir",
		})
		return err
	}
	if err := write(client); err != nil {
		t.Fatalf("first process write: %v", err)
	}
	// A new keeper for the same panel starts with no in-memory state.
	restarted, _ := NewLeaseKeeper(LeaseKeeperOptions{Store: repo, PanelID: "panel-a",
		TTL: DefaultWriterLeaseTTL, RenewEvery: DefaultWriterLeaseRenewEvery, Now: clock.Now, Logger: testLogger()})
	client2, _ := newGuardedClient(t, restarted)
	if err := write(client2); err != nil {
		t.Fatalf("restarted panel write: %v", err)
	}
	lease, _ := repo.row("n1")
	if lease.HolderPanelID != "panel-a" || lease.Epoch != 1 {
		t.Fatalf("lease after restart = %+v, want the same panel and epoch", lease)
	}
	if held, ok := restarted.Held("n1"); !ok || held.Epoch != 1 {
		t.Fatalf("restarted keeper held = %+v/%v, want epoch 1", held, ok)
	}
}

func TestWriterLeaseReadOnlyPanelDoesNotAcquire(t *testing.T) {
	clock := &testClock{at: time.Unix(1_700_000_000, 0).UTC()}
	repo := newFakeLeaseRepo(clock.Now)
	keeper, _ := NewLeaseKeeper(LeaseKeeperOptions{Store: repo, PanelID: "panel-a",
		TTL: DefaultWriterLeaseTTL, RenewEvery: DefaultWriterLeaseRenewEvery, Now: clock.Now, Logger: testLogger()})
	c := New(filepath.Join(t.TempDir(), "absent.token"), testLogger())
	fake := &fakeTransport{err: ErrReadOnly}
	c.installTransport(fake)
	c.UseWriterLease(keeper)
	c.SetReadOnly("pc_test", []string{"*:read"})

	if _, err := c.Do(context.Background(), "http://127.0.0.1:7443", ProxyRequest{
		Method: http.MethodPost, NodeID: "n1", Path: "/v1/files/mkdir",
	}); !errors.Is(err, ErrReadOnly) {
		t.Fatalf("read-only write err = %v, want ErrReadOnly", err)
	}
	if acquire, _, _ := repo.counts(); acquire != 0 {
		t.Fatalf("read-only panel acquired a lease %d time(s)", acquire)
	}
}
