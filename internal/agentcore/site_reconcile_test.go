package agentcore

// P3c-1 tests for the pending-version reconciler. The fixture is the P3b-3
// create fixture: a real node database, a real SiteManager whose nginx is
// /bin/true, and a temporary conf directory. A reconcile is one read of that
// directory plus one terminal database write, which is exactly what these
// tests exercise; no test touches the host's nginx.

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"saopanel/internal/core/audit"
	"saopanel/internal/core/siterepo"
	"saopanel/internal/site"
)

// reconcileAuditRecorder is the process sink for the test that asserts the
// audit row. Emit is synchronous in audit.Emit, so no lock is needed while the
// test owns the sink.
type reconcileAuditRecorder struct{ events []audit.Event }

func (r *reconcileAuditRecorder) Emit(_ context.Context, ev audit.Event) {
	r.events = append(r.events, ev)
}

func newReconcileRepo(t *testing.T, fx *siteCreateFixture) *siterepo.Repo {
	t.Helper()
	return siterepo.New(fx.db.SQL(), fx.s.agent.NodeID(), fx.s.now)
}

// newReconcilePending records the target version the crash interrupted.
func newReconcilePending(t *testing.T, repo *siterepo.Repo, id, conf string, base int) siterepo.Version {
	t.Helper()
	v, err := repo.CreatePending(context.Background(), siterepo.Version{
		SiteID: id, Conf: conf, BaseVersion: base,
		Actor: apiLocalAdminActor, Tool: apiToolSitesUpdate,
	})
	if err != nil {
		t.Fatalf("create pending version for %s: %v", id, err)
	}
	return v
}

// reconcileBaseVersion writes the version the site row points at before the
// interrupted change: pending, then committed, so disk_base has a row to name.
func reconcileBaseVersion(t *testing.T, fx *siteCreateFixture, repo *siterepo.Repo,
	id, conf string) siterepo.Version {
	t.Helper()
	v := newReconcilePending(t, repo, id, conf, 0)
	if _, err := repo.CommitVersion(context.Background(), id, v.Version); err != nil {
		t.Fatalf("commit base version for %s: %v", id, err)
	}
	return v
}

func writeReconcileConf(t *testing.T, dir, id, conf string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("create conf dir: %v", err)
	}
	path := filepath.Join(dir, site.ConfigFileName(id))
	if err := os.WriteFile(path, []byte(conf), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func reconcileVersionRow(t *testing.T, fx *siteCreateFixture, id string, version int) (status, note string) {
	t.Helper()
	if err := fx.db.SQL().QueryRow(
		`SELECT status, COALESCE(note, '') FROM sp_site_versions
		  WHERE site_id = ? AND version = ?`, id, version).Scan(&status, &note); err != nil {
		t.Fatalf("read version %d of %s: %v", version, id, err)
	}
	return status, note
}

func reconcileConfigVersion(t *testing.T, fx *siteCreateFixture, id string) int {
	t.Helper()
	var version int
	if err := fx.db.SQL().QueryRow(
		`SELECT version FROM sp_sites WHERE id = ?`, id).Scan(&version); err != nil {
		t.Fatalf("read site %s: %v", id, err)
	}
	return version
}

// TestSiteReconcileCommitsTarget is the "the file is already the target"
// answer: the pending version becomes current instead of applying the same
// bytes a second time, and the audit row names the version and the site.
func TestSiteReconcileCommitsTarget(t *testing.T) {
	fx := newSiteCreateFixture(t)
	fx.seedSite(t, "blog")
	repo := newReconcileRepo(t, fx)
	target := "server {\n\tlisten 80;\n\tserver_name blog.example.com;\n}\n"
	pending := newReconcilePending(t, repo, "blog", target, 1)
	writeReconcileConf(t, fx.conf, "blog", target)

	rec := &reconcileAuditRecorder{}
	audit.SetSink(rec)
	defer audit.SetSink(nil)

	settled, err := fx.s.ReconcileSites(context.Background())
	if err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	if settled != 1 {
		t.Fatalf("settled = %d, want 1", settled)
	}
	if status, note := reconcileVersionRow(t, fx, "blog", pending.Version); status != siterepo.StatusCurrent || note != "" {
		t.Fatalf("version = %q note %q, want current with no note", status, note)
	}
	if got := reconcileConfigVersion(t, fx, "blog"); got != pending.Version {
		t.Fatalf("site config version = %d, want %d", got, pending.Version)
	}
	if len(rec.events) != 1 {
		t.Fatalf("audit events = %d, want 1", len(rec.events))
	}
	ev := rec.events[0]
	if ev.Event != "site.reconcile" || ev.Extra["result"] != "committed" ||
		ev.Extra["version"] != pending.Version || ev.Extra["site"] != "blog" {
		t.Fatalf("audit event = %+v, want site.reconcile committed v%d for blog", ev, pending.Version)
	}
}

// TestSiteReconcileRollsBackToBase is the "the old bytes are back" answer: the
// pending version is rolled back, the base stays current, and the site row
// keeps the configuration version it had.
func TestSiteReconcileRollsBackToBase(t *testing.T) {
	fx := newSiteCreateFixture(t)
	fx.seedSite(t, "blog")
	repo := newReconcileRepo(t, fx)
	base := "server {\n\tlisten 80;\n\tserver_name old.example.com;\n}\n"
	baseV := reconcileBaseVersion(t, fx, repo, "blog", base)
	pending := newReconcilePending(t, repo, "blog", "server { listen 81; }\n", baseV.Version)
	writeReconcileConf(t, fx.conf, "blog", base)

	settled, err := fx.s.ReconcileSites(context.Background())
	if err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	if settled != 1 {
		t.Fatalf("settled = %d, want 1", settled)
	}
	if status, note := reconcileVersionRow(t, fx, "blog", pending.Version); status != siterepo.StatusRolledBack || note != "disk_base" {
		t.Fatalf("pending version = %q note %q, want rolled_back disk_base", status, note)
	}
	if status, _ := reconcileVersionRow(t, fx, "blog", baseV.Version); status != siterepo.StatusCurrent {
		t.Fatalf("base version status = %q, want current", status)
	}
	if got := reconcileConfigVersion(t, fx, "blog"); got != baseV.Version {
		t.Fatalf("site config version = %d, want the base version %d", got, baseV.Version)
	}
}

// TestSiteReconcileFailsWhenConfMissing is the "the file never arrived" answer:
// failed with conf_missing, and no version is invented from an empty disk.
func TestSiteReconcileFailsWhenConfMissing(t *testing.T) {
	fx := newSiteCreateFixture(t)
	fx.seedSite(t, "blog")
	repo := newReconcileRepo(t, fx)
	pending := newReconcilePending(t, repo, "blog", "server { listen 80; }\n", 1)

	settled, err := fx.s.ReconcileSites(context.Background())
	if err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	if settled != 1 {
		t.Fatalf("settled = %d, want 1", settled)
	}
	if status, note := reconcileVersionRow(t, fx, "blog", pending.Version); status != siterepo.StatusFailed || note != "conf_missing" {
		t.Fatalf("version = %q note %q, want failed conf_missing", status, note)
	}
}

// TestSiteReconcileFailsWhenDiskUnknown is the "neither the target nor the
// base" answer: failed with disk_unknown and the file is left alone.
func TestSiteReconcileFailsWhenDiskUnknown(t *testing.T) {
	fx := newSiteCreateFixture(t)
	fx.seedSite(t, "blog")
	repo := newReconcileRepo(t, fx)
	base := "server { listen 80; server_name old.example.com; }\n"
	baseV := reconcileBaseVersion(t, fx, repo, "blog", base)
	pending := newReconcilePending(t, repo, "blog", "server { listen 81; }\n", baseV.Version)
	writeReconcileConf(t, fx.conf, "blog", "server { listen 8080; server_name other.example.com; }\n")

	settled, err := fx.s.ReconcileSites(context.Background())
	if err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	if settled != 1 {
		t.Fatalf("settled = %d, want 1", settled)
	}
	if status, note := reconcileVersionRow(t, fx, "blog", pending.Version); status != siterepo.StatusFailed || note != "disk_unknown" {
		t.Fatalf("version = %q note %q, want failed disk_unknown", status, note)
	}
	if got := reconcileConfigVersion(t, fx, "blog"); got != baseV.Version {
		t.Fatalf("site config version = %d, want the untouched base %d", got, baseV.Version)
	}
}

// TestSiteReconcileFailsWhenSiteMissing is the "the row was deleted" answer: a
// version row with no site row becomes failed with site_missing instead of
// staying pending forever.
func TestSiteReconcileFailsWhenSiteMissing(t *testing.T) {
	fx := newSiteCreateFixture(t)
	repo := newReconcileRepo(t, fx)
	pending := newReconcilePending(t, repo, "ghost", "server { listen 80; }\n", 0)

	settled, err := fx.s.ReconcileSites(context.Background())
	if err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	if settled != 1 {
		t.Fatalf("settled = %d, want 1", settled)
	}
	if status, note := reconcileVersionRow(t, fx, "ghost", pending.Version); status != siterepo.StatusFailed || note != "site_missing" {
		t.Fatalf("version = %q note %q, want failed site_missing", status, note)
	}
}

// TestSiteReconcileSkipsLockedSite pins the non-blocking rule: a site whose
// write lock is held is left pending for the next pass, not queued behind it.
func TestSiteReconcileSkipsLockedSite(t *testing.T) {
	fx := newSiteCreateFixture(t)
	fx.seedSite(t, "blog")
	repo := newReconcileRepo(t, fx)
	target := "server { listen 80; }\n"
	pending := newReconcilePending(t, repo, "blog", target, 1)
	writeReconcileConf(t, fx.conf, "blog", target)

	unlock := lockSiteUpdate("blog")
	settled, err := fx.s.ReconcileSites(context.Background())
	unlock()
	if err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	if settled != 0 {
		t.Fatalf("settled = %d while the site lock was held, want 0", settled)
	}
	if status, _ := reconcileVersionRow(t, fx, "blog", pending.Version); status != siterepo.StatusPending {
		t.Fatalf("version status = %q, want pending until the writer releases", status)
	}
}

// TestSiteReconcileWithoutStoreIsNoOp pins the fail-safe zero value: a server
// with no agent database or no site manager has nothing to reconcile, and the
// call must not panic.
func TestSiteReconcileWithoutStoreIsNoOp(t *testing.T) {
	s, _ := newTestAPIServer(t, APIOptions{})
	settled, err := s.ReconcileSites(context.Background())
	if settled != 0 || err != nil {
		t.Fatalf("reconcile without a store = (%d, %v), want (0, nil)", settled, err)
	}
}
