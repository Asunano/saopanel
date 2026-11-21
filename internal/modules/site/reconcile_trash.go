package site

// What to do about a delete that was started and never finished.
//
// The delete of a site is three steps:
//
//	1 the trash entry is written
//	2 the configuration is archived on the node
//	3 the row is removed and the version is marked trashed
//
// A panel killed between them leaves a state that no single table describes:
// the trash entry says the site was deleted, the row says it is still there,
// and the node has the configuration in its trash or still has it in place.
// Somebody has to look, and it is the panel itself, on the next start.
//
// The question is 'did the delete happen', and it is answered the same way
// the pending versions are answered: by looking at the node, not by guessing
// and not by reading the node's disk from the panel.
//
// There are three answers:
//
//   - the site is gone from the row: the delete finished, and the trash
//     entry is a perfectly ordinary entry waiting for its thirty days.
//     Nothing is done.
//
//   - the site is still in the row, and the configuration is not on the node:
//     the node archived it and the panel died before it could remove the
//     row. The configuration goes back where it came from, and the trash
//     entry is removed. The site is whole again.
//
//   - the site is still in the row, and the configuration is on the node with
//     the bytes the trash entry holds: the node never archived it. The
//     trash entry described a deletion that did not happen, so it goes away
//     and the site is left alone.
//
// The one case that is not answered is the one where the file on the node is
// neither what the trash entry holds nor absent: somebody edited it by hand.
// It is not overwritten, and the entry is marked failed so that a person has
// to look at it.
//
// The node being offline is not an answer at all: the entry stays, and the
// question is asked again when the node comes back.

import (
	"context"
	"fmt"

	sitemodel "saopanel/internal/site"
)

// TrashReconcileResult is what the reconciler did about one trash entry.
type TrashReconcileResult struct {
	// SiteID is the site the entry belongs to.
	SiteID string
	// TrashID is the entry itself.
	TrashID string
	// Outcome is one of: settled, restored, discarded, failed, skipped.
	Outcome string
	// Msg says why, in words.
	Msg string
}

// The outcomes a trash reconciler can reach.
const (
	// TrashReconcileSettled: the delete had already finished, and the entry
	// is an ordinary one in the recycle bin.
	TrashReconcileSettled = "settled"
	// TrashReconcileRestored: the configuration went back to the node and
	// the entry was removed. The site is whole again.
	TrashReconcileRestored = "restored"
	// TrashReconcileDiscarded: the deletion never happened, so the entry
	// that described it was removed.
	TrashReconcileDiscarded = "discarded"
	// TrashReconcileFailed: the outcome could not be decided. A person has
	// to look at it.
	TrashReconcileFailed = "failed"
	// TrashReconcileSkipped: the node is not reachable, so the question
	// stays open.
	TrashReconcileSkipped = "skipped"
)

// ReconcileSiteTrash asks about every delete that was started and never
// finished, and acts on the answer.
//
// It is called when the panel starts, next to the version reconciler: the
// two ask about the two halves of a transaction that can be interrupted, and
// a panel that came back from a crash has to settle both.
func (m *Module) ReconcileSiteTrash(ctx context.Context) ([]TrashReconcileResult, error) {
	trash, err := m.trashStore()
	if err != nil {
		return nil, err
	}
	entries, err := trash.ListUnrestoredTrash(ctx)
	if err != nil {
		return nil, err
	}
	if len(entries) == 0 {
		return nil, nil
	}
	out := make([]TrashReconcileResult, 0, len(entries))
	for _, entry := range entries {
		out = append(out, m.reconcileTrashOne(ctx, trash, entry))
	}
	return out, nil
}

// reconcileTrashOne answers the question for one trash entry.
func (m *Module) reconcileTrashOne(ctx context.Context, trash TrashStore, entry sitemodel.Trash) TrashReconcileResult {
	res := TrashReconcileResult{SiteID: entry.SiteID, TrashID: entry.ID}

	// The site row is the first question. A site that is gone from the row
	// was deleted properly, and its entry is an ordinary one.
	st, err := m.store()
	if err != nil {
		res.Outcome = TrashReconcileSkipped
		res.Msg = err.Error()
		return res
	}
	if _, err := st.Get(ctx, entry.SiteID); err != nil {
		if !isNotFound(err) {
			res.Outcome = TrashReconcileSkipped
			res.Msg = err.Error()
			return res
		}
		res.Outcome = TrashReconcileSettled
		res.Msg = "the site was deleted and the entry is in the recycle bin"
		return res
	}

	// The row is still there, so the delete did not finish. The node has to
	// be reachable to say what happened to the configuration.
	stat, err := m.statOnNode(ctx, entry.SiteID)
	if err != nil {
		res.Outcome = TrashReconcileSkipped
		res.Msg = err.Error()
		m.log().Warn("site.reconcile.trash_skipped", "id", entry.SiteID, "trash", entry.ID, "err", err)
		return res
	}

	if !stat.Exists {
		return m.reconcileTrashRestore(ctx, trash, entry, res)
	}
	if entry.SHA256 != "" && stat.SHA256 == entry.SHA256 {
		return m.reconcileTrashDiscard(ctx, trash, entry, res)
	}
	return m.reconcileTrashFailed(ctx, trash, entry, res)
}

// reconcileTrashRestore puts the configuration back.
//
// The node archived it and the panel died before it could remove the row, so
// the site is a row with no configuration. The configuration goes back where
// it came from, and the entry that described the deletion goes away with it:
// the deletion did not happen, so there is nothing in the recycle bin.
//
// The site's version is left alone. It is still the current one - the
// transaction that would have marked it trashed never committed - and the
// configuration that goes back is exactly the bytes it holds.
func (m *Module) reconcileTrashRestore(ctx context.Context, trash TrashStore, entry sitemodel.Trash, res TrashReconcileResult) TrashReconcileResult {
	if _, err := m.unarchiveOnNode(ctx, entry.SiteID); err != nil {
		res.Outcome = TrashReconcileFailed
		res.Msg = "the configuration is not on the node and could not be put back: " + err.Error()
		m.log().Error("site.reconcile.trash_failed", "id", entry.SiteID, "trash", entry.ID, "err", err)
		return res
	}
	if err := trash.DeleteTrash(ctx, entry.ID); err != nil {
		res.Outcome = TrashReconcileFailed
		res.Msg = "the configuration was put back but the recycle bin entry was not removed: " + err.Error()
		m.log().Error("site.reconcile.trash_failed", "id", entry.SiteID, "trash", entry.ID, "err", err)
		return res
	}
	res.Outcome = TrashReconcileRestored
	res.Msg = "the delete was interrupted and the configuration was put back"
	m.log().Warn("site.reconcile.trash_restored", "id", entry.SiteID, "trash", entry.ID)
	return res
}

// reconcileTrashDiscard removes an entry that described a deletion that never
// happened.
//
// The configuration is on the node and it is the one the entry holds, so the
// node never archived anything. The site is whole, and the entry is the only
// thing out of place: it says the site was deleted while the row says it is
// there. Removing it is the whole of the repair.
func (m *Module) reconcileTrashDiscard(ctx context.Context, trash TrashStore, entry sitemodel.Trash, res TrashReconcileResult) TrashReconcileResult {
	if err := trash.DeleteTrash(ctx, entry.ID); err != nil {
		res.Outcome = TrashReconcileFailed
		res.Msg = "the delete never happened and the recycle bin entry was not removed: " + err.Error()
		m.log().Error("site.reconcile.trash_failed", "id", entry.SiteID, "trash", entry.ID, "err", err)
		return res
	}
	res.Outcome = TrashReconcileDiscarded
	res.Msg = "the delete never happened and the entry that described it was removed"
	m.log().Warn("site.reconcile.trash_discarded", "id", entry.SiteID, "trash", entry.ID)
	return res
}

// reconcileTrashFailed marks an entry that cannot be settled.
//
// The file on the node is neither the one the entry holds nor absent. It was
// edited by hand, or by something else, and it is not overwritten: the panel
// does not know which of the two is wanted.
//
// The entry is marked and kept. It keeps its thirty days, and the note says
// why it is in there, so the operator who opens the recycle bin sees it.
func (m *Module) reconcileTrashFailed(ctx context.Context, trash TrashStore, entry sitemodel.Trash, res TrashReconcileResult) TrashReconcileResult {
	note := fmt.Sprintf("the configuration on the node is neither the one that was archived nor absent; a person has to look at it")
	if err := trash.MarkTrashFailed(ctx, entry.ID, note); err != nil {
		res.Outcome = TrashReconcileFailed
		res.Msg = note + "; the entry could not be marked: " + err.Error()
		m.log().Error("site.reconcile.trash_failed", "id", entry.SiteID, "trash", entry.ID, "err", err)
		return res
	}
	res.Outcome = TrashReconcileFailed
	res.Msg = note
	m.log().Error("site.reconcile.trash_failed", "id", entry.SiteID, "trash", entry.ID, "note", note)
	return res
}
