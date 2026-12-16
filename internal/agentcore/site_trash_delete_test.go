package agentcore

// P3b-6 tests for DELETE /v1/sites/trash/{trash_id}. The entry under test is
// produced by a real DELETE /v1/sites/{id}, so the purge removes the same row
// and the same file the item delete wrote — the two endpoints are tested
// against each other rather than against a hand-built fixture.

import (
	"net/http"
	"os"
	"strings"
	"testing"

	"saopanel/pkg/agentapi"
)

func TestAPISiteTrashPurgeRemovesRowAndFile(t *testing.T) {
	fx := newSiteDeleteFixture(t)
	fx.createBlog(t)
	out := fx.archiveBlog(t)
	if files := fx.trashFiles(t, "blog"); len(files) != 1 {
		t.Fatalf("trashed files before purge = %v, want one", files)
	}

	rec := fx.doDelete(t, apiPathSitesTrash+"/"+out.TrashID,
		map[string]any{"confirm": out.TrashID}, "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("purge status = %d, want 200 (%s)", rec.Code, rec.Body)
	}
	purged := dataAs[agentapi.SiteTrashPurgeResult](t, envelopeOf(t, rec))
	if !purged.Purged || purged.Removed != 1 {
		t.Fatalf("purge answer = %+v, want purged/1", purged)
	}

	if n := fx.trashCount(t, "blog"); n != 0 {
		t.Fatalf("trash rows after purge = %d, want 0", n)
	}
	if files := fx.trashFiles(t, "blog"); len(files) != 0 {
		t.Fatalf("trashed files after purge = %v, want none", files)
	}
	// The purge is about the configuration only: the operator's root is not
	// part of the trash and not part of this endpoint.
	if _, err := os.Stat(fx.web + "/blog"); err != nil {
		t.Fatalf("the purge removed the web root: %v", err)
	}
}

func TestAPISiteTrashPurgeUnknownEntry(t *testing.T) {
	fx := newSiteDeleteFixture(t)
	rec := fx.doDelete(t, apiPathSitesTrash+"/trash_missing",
		map[string]any{"confirm": "trash_missing"}, "", "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404 (%s)", rec.Code, rec.Body)
	}
	env := envelopeOf(t, rec)
	if env.Error == nil || env.Error.Code != "trash_not_found" {
		t.Fatalf("envelope = %+v", env)
	}
}

// TestAPISiteTrashPurgeRequiresConfirm proves §4.7 again on the handler side: the
// gate is disabled in tests, so this is the check that actually runs. A purge is
// irreversible, and a body that does not name its target must not remove one.
func TestAPISiteTrashPurgeRequiresConfirm(t *testing.T) {
	fx := newSiteDeleteFixture(t)
	fx.createBlog(t)
	out := fx.archiveBlog(t)

	rec := fx.doDelete(t, apiPathSitesTrash+"/"+out.TrashID,
		map[string]any{"confirm": "blog"}, "", "")
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (%s)", rec.Code, rec.Body)
	}
	env := envelopeOf(t, rec)
	if env.Error == nil || env.Error.Code != codeArgsInvalid {
		t.Fatalf("envelope = %+v", env)
	}
	if got, want := env.Error.Details["reason"], "confirm_mismatch"; got != want {
		t.Fatalf("details.reason = %v, want %q", got, want)
	}
	if !strings.Contains(env.Error.Message, "confirm") {
		t.Fatalf("message = %q", env.Error.Message)
	}
	if n := fx.trashCount(t, "blog"); n != 1 {
		t.Fatalf("trash rows after a refused purge = %d, want 1", n)
	}
}
