package site

// The delete that was interrupted.
//
// The delete is three steps: the trash entry is written, the configuration is
// archived on the node, the row is removed. A panel killed in between leaves
// a state no single table describes, and the panel has to settle it on the
// next start.
//
// The three answers are the three cases here. The one that is easy to get
// wrong is the second: the file is gone from the node, which means the node
// archived it - and the site is a row with no configuration, which is a
// broken site. The configuration goes back.

import (
	"context"
	"errors"
	"testing"

	"saopanel/internal/paths"
	sitemodel "saopanel/internal/site"
)

// newTrashReconcileModule builds a module with one interrupted delete.
//
// The site is still in the row and the trash entry is in the bin: that is
// what a panel killed between the first and the third step leaves behind.
func newTrashReconcileModule(t *testing.T) (*Module, *fakeStore, *fakeTrash, *fakeNode) {
	t.Helper()
	st := newFakeStore()
	trash := newFakeTrash()
	node := &fakeNode{}
	m := New(Deps{
		Store:    st,
		Versions: newFakeVersions(),
		Trash:    trash,
		Archiver: newFakeArchiver(),
		ConfDir:  paths.SiteConf(),
		WebRoot:  paths.WWW(),
		Logger:   testLogger(),
	})
	m.SetAgent(node)

	// The site is still in the row, and the trash entry describes a delete
	// that never finished.
	st.rows["blog"] = sitemodel.Site{ID: "blog", Name: "博客", Version: 1}
	trash.rows["trash-blog-1"] = sitemodel.Trash{
		ID: "trash-blog-1", SiteID: "blog", Conf: "server { listen 80; }\n",
		SHA256: sitemodel.SHA256Hex("server { listen 80; }\n"),
	}
	return m, st, trash, node
}

// TestReconcileTrashPutsTheConfigurationBack: the node archived the file and
// the panel died before it could remove the row. The site is a row with no
// configuration, which is a broken site - the configuration goes back, and
// the entry that described the deletion goes away with it.
func TestReconcileTrashPutsTheConfigurationBack(t *testing.T) {
	m, _, trash, node := newTrashReconcileModule(t)
	// The node has no file for the site: it was archived.
	node.stat = statAnswer{Exists: false}

	results, err := m.ReconcileSiteTrash(context.Background())
	if err != nil {
		t.Fatalf("reconcile failed: %v", err)
	}
	if len(results) != 1 {
		t.Fatalf("%d results, want 1", len(results))
	}
	if results[0].Outcome != TrashReconcileRestored {
		t.Fatalf("outcome = %q, want restored: %s", results[0].Outcome, results[0].Msg)
	}
	// The configuration was put back.
	if node.count("site.unarchive") != 1 {
		t.Fatalf("the node was asked to unarchive %d times, want 1", node.count("site.unarchive"))
	}
	// The entry that described the deletion is gone.
	if trash.count() != 0 {
		t.Fatalf("the recycle bin holds %d entries, want 0", trash.count())
	}
}

// TestReconcileTrashRemovesAnEntryForADeleteThatNeverHappened: the node
// never archived anything - the file is still there, with the bytes the
// entry holds. The entry is the only thing out of place, and it goes.
func TestReconcileTrashRemovesAnEntryForADeleteThatNeverHappened(t *testing.T) {
	m, _, trash, node := newTrashReconcileModule(t)
	conf := "server { listen 80; }\n"
	node.stat = statAnswer{Exists: true, SHA256: sitemodel.SHA256Hex(conf), Size: int64(len(conf))}

	results, err := m.ReconcileSiteTrash(context.Background())
	if err != nil {
		t.Fatalf("reconcile failed: %v", err)
	}
	if results[0].Outcome != TrashReconcileDiscarded {
		t.Fatalf("outcome = %q, want discarded: %s", results[0].Outcome, results[0].Msg)
	}
	// Nothing was written to the node: the file was already there.
	if node.count("site.unarchive") != 0 || node.count("site.apply") != 0 {
		t.Fatalf("the node was asked to change something: %v", node.calls)
	}
	if trash.count() != 0 {
		t.Fatalf("the recycle bin holds %d entries, want 0", trash.count())
	}
}

// TestReconcileTrashDoesNotOverwriteAFileSomebodyEdited: the file on the node
// is neither the one that was archived nor absent. It was edited by hand, and
// it is not overwritten - a person has to look at it.
func TestReconcileTrashDoesNotOverwriteAFileSomebodyEdited(t *testing.T) {
	m, _, trash, node := newTrashReconcileModule(t)
	node.stat = statAnswer{Exists: true, SHA256: sitemodel.SHA256Hex("hand edited"), Size: 11}

	results, err := m.ReconcileSiteTrash(context.Background())
	if err != nil {
		t.Fatalf("reconcile failed: %v", err)
	}
	if results[0].Outcome != TrashReconcileFailed {
		t.Fatalf("outcome = %q, want failed: %s", results[0].Outcome, results[0].Msg)
	}
	// Nothing was written over the file.
	if node.count("site.unarchive") != 0 || node.count("site.apply") != 0 {
		t.Fatalf("the node was asked to change something: %v", node.calls)
	}
	// The entry stays, and says why.
	if trash.count() != 1 {
		t.Fatalf("the entry was removed: %d entries left", trash.count())
	}
	entry, ok := trash.rows["trash-blog-1"]
	if !ok {
		t.Fatal("the entry is gone")
	}
	if entry.Note == "" {
		t.Fatal("the entry has no note")
	}
}

// TestReconcileTrashKeepsTheEntryWhenTheNodeIsOffline: there is no answer,
// so the question stays open.
func TestReconcileTrashKeepsTheEntryWhenTheNodeIsOffline(t *testing.T) {
	m, _, trash, node := newTrashReconcileModule(t)
	node.statErr = errors.New("node offline")

	results, err := m.ReconcileSiteTrash(context.Background())
	if err != nil {
		t.Fatalf("reconcile failed: %v", err)
	}
	if results[0].Outcome != TrashReconcileSkipped {
		t.Fatalf("outcome = %q, want skipped", results[0].Outcome)
	}
	if trash.count() != 1 {
		t.Fatalf("the entry was removed: %d entries left", trash.count())
	}
}

// TestReconcileTrashLeavesAFinishedDeleteAlone: a site that was deleted
// properly is not in the row any more, and its entry is an ordinary one
// waiting for its thirty days. Nothing is done to it.
func TestReconcileTrashLeavesAFinishedDeleteAlone(t *testing.T) {
	m, st, trash, node := newTrashReconcileModule(t)
	// The delete finished: the row is gone.
	delete(st.rows, "blog")

	results, err := m.ReconcileSiteTrash(context.Background())
	if err != nil {
		t.Fatalf("reconcile failed: %v", err)
	}
	if len(results) != 1 {
		t.Fatalf("%d results, want 1", len(results))
	}
	if results[0].Outcome != TrashReconcileSettled {
		t.Fatalf("outcome = %q, want settled: %s", results[0].Outcome, results[0].Msg)
	}
	if trash.count() != 1 {
		t.Fatalf("the entry was removed: %d entries left", trash.count())
	}
	// The node was never asked: there was nothing to ask.
	if len(node.calls) != 0 {
		t.Fatalf("the node was asked: %v", node.calls)
	}
}

// TestReconcileTrashDoesNothingWhenThereIsNothing: the common case.
func TestReconcileTrashDoesNothingWhenThereIsNothing(t *testing.T) {
	m, _, trash, node := newTrashReconcileModule(t)
	trash.rows = map[string]sitemodel.Trash{}

	results, err := m.ReconcileSiteTrash(context.Background())
	if err != nil {
		t.Fatalf("reconcile failed: %v", err)
	}
	if len(results) != 0 {
		t.Fatalf("%d results, want 0", len(results))
	}
	if len(node.calls) != 0 {
		t.Fatalf("the node was asked: %v", node.calls)
	}
}
