package site

// What to do about a change that was started and never finished.
//
// The panel was killed between writing the configuration on the node and
// recording the outcome. All that is left is a pending row, and it holds a
// question: did the change happen?
//
// The question is answered by looking at the file on the node, not by
// guessing. The panel may not even be on that machine.
//
// There are three answers and each one has a different consequence:
//
//   - the file is the target's: the change was written, but the panel does
//     not know whether nginx is serving it. The panel cannot tell, because
//     `nginx -t` reads the disk and the master may still be running the old
//     configuration. So the target is written again and reloaded, and only
//     then is the version committed. Writing it again is harmless - it is the
//     same bytes - and it is what turns "on disk" into "serving".
//
//   - the file is the base's: the change was never written. The base is put
//     back and reloaded, and the version is marked rolled back.
//
//   - the file is neither: something else wrote it, or the file was edited
//     by hand. The version is marked failed and nothing is overwritten. A
//     person has to look at it.
//
// The agent being offline is not an answer at all: the pending row stays, and
// the question is asked again when the node comes back.

import (
	"context"
	"fmt"

	sitemodel "saopanel/internal/site"
)

// ReconcileResult is what the reconciler did, for the log and the tests.
type ReconcileResult struct {
	// SiteID is the site the pending version belongs to.
	SiteID string
	// Version is the version number.
	Version int
	// Outcome is one of: committed, rolled_back, failed, skipped.
	Outcome string
	// Msg says why, in words.
	Msg string
}

// The outcomes a reconciler can reach.
const (
	// ReconcileCommitted: the target is now the current version.
	ReconcileCommitted = "committed"
	// ReconcileRolledBack: the change did not happen and the base is back.
	ReconcileRolledBack = "rolled_back"
	// ReconcileFailed: the outcome could not be decided. A person has to
	// look at it.
	ReconcileFailed = "failed"
	// ReconcileSkipped: the node is not reachable, so the question stays
	// open.
	ReconcileSkipped = "skipped"
)

// ReconcileSiteVersions asks about every pending change and acts on the
// answer.
//
// It is called when the panel starts. A panel that was killed mid-change
// comes back and finds out what happened.
func (m *Module) ReconcileSiteVersions(ctx context.Context) ([]ReconcileResult, error) {
	versions, err := m.versionStore()
	if err != nil {
		return nil, err
	}
	pending, err := versions.ListPending(ctx)
	if err != nil {
		return nil, err
	}
	if len(pending) == 0 {
		return nil, nil
	}
	out := make([]ReconcileResult, 0, len(pending))
	for _, v := range pending {
		res := m.reconcileOne(ctx, versions, v)
		out = append(out, res)
	}
	return out, nil
}

// reconcileOne answers the question for one pending version.
func (m *Module) reconcileOne(ctx context.Context, versions VersionStore, v sitemodel.Version) ReconcileResult {
	res := ReconcileResult{SiteID: v.SiteID, Version: v.Version}

	// The same lock a change takes. A reconciliation that ran in the middle
	// of a change would be reading a file that is being written.
	lock := m.lockFor(v.SiteID)
	if !lock.tryLock() {
		res.Outcome = ReconcileSkipped
		res.Msg = "the site is being changed"
		return res
	}
	defer lock.unlock()

	// The node has to be reachable. Without it there is no answer, and the
	// pending row stays where it is.
	stat, err := m.statOnNode(ctx, v.SiteID)
	if err != nil {
		res.Outcome = ReconcileSkipped
		res.Msg = err.Error()
		m.log().Warn("site.reconcile.skipped", "id", v.SiteID, "version", v.Version, "err", err)
		return res
	}

	switch {
	case stat.Exists && stat.SHA256 == v.SHA256:
		return m.reconcileTarget(ctx, versions, v, res)
	case stat.Exists && v.BaseVersion > 0:
		return m.reconcileBase(ctx, versions, v, res, stat)
	default:
		// The file is not what we wrote and not what was there before.
		// Nobody overwrites it: a person has to decide.
		res.Outcome = ReconcileFailed
		res.Msg = "the file on the node is neither the change nor the version it replaced"
		m.markFailed(ctx, versions, v, res.Msg)
		return res
	}
}

// reconcileTarget handles the case where the target's bytes are on the node.
//
// The change was written, but the panel does not know whether nginx is
// serving it: the crash could have come between the write and the reload.
// The file is written again and reloaded, because "on disk" and "serving" are
// different things and only the second one is what the operator sees.
//
// The write is idempotent - the same bytes - so repeating it cannot make
// things worse.
func (m *Module) reconcileTarget(ctx context.Context, versions VersionStore, v sitemodel.Version, res ReconcileResult) ReconcileResult {
	if err := m.applyConf(ctx, v.SiteID, v.Conf); err != nil {
		// The target cannot be served. The base is put back instead, and the
		// change is recorded as rolled back: the site is serving what it
		// was serving, and the operator can see that the change did not
		// take.
		return m.reconcileToBase(ctx, versions, v, res, "the new configuration could not be applied: "+err.Error())
	}
	if _, err := versions.CommitVersion(ctx, v.SiteID, v.Version); err != nil {
		res.Outcome = ReconcileFailed
		res.Msg = "the configuration is serving but the version could not be committed: " + err.Error()
		m.markFailed(ctx, versions, v, res.Msg)
		return res
	}
	res.Outcome = ReconcileCommitted
	res.Msg = "the change was on the node and is now serving and recorded"
	m.log().Info("site.reconcile.committed", "id", v.SiteID, "version", v.Version)
	return res
}

// reconcileBase handles the case where the base's bytes are on the node.
//
// The change was never written, so the version is rolled back and nothing
// else happens. The file is written again and reloaded anyway, so that the
// node and the database agree: the disk holds what the base says it holds.
func (m *Module) reconcileBase(ctx context.Context, versions VersionStore, v sitemodel.Version, res ReconcileResult, stat nodeStat) ReconcileResult {
	base, err := versions.GetVersion(ctx, v.SiteID, v.BaseVersion)
	if err != nil {
		res.Outcome = ReconcileFailed
		res.Msg = fmt.Sprintf("the file is the previous version but it could not be read: %v", err)
		m.markFailed(ctx, versions, v, res.Msg)
		return res
	}
	if base.SHA256 != "" && stat.SHA256 != base.SHA256 {
		// The file is neither the target nor the base. It was edited by
		// hand, or by something else. It is not overwritten.
		res.Outcome = ReconcileFailed
		res.Msg = "the file on the node does not match the version it replaced"
		m.markFailed(ctx, versions, v, res.Msg)
		return res
	}
	return m.reconcileToBase(ctx, versions, v, res, "the change was never written")
}

// reconcileToBase puts the base back and rolls the version back.
func (m *Module) reconcileToBase(ctx context.Context, versions VersionStore, v sitemodel.Version, res ReconcileResult, why string) ReconcileResult {
	if v.BaseVersion > 0 {
		base, err := versions.GetVersion(ctx, v.SiteID, v.BaseVersion)
		if err == nil && base.Conf != "" {
			if err := m.applyConf(ctx, v.SiteID, base.Conf); err != nil {
				res.Outcome = ReconcileFailed
				res.Msg = why + "; the previous version could not be applied either: " + err.Error()
				m.markFailed(ctx, versions, v, res.Msg)
				return res
			}
		}
	}
	if err := versions.RollbackVersion(ctx, v.SiteID, v.Version); err != nil {
		res.Outcome = ReconcileFailed
		res.Msg = why + "; the version could not be rolled back: " + err.Error()
		m.markFailed(ctx, versions, v, res.Msg)
		return res
	}
	res.Outcome = ReconcileRolledBack
	res.Msg = why
	m.log().Warn("site.reconcile.rolled_back", "id", v.SiteID, "version", v.Version, "why", why)
	return res
}

// markFailed records that a change's outcome could not be decided.
func (m *Module) markFailed(ctx context.Context, versions VersionStore, v sitemodel.Version, note string) {
	if err := versions.MarkVersionFailed(ctx, v.SiteID, v.Version, note); err != nil {
		m.log().Error("site.reconcile.mark_failed", "id", v.SiteID, "version", v.Version, "err", err)
		return
	}
	m.log().Error("site.reconcile.failed", "id", v.SiteID, "version", v.Version, "note", note)
}
