package siterepo_test

// sp_sites behaviour: the defaults a created row gets, the two version
// counters, the ETag format and the resource-version guard on updates.

import (
	"context"
	"errors"
	"testing"
	"time"

	"saopanel/internal/core/siterepo"
)

// TestCreateSiteFillsDefaultsVersionsAndNode pins what the repository, not the
// caller, owns: version 1, resource_version 1, the schema defaults and this
// node's id. A caller-supplied node id is ignored rather than trusted.
func TestCreateSiteFillsDefaultsVersionsAndNode(t *testing.T) {
	r, db, clk := newRepo(t, "n_test")
	ctx := context.Background()

	in := sampleSite("blog")
	in.NodeID = "some-other-node"
	got, err := r.CreateSite(ctx, in)
	if err != nil {
		t.Fatalf("create site: %v", err)
	}

	if got.Version != 1 || got.ResourceVersion != 1 {
		t.Errorf("versions = config %d resource %d, want 1/1", got.Version, got.ResourceVersion)
	}
	if got.NodeID != "n_test" {
		t.Errorf("NodeID = %q, want n_test (caller value must be ignored)", got.NodeID)
	}
	if got.Runtime != siterepo.DefaultRuntime || got.Listen != siterepo.DefaultListen {
		t.Errorf("runtime/listen = %q/%d, want %q/%d",
			got.Runtime, got.Listen, siterepo.DefaultRuntime, siterepo.DefaultListen)
	}
	if got.Template != siterepo.DefaultTemplate || got.TemplateVersion != siterepo.DefaultTemplateVersion {
		t.Errorf("template = %q v%d, want %q v%d", got.Template, got.TemplateVersion,
			siterepo.DefaultTemplate, siterepo.DefaultTemplateVersion)
	}
	if got.Category != siterepo.DefaultCategory {
		t.Errorf("category = %q, want %q", got.Category, siterepo.DefaultCategory)
	}
	if len(got.Domains) != 1 || got.Domains[0] != "blog.example.com" {
		t.Errorf("domains = %v", got.Domains)
	}
	if !got.CreatedAt.Equal(clk.Now()) || !got.UpdatedAt.Equal(clk.Now()) {
		t.Errorf("timestamps = %v/%v, want %v", got.CreatedAt, got.UpdatedAt, clk.Now())
	}
	if want := `"site:blog:1"`; got.ETag() != want {
		t.Errorf("ETag = %s, want %s", got.ETag(), want)
	}
	if want := `"site:blog:1"`; siterepo.SiteETag("blog", 1) != want {
		t.Errorf("SiteETag = %s, want %s", siterepo.SiteETag("blog", 1), want)
	}
	assertDBNodeID(t, db, "sp_sites", "blog", "n_test")
}

// TestCreateSiteDuplicateIsErrExists proves a primary-key collision is a typed
// error, not a driver string the handler would have to parse.
func TestCreateSiteDuplicateIsErrExists(t *testing.T) {
	r, _, _ := newRepo(t, "n_test")
	ctx := context.Background()
	mustCreate(t, r, "blog")

	_, err := r.CreateSite(ctx, sampleSite("blog"))
	wantErr(t, err, siterepo.ErrExists)
}

// TestGetSiteUnknownIsErrNotFound keeps "no such site" distinguishable from a
// database failure.
func TestGetSiteUnknownIsErrNotFound(t *testing.T) {
	r, _, _ := newRepo(t, "n_test")
	_, err := r.GetSite(context.Background(), "missing")
	wantErr(t, err, siterepo.ErrNotFound)
}

// TestListSitesOrdersByID pins the list order independent of insertion order.
func TestListSitesOrdersByID(t *testing.T) {
	r, _, _ := newRepo(t, "n_test")
	ctx := context.Background()
	mustCreate(t, r, "shop")
	mustCreate(t, r, "blog")

	list, err := r.ListSites(ctx)
	if err != nil {
		t.Fatalf("list sites: %v", err)
	}
	if len(list) != 2 || list[0].ID != "blog" || list[1].ID != "shop" {
		t.Fatalf("list = %+v, want blog then shop", list)
	}
	for _, s := range list {
		if s.NodeID != "n_test" {
			t.Errorf("site %s node = %q, want n_test", s.ID, s.NodeID)
		}
	}
}

// TestUpdateSiteWithVersionGuard covers the three outcomes of a guarded full
// replacement: success bumps both counters, a stale resource_version is a
// conflict that changes nothing, and a missing row is not found.
func TestUpdateSiteWithVersionGuard(t *testing.T) {
	r, _, clk := newRepo(t, "n_test")
	ctx := context.Background()
	created := mustCreate(t, r, "blog")

	clk.Advance(time.Minute)
	next := created
	next.Name = "Blog v2"
	next.Domains = []string{"www.example.com", "blog.example.com"}
	next.TLS = true
	next.ForceHTTPS = true
	next.HSTS = true
	next.PHPVersion = "8.3"
	next.Upstream = ""
	next.Category = "客户"

	updated, err := r.UpdateSiteWithVersion(ctx, next, created.ResourceVersion)
	if err != nil {
		t.Fatalf("update site: %v", err)
	}
	if updated.Version != 2 || updated.ResourceVersion != 2 {
		t.Errorf("versions after update = %d/%d, want 2/2",
			updated.Version, updated.ResourceVersion)
	}
	if updated.Name != "Blog v2" || !updated.TLS || !updated.ForceHTTPS || !updated.HSTS {
		t.Errorf("updated row = %+v", updated)
	}
	if !updated.UpdatedAt.Equal(clk.Now()) {
		t.Errorf("updated_at = %v, want %v", updated.UpdatedAt, clk.Now())
	}
	if updated.ETag() == created.ETag() {
		t.Errorf("etag did not change across a write: %s", updated.ETag())
	}

	stale := updated
	stale.Name = "Should not land"
	_, err = r.UpdateSiteWithVersion(ctx, stale, created.ResourceVersion)
	wantErr(t, err, siterepo.ErrVersionConflict)

	after, err := r.GetSite(ctx, "blog")
	if err != nil {
		t.Fatalf("get after conflict: %v", err)
	}
	if after.Name != "Blog v2" || after.ResourceVersion != 2 || after.Version != 2 {
		t.Errorf("conflict changed the row: %+v", after)
	}

	missing := sampleSite("ghost")
	_, err = r.UpdateSiteWithVersion(ctx, missing, 1)
	wantErr(t, err, siterepo.ErrNotFound)
}

// TestDeleteSiteKeepsVersionHistory deletes the site row inside a transaction
// and proves the version rows survive: the history is not the row's to erase.
func TestDeleteSiteKeepsVersionHistory(t *testing.T) {
	r, _, _ := newRepo(t, "n_test")
	ctx := context.Background()
	mustCreate(t, r, "blog")
	pending, err := r.CreatePending(ctx, siterepo.Version{
		SiteID: "blog", Template: "static", TemplateVersion: 1,
		Conf: "server {}", Actor: "test", Tool: "site.create",
	})
	if err != nil {
		t.Fatalf("create pending: %v", err)
	}
	if _, err := r.CommitVersion(ctx, "blog", pending.Version); err != nil {
		t.Fatalf("commit: %v", err)
	}

	if err := r.DeleteSiteTx(ctx, "blog"); err != nil {
		t.Fatalf("delete site: %v", err)
	}
	_, err = r.GetSite(ctx, "blog")
	wantErr(t, err, siterepo.ErrNotFound)

	versions, err := r.ListVersions(ctx, "blog")
	if err != nil {
		t.Fatalf("list versions after delete: %v", err)
	}
	if len(versions) != 1 || versions[0].Status != siterepo.StatusCurrent {
		t.Errorf("versions after delete = %+v, want the current row kept", versions)
	}

	if err := r.DeleteSiteTx(ctx, "blog"); !errors.Is(err, siterepo.ErrNotFound) {
		t.Fatalf("second delete = %v, want ErrNotFound", err)
	}
}

// TestRestoreSiteInsertsSnapshotWithGivenVersions pins what a trash restore
// chooses: the two counters come from the caller (the snapshot's history), not
// from the create rule, while node_id, the defaults and the duplicate answer
// stay the repository's.
func TestRestoreSiteInsertsSnapshotWithGivenVersions(t *testing.T) {
	r, db, clk := newRepo(t, "n_test")
	ctx := context.Background()
	created := time.Date(2026, 11, 20, 8, 30, 0, 0, time.UTC)

	in := sampleSite("blog")
	in.Name = "Blog restored"
	in.TLS = true
	in.CreatedAt = created
	in.NodeID = "some-other-node"
	got, err := r.RestoreSite(ctx, in, 4, 7)
	if err != nil {
		t.Fatalf("restore site: %v", err)
	}
	if got.Version != 4 || got.ResourceVersion != 7 {
		t.Errorf("versions = config %d resource %d, want 4/7",
			got.Version, got.ResourceVersion)
	}
	if got.NodeID != "n_test" {
		t.Errorf("NodeID = %q, want n_test (caller value must be ignored)", got.NodeID)
	}
	if got.Name != "Blog restored" || !got.TLS {
		t.Errorf("restored row = %+v", got)
	}
	if !got.CreatedAt.Equal(created) {
		t.Errorf("created_at = %v, want the snapshot's %v", got.CreatedAt, created)
	}
	if !got.UpdatedAt.Equal(clk.Now()) {
		t.Errorf("updated_at = %v, want %v", got.UpdatedAt, clk.Now())
	}
	if got.Runtime != siterepo.DefaultRuntime || got.Listen != siterepo.DefaultListen {
		t.Errorf("defaults = %q/%d", got.Runtime, got.Listen)
	}
	assertDBNodeID(t, db, "sp_sites", "blog", "n_test")

	_, err = r.RestoreSite(ctx, in, 4, 7)
	wantErr(t, err, siterepo.ErrExists)
}

// TestRestoreSiteRejectsBadVersions keeps a row at version 0 out of the table:
// the ETag and history invariants assume both counters are positive.
func TestRestoreSiteRejectsBadVersions(t *testing.T) {
	r, _, _ := newRepo(t, "n_test")
	ctx := context.Background()
	if _, err := r.RestoreSite(ctx, sampleSite("blog"), 0, 1); err == nil {
		t.Fatal("restore with config version 0 succeeded")
	}
	if _, err := r.RestoreSite(ctx, sampleSite("blog"), 1, 0); err == nil {
		t.Fatal("restore with resource version 0 succeeded")
	}
	if _, err := r.RestoreSite(ctx, siterepo.Site{}, 1, 1); err == nil {
		t.Fatal("restore without an id succeeded")
	}
}
