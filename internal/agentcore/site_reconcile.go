package agentcore

// P3c-1: the pending-version reconciler.
//
// A site write records its pending version before it touches the host. If the
// process dies between that insert and CommitVersion, the row is the only
// evidence of what was being attempted, and nobody else can decide whether the
// bytes reached the file. The agent can, because the file is its own: compare
// the digest on disk with the target and with the version the site row still
// points at, then record the answer.
//
// The decision is deliberately conservative. Only an exact match is committed
// or rolled back; anything else becomes failed with a note, and the file is
// left where it is. Re-applying an unproven configuration would be a second
// write to the host at exactly the moment the node is already in doubt.
//
// The pass takes the per-site write lock without waiting. A site that a live
// request is changing is skipped, not blocked: the next pass sees whatever the
// request left behind, and an HTTP writer must never queue behind a sweep.

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"saopanel/internal/core/audit"
	"saopanel/internal/core/siterepo"
)

const (
	// SiteReconcileEvery is the background cadence: one pass at startup and
	// one every five minutes. The interval is an argument to ReconcileLoop as
	// well, so a test can shorten it without adding a configuration item.
	SiteReconcileEvery = 5 * time.Minute

	siteReconcileEvent = "site.reconcile"

	// The note is the answer an operator reads on the failed/rolled-back row.
	reconcileNoteSiteMissing = "site_missing"
	reconcileNoteConfMissing = "conf_missing"
	reconcileNoteDiskBase    = "disk_base"
	reconcileNoteDiskUnknown = "disk_unknown"

	reconcileResultCommitted  = "committed"
	reconcileResultRolledBack = "rolled_back"
	reconcileResultFailed     = "failed"
)

// ReconcileSites settles every pending site version it can decide and returns
// how many it settled. It is a no-op when the agent has no site store or no
// site manager: a server built without either has nothing to reconcile, and an
// empty answer must not look like "there was nothing pending".
//
// One bad row does not stop the sweep. The first error is joined with the rest
// and returned after every pending version has been looked at, so one corrupt
// row cannot keep the others pending forever. A version whose site is being
// written right now is skipped without an error.
func (s *APIServer) ReconcileSites(ctx context.Context) (int, error) {
	if s == nil || s.db == nil || s.agent == nil || s.agent.site == nil {
		return 0, nil
	}
	repo := siterepo.New(s.db.SQL(), s.agent.NodeID(), s.now)
	pending, err := repo.ListPending(ctx)
	if err != nil {
		return 0, fmt.Errorf("site reconcile: list pending: %w", err)
	}

	settled := 0
	var errs []error
	for _, v := range pending {
		if err := ctx.Err(); err != nil {
			errs = append(errs, err)
			break
		}
		ok, err := s.reconcileVersion(ctx, repo, v)
		if err != nil {
			errs = append(errs, fmt.Errorf("site %s version %d: %w", v.SiteID, v.Version, err))
			continue
		}
		if ok {
			settled++
		}
	}
	return settled, errors.Join(errs...)
}

// ReconcileLoop runs one pass immediately and then one per interval until ctx
// is done. It is meant for a goroutine started by cmd/agent after the listener
// is up, so startup never waits for nginx, the disk or a pending row. A zero or
// negative interval keeps SiteReconcileEvery.
func (s *APIServer) ReconcileLoop(ctx context.Context, every time.Duration) {
	if s == nil {
		return
	}
	if every <= 0 {
		every = SiteReconcileEvery
	}
	s.reconcilePass(ctx, "startup")
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.reconcilePass(ctx, "periodic")
		}
	}
}

// reconcilePass is one loop iteration: errors go to the log, never to a caller
// that has no request to fail.
func (s *APIServer) reconcilePass(ctx context.Context, why string) {
	settled, err := s.ReconcileSites(ctx)
	if err != nil {
		if ctx.Err() != nil {
			return // shutdown: a cancelled pass is not a failed pass
		}
		s.log.Error("agent reconcile: sites", "when", why, "err", err)
		return
	}
	if settled > 0 {
		s.log.Info("agent reconcile: sites settled", "when", why, "count", settled)
	}
}

// reconcileVersion decides one pending version while holding its site lock.
// The second result is false when another writer owns the site: the row stays
// pending and the next pass tries again.
func (s *APIServer) reconcileVersion(ctx context.Context, repo *siterepo.Repo,
	pending siterepo.Version) (bool, error) {
	unlock, ok := tryLockSiteUpdate(pending.SiteID)
	if !ok {
		return false, nil
	}
	defer unlock()

	site, err := repo.GetSite(ctx, pending.SiteID)
	if err != nil {
		if !errors.Is(err, siterepo.ErrNotFound) {
			return false, err
		}
		if err := repo.MarkFailed(ctx, pending.SiteID, pending.Version,
			reconcileNoteSiteMissing); err != nil {
			return false, err
		}
		s.emitSiteReconcile(ctx, pending, reconcileResultFailed)
		return true, nil
	}

	stat := s.agent.site.Stat(pending.SiteID)
	if !stat.OK {
		// The file could not be read. That is "not decidable", not "wrong":
		// the version stays pending and a later pass asks again.
		return false, fmt.Errorf("stat configuration %s: %s", stat.Code, stat.Msg)
	}

	result, err := s.settleAgainstDisk(ctx, repo, pending, site, stat)
	if err != nil {
		return false, err
	}
	s.emitSiteReconcile(ctx, pending, result)
	return true, nil
}

// settleAgainstDisk maps the three answers on disk onto the three terminal
// states. The pending row is the target; the site row names the version that
// was current before the attempt, whose bytes are the base.
func (s *APIServer) settleAgainstDisk(ctx context.Context, repo *siterepo.Repo,
	pending siterepo.Version, site siterepo.Site, stat SiteStatResult) (string, error) {
	if !stat.Exists {
		return reconcileResultFailed,
			repo.MarkFailed(ctx, pending.SiteID, pending.Version, reconcileNoteConfMissing)
	}
	if stat.SHA256 == pending.SHA256 {
		// The file is already the target: finish the transaction rather than
		// writing the same bytes again.
		_, err := repo.CommitVersion(ctx, pending.SiteID, pending.Version)
		return reconcileResultCommitted, err
	}

	current, err := repo.GetVersion(ctx, pending.SiteID, site.Version)
	if err != nil {
		return "", err
	}
	if stat.SHA256 == current.SHA256 {
		return reconcileResultRolledBack,
			repo.RollbackVersion(ctx, pending.SiteID, pending.Version, reconcileNoteDiskBase)
	}
	return reconcileResultFailed,
		repo.MarkFailed(ctx, pending.SiteID, pending.Version, reconcileNoteDiskUnknown)
}

// emitSiteReconcile writes the one audit row per settled version. It is
// written after the terminal state, so a failed audit attempt cannot announce
// an outcome that was never recorded.
func (s *APIServer) emitSiteReconcile(ctx context.Context, pending siterepo.Version, result string) {
	audit.Emit(ctx, audit.Event{
		Event: siteReconcileEvent,
		Path:  "site:" + pending.SiteID,
		Extra: map[string]any{
			"result":  result,
			"version": pending.Version,
			"site":    pending.SiteID,
		},
	})
}

// tryLockSiteUpdate is lockSiteUpdate without the wait. It shares the per-site
// map so the sweep and an HTTP write can never touch one site at the same time.
func tryLockSiteUpdate(id string) (func(), bool) {
	siteUpdateLocks.mu.Lock()
	mu, ok := siteUpdateLocks.m[id]
	if !ok {
		mu = &sync.Mutex{}
		siteUpdateLocks.m[id] = mu
	}
	siteUpdateLocks.mu.Unlock()
	if !mu.TryLock() {
		return nil, false
	}
	return mu.Unlock, true
}
