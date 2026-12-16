package bff

// LeaseKeeper owns the in-memory half of this panel's writer leases: which
// nodes it currently writes, the epoch it must present on renew/release, and
// when the lease expires. It serialises every lease mutation behind one mutex,
// so concurrent browser writes cannot both decide to acquire the same node.
//
// Invariants:
//   - a write runs only after EnsureWrite renewed (or acquired) a live lease;
//   - a renew conflict/expiry removes the held entry immediately, so the next
//     write stops instead of using a lease another panel owns;
//   - ReleaseAll runs on shutdown while the database is still open;
//   - reads never touch this type (the guard bypasses GET/HEAD).

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"
)

// LeaseKeeperOptions is the fixed dependency set. TTL and RenewEvery are
// explicit rather than hidden constants so tests can pin the 90s/30s policy.
type LeaseKeeperOptions struct {
	Store      WriterLeaseStore
	PanelID    string
	TTL        time.Duration
	RenewEvery time.Duration
	Now        func() time.Time
	Logger     *slog.Logger
}

// LeaseKeeper is safe for concurrent use.
type LeaseKeeper struct {
	store      WriterLeaseStore
	panelID    string
	ttl        time.Duration
	renewEvery time.Duration
	now        func() time.Time
	log        *slog.Logger

	mu   sync.Mutex
	held map[string]heldLease
}

type heldLease struct {
	epoch     int64
	expiresAt time.Time
}

// NewLeaseKeeper validates the identity and timing policy. A panel id is
// mandatory: an empty holder would let every anonymous caller share a lease.
func NewLeaseKeeper(o LeaseKeeperOptions) (*LeaseKeeper, error) {
	if o.Store == nil {
		return nil, fmt.Errorf("%w: no lease repository is wired", ErrWriterLeaseUnavailable)
	}
	panelID := strings.TrimSpace(o.PanelID)
	if panelID == "" {
		return nil, fmt.Errorf("%w: panel id is empty", ErrWriterLeaseUnavailable)
	}
	if o.TTL < time.Second {
		return nil, fmt.Errorf("%w: ttl must be at least one second", ErrWriterLeaseUnavailable)
	}
	if o.RenewEvery <= 0 || o.RenewEvery >= o.TTL {
		return nil, fmt.Errorf("%w: renew interval must be positive and shorter than ttl", ErrWriterLeaseUnavailable)
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	return &LeaseKeeper{
		store:      o.Store,
		panelID:    panelID,
		ttl:        o.TTL,
		renewEvery: o.RenewEvery,
		now:        o.Now,
		log:        o.Logger,
		held:       make(map[string]heldLease),
	}, nil
}

// PanelID is the holder identity this keeper presents, useful for logs and
// tests. It is never a node id.
func (k *LeaseKeeper) PanelID() string { return k.panelID }

// EnsureWrite is the write gate. It renews a live held lease, adopts a live
// lease left by a previous process of this same panel, or acquires a free
// (absent/expired) one. A live foreign holder is returned as
// *WriterLeaseConflictError; any repository failure is
// ErrWriterLeaseUnavailable. It performs no transport work and reads no
// credential.
func (k *LeaseKeeper) EnsureWrite(ctx context.Context, nodeID string) error {
	nodeID = strings.TrimSpace(nodeID)
	if nodeID == "" {
		return fmt.Errorf("%w: node id is empty", ErrWriterLeaseUnavailable)
	}
	k.mu.Lock()
	defer k.mu.Unlock()

	now := k.now()
	held, ok := k.held[nodeID]
	if ok && held.expiresAt.After(now) {
		return k.renewLocked(ctx, nodeID, held)
	}
	if ok {
		delete(k.held, nodeID)
		k.log.Warn("writer lease expired before the next write; reacquiring",
			"node", nodeID, "epoch", held.epoch)
	}
	return k.acquireLocked(ctx, nodeID)
}

// acquireLocked takes a free lease. A conflict naming this same panel is the
// restart case: the row outlived the process, so adopt its epoch and renew
// instead of waiting for expiry. The caller holds k.mu.
func (k *LeaseKeeper) acquireLocked(ctx context.Context, nodeID string) error {
	lease, err := k.store.AcquireWriterLease(ctx, nodeID, k.panelID, k.ttl)
	if err == nil {
		k.held[nodeID] = heldLease{epoch: lease.Epoch, expiresAt: lease.ExpiresAt}
		k.log.Debug("writer lease acquired", "node", nodeID, "epoch", lease.Epoch)
		return nil
	}
	var conflict *WriterLeaseConflictError
	if errors.As(err, &conflict) && conflict.HolderPanelID == k.panelID {
		held := heldLease{epoch: conflict.Epoch, expiresAt: conflict.ExpiresAt}
		k.held[nodeID] = held
		k.log.Info("adopting this panel's existing writer lease",
			"node", nodeID, "epoch", conflict.Epoch)
		return k.renewLocked(ctx, nodeID, held)
	}
	return err
}

// renewLocked extends the held lease and updates its expiry. Any failure drops
// the held entry: a panel that cannot prove it still owns the row must stop
// writing rather than rely on the previous deadline. The caller holds k.mu.
func (k *LeaseKeeper) renewLocked(ctx context.Context, nodeID string, held heldLease) error {
	lease, err := k.store.RenewWriterLease(ctx, nodeID, k.panelID, held.epoch, k.ttl)
	if err != nil {
		delete(k.held, nodeID)
		k.log.Warn("writer lease renewal failed; writes to the node stop",
			"node", nodeID, "epoch", held.epoch, "err", err)
		return err
	}
	k.held[nodeID] = heldLease{epoch: lease.Epoch, expiresAt: lease.ExpiresAt}
	return nil
}

// RenewAll is one tick of the background loop. It renews every held lease; a
// conflict or a repository failure removes that node, so writes fail closed
// before the old TTL can be used by another panel.
func (k *LeaseKeeper) RenewAll(ctx context.Context) {
	k.mu.Lock()
	defer k.mu.Unlock()
	now := k.now()
	for nodeID, held := range k.held {
		if !held.expiresAt.After(now) {
			delete(k.held, nodeID)
			k.log.Warn("writer lease expired without renewal", "node", nodeID, "epoch", held.epoch)
			continue
		}
		_ = k.renewLocked(ctx, nodeID, held)
	}
}

// ReleaseAll drops every held lease and clears the in-memory state. It is the
// shutdown path and is deliberately best-effort: a lost lease (conflict) or a
// database failure must not prevent the process from exiting.
func (k *LeaseKeeper) ReleaseAll(ctx context.Context) {
	k.mu.Lock()
	defer k.mu.Unlock()
	for nodeID, held := range k.held {
		err := k.store.ReleaseWriterLease(ctx, nodeID, k.panelID, held.epoch)
		switch {
		case err == nil:
			k.log.Info("writer lease released", "node", nodeID, "epoch", held.epoch)
		case errors.Is(err, ErrWriterLeaseConflict):
			k.log.Warn("writer lease already belonged to another panel; not released",
				"node", nodeID, "epoch", held.epoch)
		default:
			k.log.Warn("writer lease release failed", "node", nodeID, "epoch", held.epoch, "err", err)
		}
		delete(k.held, nodeID)
	}
}

// Run renews held leases every RenewEvery until ctx is canceled. Shutdown
// release is ReleaseAll's job: stopping the loop first leaves the held map
// intact for the close path.
func (k *LeaseKeeper) Run(ctx context.Context) {
	ticker := time.NewTicker(k.renewEvery)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if ctx.Err() != nil {
				return
			}
			k.RenewAll(ctx)
		}
	}
}

// Held reports the live lease this keeper believes it owns for nodeID. It is
// a read-only snapshot for diagnostics and tests.
func (k *LeaseKeeper) Held(nodeID string) (WriterLease, bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	held, ok := k.held[strings.TrimSpace(nodeID)]
	if !ok {
		return WriterLease{}, false
	}
	return WriterLease{
		NodeID:        strings.TrimSpace(nodeID),
		HolderPanelID: k.panelID,
		Epoch:         held.epoch,
		ExpiresAt:     held.expiresAt,
	}, true
}
