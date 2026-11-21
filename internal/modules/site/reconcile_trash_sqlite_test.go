package site

// The trash reconcile's discarded branch, on a real SQLite database.
//
// The fake-layer test proves the module's decision; this one proves that the
// decision can actually remove the row it names. The trash table is a real
// table with a real DELETE, and the site's version stays current because the
// delete never happened.

import (
	"context"
	"errors"
	"testing"
	"time"

	sitemodel "saopanel/internal/site"
)

func TestReconcileTrashDiscardsOnARealDatabase(t *testing.T) {
	m, st, node := newRealDeleteModule(t)
	ctx := context.Background()
	saveRealSite(t, st, "blog")

	siteRow, err := st.Get(ctx, "blog")
	if err != nil {
		t.Fatalf("read site: %v", err)
	}
	current, err := st.CurrentVersion(ctx, "blog")
	if err != nil {
		t.Fatalf("read current version: %v", err)
	}
	node.stat = statAnswer{
		Exists: true,
		SHA256: current.SHA256,
		Size:   int64(len(current.Conf)),
	}

	entry := sitemodel.Trash{
		ID:        "trash-blog-real",
		SiteID:    "blog",
		SiteJSON:  sitemodel.SiteSnapshot(siteRow),
		Conf:      current.Conf,
		Version:   current.Version,
		DeletedAt: time.Now().UTC(),
		Actor:     "tester",
		Tool:      "site.delete",
	}
	if err := st.InsertTrash(ctx, entry); err != nil {
		t.Fatalf("insert trash: %v", err)
	}

	results, err := m.ReconcileSiteTrash(ctx)
	if err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	if len(results) != 1 {
		t.Fatalf("%d results, want 1", len(results))
	}
	if results[0].Outcome != TrashReconcileDiscarded {
		t.Fatalf("outcome = %q, want discarded: %s", results[0].Outcome, results[0].Msg)
	}
	if results[0].TrashID != entry.ID {
		t.Fatalf("trash id = %q, want %q", results[0].TrashID, entry.ID)
	}
	if _, err := st.GetTrash(ctx, entry.ID); !errors.Is(err, sitemodel.ErrTrashNotFound) {
		t.Fatalf("the entry survived the discard: %v", err)
	}
	if _, err := st.Get(ctx, "blog"); err != nil {
		t.Fatalf("the site row was removed: %v", err)
	}
	after, err := st.CurrentVersion(ctx, "blog")
	if err != nil {
		t.Fatalf("read current version after discard: %v", err)
	}
	if after.Version != current.Version {
		t.Fatalf("current version moved from %d to %d", current.Version, after.Version)
	}
}
