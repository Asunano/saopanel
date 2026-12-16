package siterepo_test

// sp_site_versions behaviour: DB-allocated version numbers, the
// supersede-then-promote commit, the state guards on rollback/failure, the one
// current row per site and the retention prune.

import (
	"context"
	"testing"

	"saopanel/internal/core/siterepo"
)

func pendingVersion(siteID, conf string) siterepo.Version {
	return siterepo.Version{
		SiteID: siteID, Template: "static", TemplateVersion: 1, Conf: conf,
		Actor: "local-admin", Tool: "site.update", BaseVersion: 0,
	}
}

// TestCreatePendingAllocatesVersion pins that the number comes from the
// database, the state is forced to pending, and the digest is the bytes'.
func TestCreatePendingAllocatesVersion(t *testing.T) {
	r, _, clk := newRepo(t, "n_test")
	ctx := context.Background()
	mustCreate(t, r, "blog")

	first, err := r.CreatePending(ctx, pendingVersion("blog", "server { listen 80; }"))
	if err != nil {
		t.Fatalf("create pending: %v", err)
	}
	if first.Version != 1 || first.Status != siterepo.StatusPending {
		t.Errorf("first = v%d %s, want v1 pending", first.Version, first.Status)
	}
	if first.SHA256 != siterepo.ContentSHA256("server { listen 80; }") {
		t.Errorf("sha = %q, want digest of conf", first.SHA256)
	}
	if !first.CreatedAt.Equal(clk.Now()) {
		t.Errorf("created_at = %v, want %v", first.CreatedAt, clk.Now())
	}

	clk.Advance(1)
	second, err := r.CreatePending(ctx, pendingVersion("blog", "server { listen 8080; }"))
	if err != nil {
		t.Fatalf("create second pending: %v", err)
	}
	if second.Version != 2 {
		t.Errorf("second version = %d, want 2", second.Version)
	}

	stored, err := r.GetVersion(ctx, "blog", 1)
	if err != nil {
		t.Fatalf("get version: %v", err)
	}
	if stored.Conf != "server { listen 80; }" || stored.Actor != "local-admin" {
		t.Errorf("stored version = %+v", stored)
	}
}

// TestCommitVersionSupersedesOldCurrent covers the normal update sequence: the
// row moved through UpdateSiteWithVersion first, so the commit confirms the
// number already there and the whole update is one resource-version bump.
func TestCommitVersionSupersedesOldCurrent(t *testing.T) {
	r, _, _ := newRepo(t, "n_test")
	ctx := context.Background()
	site := mustCreate(t, r, "blog")

	v1, err := r.CreatePending(ctx, pendingVersion("blog", "v1"))
	if err != nil {
		t.Fatalf("pending v1: %v", err)
	}
	site, err = r.CommitVersion(ctx, "blog", v1.Version)
	if err != nil {
		t.Fatalf("commit v1: %v", err)
	}
	if site.Version != 1 || site.ResourceVersion != 1 {
		t.Errorf("create flow ended at %d/%d, want 1/1", site.Version, site.ResourceVersion)
	}

	next := site
	next.Name = "Blog v2"
	if _, err := r.UpdateSiteWithVersion(ctx, next, site.ResourceVersion); err != nil {
		t.Fatalf("update site: %v", err)
	}
	v2, err := r.CreatePending(ctx, pendingVersion("blog", "v2"))
	if err != nil {
		t.Fatalf("pending v2: %v", err)
	}
	if v2.Version != 2 {
		t.Fatalf("allocated version = %d, want 2", v2.Version)
	}
	site, err = r.CommitVersion(ctx, "blog", v2.Version)
	if err != nil {
		t.Fatalf("commit v2: %v", err)
	}
	if site.Version != 2 || site.ResourceVersion != 2 {
		t.Errorf("update flow ended at %d/%d, want 2/2", site.Version, site.ResourceVersion)
	}

	assertVersionStatus(t, r, "blog", 1, siterepo.StatusSuperseded)
	assertVersionStatus(t, r, "blog", 2, siterepo.StatusCurrent)
	assertOneCurrent(t, r, "blog")
}

// TestCommitVersionBumpsRowWhenItMoves covers the path with no prior row write:
// a recovered pending change promotes a version the site row does not know yet,
// and the commit is then the observable write.
func TestCommitVersionBumpsRowWhenItMoves(t *testing.T) {
	r, _, _ := newRepo(t, "n_test")
	ctx := context.Background()
	site := mustCreate(t, r, "blog")

	v1 := mustPending(t, r, "blog", "v1")
	if _, err := r.CommitVersion(ctx, "blog", v1.Version); err != nil {
		t.Fatalf("commit v1: %v", err)
	}
	v2 := mustPending(t, r, "blog", "v2")
	site, err := r.CommitVersion(ctx, "blog", v2.Version)
	if err != nil {
		t.Fatalf("commit v2: %v", err)
	}
	if site.Version != 2 || site.ResourceVersion != 2 {
		t.Errorf("row = %d/%d, want 2/2 after the commit moved it",
			site.Version, site.ResourceVersion)
	}
}

// TestCommitVersionRejectsNonPending keeps a replay from demoting the current
// version: the transaction must roll back and leave it current.
func TestCommitVersionRejectsNonPending(t *testing.T) {
	r, _, _ := newRepo(t, "n_test")
	ctx := context.Background()
	mustCreate(t, r, "blog")
	v1 := mustPending(t, r, "blog", "v1")
	if _, err := r.CommitVersion(ctx, "blog", v1.Version); err != nil {
		t.Fatalf("commit v1: %v", err)
	}

	if _, err := r.CommitVersion(ctx, "blog", v1.Version); err == nil {
		t.Fatal("committing an already-current version succeeded")
	} else {
		wantErr(t, err, siterepo.ErrConflict)
	}
	assertOneCurrent(t, r, "blog")
	if _, err := r.CommitVersion(ctx, "blog", 99); err == nil {
		t.Fatal("committing an unknown version succeeded")
	} else {
		wantErr(t, err, siterepo.ErrNotFound)
	}
}

// TestRollbackAndMarkFailed pins the two terminal states a pending version can
// reach, and that a second transition is refused rather than silently applied.
func TestRollbackAndMarkFailed(t *testing.T) {
	r, _, _ := newRepo(t, "n_test")
	ctx := context.Background()
	mustCreate(t, r, "blog")

	v1 := mustPending(t, r, "blog", "v1")
	if err := r.RollbackVersion(ctx, "blog", v1.Version, "nginx -t failed"); err != nil {
		t.Fatalf("rollback: %v", err)
	}
	got, err := r.GetVersion(ctx, "blog", 1)
	if err != nil {
		t.Fatalf("get rolled back version: %v", err)
	}
	if got.Status != siterepo.StatusRolledBack || got.Note != "nginx -t failed" {
		t.Errorf("rolled back = %s %q", got.Status, got.Note)
	}
	wantErr(t, r.RollbackVersion(ctx, "blog", 1, "again"), siterepo.ErrConflict)
	wantErr(t, r.RollbackVersion(ctx, "blog", 9, "missing"), siterepo.ErrNotFound)

	v2 := mustPending(t, r, "blog", "v2")
	if err := r.MarkFailed(ctx, "blog", v2.Version, "outcome unknown"); err != nil {
		t.Fatalf("mark failed: %v", err)
	}
	got, err = r.GetVersion(ctx, "blog", v2.Version)
	if err != nil {
		t.Fatalf("get failed version: %v", err)
	}
	if got.Status != siterepo.StatusFailed || got.Note != "outcome unknown" {
		t.Errorf("failed = %s %q", got.Status, got.Note)
	}
	wantErr(t, r.MarkFailed(ctx, "blog", v2.Version, "twice"), siterepo.ErrConflict)
}

// TestListVersionsAndPending covers the two list reads: history newest first
// without configuration bytes, and the reconcile list of every pending row.
func TestListVersionsAndPending(t *testing.T) {
	r, _, _ := newRepo(t, "n_test")
	ctx := context.Background()
	mustCreate(t, r, "blog")
	mustCreate(t, r, "shop")
	mustPending(t, r, "blog", "b1")
	mustPending(t, r, "blog", "b2")
	mustPending(t, r, "shop", "s1")

	list, err := r.ListVersions(ctx, "blog")
	if err != nil {
		t.Fatalf("list versions: %v", err)
	}
	if len(list) != 2 || list[0].Version != 2 || list[1].Version != 1 {
		t.Fatalf("versions = %+v, want 2 then 1", list)
	}

	pending, err := r.ListPending(ctx)
	if err != nil {
		t.Fatalf("list pending: %v", err)
	}
	if len(pending) != 3 {
		t.Fatalf("pending = %d, want 3", len(pending))
	}
	for _, v := range pending {
		if v.Status != siterepo.StatusPending || v.Conf == "" {
			t.Errorf("pending row = %+v, want pending with conf", v)
		}
	}
}

// TestPruneKeepsCurrentAndNewest pins retention: only superseded rows are
// candidates, oldest first, and the current version never goes.
func TestPruneKeepsCurrentAndNewest(t *testing.T) {
	r, _, _ := newRepo(t, "n_test")
	ctx := context.Background()
	mustCreate(t, r, "blog")
	for i := 0; i < 5; i++ {
		v := mustPending(t, r, "blog", "conf")
		if _, err := r.CommitVersion(ctx, "blog", v.Version); err != nil {
			t.Fatalf("commit %d: %v", v.Version, err)
		}
	}

	if err := r.Prune(ctx, "blog", 3); err != nil {
		t.Fatalf("prune: %v", err)
	}
	list, err := r.ListVersions(ctx, "blog")
	if err != nil {
		t.Fatalf("list after prune: %v", err)
	}
	if len(list) != 3 {
		t.Fatalf("versions after prune = %d, want 3 (%+v)", len(list), list)
	}
	if list[0].Version != 5 || list[0].Status != siterepo.StatusCurrent {
		t.Errorf("newest after prune = v%d %s, want v5 current", list[0].Version, list[0].Status)
	}
	if list[1].Version != 4 || list[2].Version != 3 {
		t.Errorf("kept versions = %v, want 5,4,3", []int{list[0].Version, list[1].Version, list[2].Version})
	}
}

func mustPending(t *testing.T, r *siterepo.Repo, siteID, conf string) siterepo.Version {
	t.Helper()
	v, err := r.CreatePending(context.Background(), pendingVersion(siteID, conf))
	if err != nil {
		t.Fatalf("create pending for %s: %v", siteID, err)
	}
	return v
}

func assertVersionStatus(t *testing.T, r *siterepo.Repo, siteID string, version int, want string) {
	t.Helper()
	v, err := r.GetVersion(context.Background(), siteID, version)
	if err != nil {
		t.Fatalf("get version %d: %v", version, err)
	}
	if v.Status != want {
		t.Errorf("version %d status = %s, want %s", version, v.Status, want)
	}
}

func assertOneCurrent(t *testing.T, r *siterepo.Repo, siteID string) {
	t.Helper()
	list, err := r.ListVersions(context.Background(), siteID)
	if err != nil {
		t.Fatalf("list versions: %v", err)
	}
	current := 0
	for _, v := range list {
		if v.Status == siterepo.StatusCurrent {
			current++
		}
	}
	if current != 1 {
		t.Errorf("current versions = %d, want exactly 1 (%+v)", current, list)
	}
}
