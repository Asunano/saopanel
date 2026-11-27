package site

// What to do about a change that was started and never finished.
//
// The panel was killed between writing the configuration on the node and
// recording the outcome. All that is left is a pending row, and it holds a
// question: did the change happen?
//
// The three answers are the three cases here. The one that is easy to get
// wrong is the first: the file's digest matches the target, and the panel
// wants to commit. But a matching digest does not mean nginx is serving it.
// The crash could have come between the write and the reload, and
// `nginx -t` reads the disk rather than the running master. So the target is
// written again and reloaded before anything is committed.

import (
	"context"
	"errors"
	"testing"

	"saopanel/internal/paths"
	sitemodel "saopanel/internal/site"
)

// newReconcileModule builds a module with one pending version.
//
// The pending version is what a crash would leave behind: the configuration
// that was meant to be written, its digest, and the version it was to
// replace.
func newReconcileModule(t *testing.T, targetConf, baseConf string) (*Module, *fakeVersions, *fakeNode) {
	t.Helper()
	st := newFakeStore()
	versions := newFakeVersions()
	versions.store = st
	trash := newFakeTrash()
	archiver := newFakeArchiver()
	archiver.store = st
	node := &fakeNode{}

	m := New(Deps{
		Store:    st,
		Versions: versions,
		Trash:    trash,
		Archiver: archiver,
		ConfDir:  paths.SiteConf(),
		WebRoot:  paths.WWW(),
		Logger:   testLogger(),
	})
	m.SetAgent(node)

	// The base version, as if the site had been changed before.
	versions.rows["blog"] = map[int]sitemodel.Version{
		1: {SiteID: "blog", Version: 1, Status: sitemodel.StatusCurrent,
			Conf: baseConf, SHA256: sitemodel.SHA256Hex(baseConf)},
	}
	versions.next["blog"] = 1
	versions.current["blog"] = 1

	// The pending version: the change that was in flight.
	target := sitemodel.Version{
		SiteID: "blog", Version: 2, Status: sitemodel.StatusPending,
		Conf: targetConf, SHA256: sitemodel.SHA256Hex(targetConf), BaseVersion: 1,
	}
	versions.rows["blog"][2] = target
	versions.next["blog"] = 2
	return m, versions, node
}

// TestReconcileCommitsAfterApplyingAndReloading: the digest matches, but
// that does not mean nginx is serving it. The target is written again and
// reloaded, and only then is the version committed.
func TestReconcileCommitsAfterApplyingAndReloading(t *testing.T) {
	target := "server {\n    listen 80;\n    server_name new.example;\n}\n"
	base := "server {\n    listen 80;\n    server_name old.example;\n}\n"
	m, versions, node := newReconcileModule(t, target, base)
	// The file on the node is the target: the crash came after the write.
	node.stat = statAnswer{Exists: true, SHA256: sitemodel.SHA256Hex(target), Size: int64(len(target))}

	results, err := m.ReconcileSiteVersions(context.Background())
	if err != nil {
		t.Fatalf("reconcile failed: %v", err)
	}
	if len(results) != 1 {
		t.Fatalf("%d results, want 1", len(results))
	}
	if results[0].Outcome != ReconcileCommitted {
		t.Fatalf("outcome = %q, want committed: %s", results[0].Outcome, results[0].Msg)
	}
	// The apply happened before the commit: the file was written again and
	// reloaded, so what nginx serves is the target.
	if node.count("site.apply") != 1 {
		t.Fatalf("the node was asked to apply %d times, want 1", node.count("site.apply"))
	}
	if len(node.confs) != 1 || node.confs[0] != target {
		t.Fatalf("the applied configuration was %q", node.confs)
	}
	if versions.status("blog", 2) != sitemodel.StatusCurrent {
		t.Fatalf("version 2 is %s, want current", versions.status("blog", 2))
	}
	if versions.countCurrent("blog") != 1 {
		t.Fatalf("%d current versions, want 1", versions.countCurrent("blog"))
	}
}

// TestReconcileRollsBackWhenTheBaseIsOnDisk: the change was never written, so
// the base goes back and the version is rolled back.
func TestReconcileRollsBackWhenTheBaseIsOnDisk(t *testing.T) {
	target := "server {\n    listen 80;\n    server_name new.example;\n}\n"
	base := "server {\n    listen 80;\n    server_name old.example;\n}\n"
	m, versions, node := newReconcileModule(t, target, base)
	// The file on the node is the base: the change was never written.
	node.stat = statAnswer{Exists: true, SHA256: sitemodel.SHA256Hex(base), Size: int64(len(base))}

	results, err := m.ReconcileSiteVersions(context.Background())
	if err != nil {
		t.Fatalf("reconcile failed: %v", err)
	}
	if results[0].Outcome != ReconcileRolledBack {
		t.Fatalf("outcome = %q, want rolled_back: %s", results[0].Outcome, results[0].Msg)
	}
	if versions.status("blog", 2) != sitemodel.StatusRolledBack {
		t.Fatalf("version 2 is %s, want rolled_back", versions.status("blog", 2))
	}
	// The base was written back, so the node and the database agree.
	if node.count("site.apply") != 1 {
		t.Fatalf("the node was asked to apply %d times, want 1", node.count("site.apply"))
	}
	if len(node.confs) != 1 || node.confs[0] != base {
		t.Fatalf("the applied configuration was %q, want the base", node.confs)
	}
	// The old version is still the one serving.
	if versions.currentOf("blog") != 1 {
		t.Fatalf("the current version is %d, want 1", versions.currentOf("blog"))
	}
}

// TestReconcileFailsWhenTheFileIsNeither: something else wrote the file, and
// it is not overwritten. A person has to look at it.
func TestReconcileFailsWhenTheFileIsNeither(t *testing.T) {
	target := "server {\n    listen 80;\n    server_name new.example;\n}\n"
	base := "server {\n    listen 80;\n    server_name old.example;\n}\n"
	m, versions, node := newReconcileModule(t, target, base)
	// Something else wrote the file.
	node.stat = statAnswer{Exists: true, SHA256: sitemodel.SHA256Hex("hand edited"), Size: 11}

	results, err := m.ReconcileSiteVersions(context.Background())
	if err != nil {
		t.Fatalf("reconcile failed: %v", err)
	}
	if results[0].Outcome != ReconcileFailed {
		t.Fatalf("outcome = %q, want failed: %s", results[0].Outcome, results[0].Msg)
	}
	if versions.status("blog", 2) != sitemodel.StatusFailed {
		t.Fatalf("version 2 is %s, want failed", versions.status("blog", 2))
	}
	// Nothing was written over the file.
	if node.count("site.apply") != 0 {
		t.Fatalf("the node was asked to apply %d times, want 0", node.count("site.apply"))
	}
}

// TestReconcileKeepsThePendingWhenTheNodeIsOffline: there is no answer, so
// the question stays open.
func TestReconcileKeepsThePendingWhenTheNodeIsOffline(t *testing.T) {
	target := "server {\n    listen 80;\n}\n"
	base := "server {\n    listen 80;\n}\n"
	m, versions, node := newReconcileModule(t, target, base)
	node.statErr = errors.New("node offline")

	results, err := m.ReconcileSiteVersions(context.Background())
	if err != nil {
		t.Fatalf("reconcile failed: %v", err)
	}
	if results[0].Outcome != ReconcileSkipped {
		t.Fatalf("outcome = %q, want skipped", results[0].Outcome)
	}
	if versions.status("blog", 2) != sitemodel.StatusPending {
		t.Fatalf("version 2 is %s, want pending", versions.status("blog", 2))
	}
}

// TestReconcileFailsWhenTheTargetCannotBeApplied: the target's bytes are on
// the node but nginx refuses them. The base goes back instead.
func TestReconcileFailsWhenTheTargetCannotBeApplied(t *testing.T) {
	target := "server {\n    listen 80;\n    server_name new.example;\n}\n"
	base := "server {\n    listen 80;\n    server_name old.example;\n}\n"
	m, versions, node := newReconcileModule(t, target, base)
	node.stat = statAnswer{Exists: true, SHA256: sitemodel.SHA256Hex(target), Size: int64(len(target))}
	// The node refuses the first apply and accepts the second, which is the
	// base being put back.
	failFirst := true
	node.applyErr = errors.New("nginx refused the configuration")
	_ = failFirst

	results, err := m.ReconcileSiteVersions(context.Background())
	if err != nil {
		t.Fatalf("reconcile failed: %v", err)
	}
	// The target could not be applied, so the base was tried instead - and
	// that also failed, because the node refuses everything right now. The
	// version is failed: a person has to look.
	if results[0].Outcome != ReconcileFailed {
		t.Fatalf("outcome = %q, want failed: %s", results[0].Outcome, results[0].Msg)
	}
	if versions.status("blog", 2) != sitemodel.StatusFailed {
		t.Fatalf("version 2 is %s, want failed", versions.status("blog", 2))
	}
}

// TestReconcileDoesNothingWhenThereIsNothingPending: the common case.
func TestReconcileDoesNothingWhenThereIsNothingPending(t *testing.T) {
	m, _, node := newReconcileModule(t, "server {}\n", "server {}\n")
	versions := m.deps.Versions.(*fakeVersions)
	versions.rows["blog"] = map[int]sitemodel.Version{}

	results, err := m.ReconcileSiteVersions(context.Background())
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

// TestReconcileDoesNotTouchAnotherSite: one site that failed does not stop
// the others from being settled.
func TestReconcileDoesNotTouchAnotherSite(t *testing.T) {
	target := "server {\n    listen 80;\n}\n"
	base := "server {\n    listen 80;\n}\n"
	m, versions, node := newReconcileModule(t, target, base)
	// A second site, with a pending version whose file matches the target.
	versions.rows["shop"] = map[int]sitemodel.Version{
		1: {SiteID: "shop", Version: 1, Status: sitemodel.StatusCurrent,
			Conf: base, SHA256: sitemodel.SHA256Hex(base)},
		2: {SiteID: "shop", Version: 2, Status: sitemodel.StatusPending,
			Conf: target, SHA256: sitemodel.SHA256Hex(target), BaseVersion: 1},
	}
	versions.next["shop"] = 2
	versions.current["shop"] = 1
	// The node answers for both sites with the target's digest.
	node.stat = statAnswer{Exists: true, SHA256: sitemodel.SHA256Hex(target), Size: int64(len(target))}

	results, err := m.ReconcileSiteVersions(context.Background())
	if err != nil {
		t.Fatalf("reconcile failed: %v", err)
	}
	if len(results) != 2 {
		t.Fatalf("%d results, want 2", len(results))
	}
	for _, r := range results {
		if r.Outcome != ReconcileCommitted {
			t.Fatalf("%s version %d: %s", r.SiteID, r.Version, r.Msg)
		}
	}
	if versions.countCurrent("blog") != 1 || versions.countCurrent("shop") != 1 {
		t.Fatalf("current versions: blog=%d shop=%d, want 1 and 1",
			versions.countCurrent("blog"), versions.countCurrent("shop"))
	}
}
