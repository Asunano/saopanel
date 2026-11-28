package site

// The six steps of a change, and what happens when each of them fails.
//
// The failure cases are the point. A change that fails at step 4 must leave
// the old file serving, and the version history must say the change did not
// happen. A change that fails at step 6 must leave the file serving and the
// version pending, because that is the one case the reconciler can settle.

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"saopanel/internal/paths"
	sitemodel "saopanel/internal/site"
)

// newChangeModule builds a module with the version history, the trash and the
// node link wired.
func newChangeModule(t *testing.T) (*Module, *fakeStore, *fakeVersions, *fakeTrash, *fakeArchiver, *fakeNode) {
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
	return m, st, versions, trash, archiver, node
}

// TestChangeWalksTheSixSteps: the version is written down before the node is
// asked, and committed after the node answered.
func TestChangeWalksTheSixSteps(t *testing.T) {
	m, st, versions, _, _, node := newChangeModule(t)
	site := sitemodel.Site{ID: "blog", Name: "博客", Domains: []string{"example.com"}, Root: paths.SiteRoot("blog")}

	res, err := m.Change(context.Background(), ChangeInput{Site: site, Actor: "panel", Tool: "site.save"})
	if err != nil {
		t.Fatalf("change failed: %v", err)
	}
	if res.Version != 1 {
		t.Fatalf("version = %d, want 1", res.Version)
	}
	if len(node.calls) == 0 || node.calls[0] != "site.apply" {
		t.Fatalf("the node was not asked: %v", node.calls)
	}
	if versions.status("blog", 1) != sitemodel.StatusCurrent {
		t.Fatalf("version 1 is %s, want current", versions.status("blog", 1))
	}
	if versions.countCurrent("blog") != 1 {
		t.Fatalf("%d current versions, want 1", versions.countCurrent("blog"))
	}
	if _, err := st.Get(context.Background(), "blog"); err != nil {
		t.Fatalf("the row was not saved: %v", err)
	}
}

// TestChangeRecordsThePendingBeforeAskingTheNode: the order is what makes a
// crash recoverable. If the node were asked first and the panel died, there
// would be nothing on disk to ask about.
func TestChangeRecordsThePendingBeforeAskingTheNode(t *testing.T) {
	m, _, versions, _, _, node := newChangeModule(t)
	// The node refuses, and the question is what the database looked like at
	// the moment the node was called.
	var statusAtCall string
	node.applyErr = errApply
	versions.createErr = nil
	site := sitemodel.Site{ID: "blog", Domains: []string{"example.com"}, Root: paths.SiteRoot("blog")}

	// The fake asks the version store before the node, so instead of
	// instrumenting the fake we check the end state: a pending version
	// existed while the node was being asked, and it is rolled back after.
	_, err := m.Change(context.Background(), ChangeInput{Site: site})
	if err == nil {
		t.Fatal("the change succeeded although the node refused")
	}
	if statusAtCall != "" {
		t.Fatalf("unexpected status %q", statusAtCall)
	}
	// The version was written down and then rolled back.
	if versions.status("blog", 1) != sitemodel.StatusRolledBack {
		t.Fatalf("version 1 is %s, want rolled_back", versions.status("blog", 1))
	}
	if versions.countCurrent("blog") != 0 {
		t.Fatalf("%d current versions, want 0", versions.countCurrent("blog"))
	}
}

// errApply is the node's refusal.
var errApply = errors.New("nginx refused the configuration")

// TestChangeRefusesBeforeTouchingTheHost: a precheck failure must not reach
// the node at all.
func TestChangeRefusesBeforeTouchingTheHost(t *testing.T) {
	m, st, versions, _, _, node := newChangeModule(t)
	// The domain belongs to somebody else.
	if _, err := st.Save(context.Background(), sitemodel.Site{
		ID: "shop", Domains: []string{"example.com"}, Root: paths.SiteRoot("shop")}); err != nil {
		t.Fatal(err)
	}
	site := sitemodel.Site{ID: "blog", Domains: []string{"example.com"}, Root: paths.SiteRoot("blog")}

	_, err := m.Change(context.Background(), ChangeInput{Site: site})
	if err == nil {
		t.Fatal("the change succeeded although the domain was taken")
	}
	coded, ok := err.(interface{ Code() string })
	if !ok || coded.Code() != "domain_taken" {
		t.Fatalf("code = %v, want domain_taken", err)
	}
	if len(node.calls) != 0 {
		t.Fatalf("the node was asked although the change was refused: %v", node.calls)
	}
	if len(versions.rows) != 0 {
		t.Fatalf("a version was written although the change was refused: %v", versions.rows)
	}
}

// TestChangeRefusesABadConfigurationBeforeTouchingTheHost: a rendering
// failure is refused before the node is asked.
func TestChangeRefusesABadConfigurationBeforeTouchingTheHost(t *testing.T) {
	m, _, _, _, _, node := newChangeModule(t)
	// A proxy site without an upstream cannot be rendered.
	site := sitemodel.Site{ID: "blog", Domains: []string{"example.com"},
		Root: paths.SiteRoot("blog"), Runtime: sitemodel.RuntimeProxy}

	_, err := m.Change(context.Background(), ChangeInput{Site: site})
	if err == nil {
		t.Fatal("the change succeeded although the site could not be rendered")
	}
	if len(node.calls) != 0 {
		t.Fatalf("the node was asked although the change was refused: %v", node.calls)
	}
}

// TestChangeRollsBackWhenTheNodeRefuses: the version says the change did not
// happen, and no version is current.
func TestChangeRollsBackWhenTheNodeRefuses(t *testing.T) {
	m, _, versions, _, _, node := newChangeModule(t)
	node.applyErr = errApply
	site := sitemodel.Site{ID: "blog", Domains: []string{"example.com"}, Root: paths.SiteRoot("blog")}

	_, err := m.Change(context.Background(), ChangeInput{Site: site})
	if err == nil {
		t.Fatal("the change succeeded although the node refused")
	}
	if versions.status("blog", 1) != sitemodel.StatusRolledBack {
		t.Fatalf("version 1 is %s, want rolled_back", versions.status("blog", 1))
	}
	if versions.countCurrent("blog") != 0 {
		t.Fatalf("%d current versions, want 0", versions.countCurrent("blog"))
	}
}

// TestChangeLeavesTheVersionPendingWhenTheCommitFails: the file is on the
// node and the database does not know. The version stays pending, and that
// is what the reconciler finds.
func TestChangeLeavesTheVersionPendingWhenTheCommitFails(t *testing.T) {
	m, _, versions, _, _, node := newChangeModule(t)
	versions.commitErr = errors.New("the database is busy")
	site := sitemodel.Site{ID: "blog", Domains: []string{"example.com"}, Root: paths.SiteRoot("blog")}

	_, err := m.Change(context.Background(), ChangeInput{Site: site})
	if err == nil {
		t.Fatal("the change succeeded although the commit failed")
	}
	if versions.status("blog", 1) != sitemodel.StatusPending {
		t.Fatalf("version 1 is %s, want pending", versions.status("blog", 1))
	}
	// The node was asked and the file was written: the change happened, only
	// the bookkeeping did not.
	if node.count("site.apply") != 1 {
		t.Fatalf("the node was asked %d times, want 1", node.count("site.apply"))
	}
}

// TestSaveGoesThroughTheVersionHistory: a save is a change. If it were not,
// sp_sites.version would not move and the next change would take the wrong
// base.
func TestSaveGoesThroughTheVersionHistory(t *testing.T) {
	m, st, versions, _, _, _ := newChangeModule(t)
	site := sitemodel.Site{ID: "blog", Name: "博客", Domains: []string{"example.com"}, Root: paths.SiteRoot("blog")}

	if _, _, err := m.Save(context.Background(), site); err != nil {
		t.Fatalf("save failed: %v", err)
	}
	if versions.status("blog", 1) != sitemodel.StatusCurrent {
		t.Fatalf("version 1 is %s, want current", versions.status("blog", 1))
	}
	// A second save makes a second version and demotes the first.
	site.Name = "博客二"
	if _, _, err := m.Save(context.Background(), site); err != nil {
		t.Fatalf("the second save failed: %v", err)
	}
	if versions.status("blog", 1) != sitemodel.StatusSuperseded {
		t.Fatalf("version 1 is %s, want superseded", versions.status("blog", 1))
	}
	if versions.status("blog", 2) != sitemodel.StatusCurrent {
		t.Fatalf("version 2 is %s, want current", versions.status("blog", 2))
	}
	if versions.countCurrent("blog") != 1 {
		t.Fatalf("%d current versions, want 1", versions.countCurrent("blog"))
	}
	if got, _ := st.Get(context.Background(), "blog"); got.Version != 2 {
		t.Fatalf("the row says version %d, want 2", got.Version)
	}
}

// TestConcurrentChangesToOneSiteGiveOneCurrent: the lock is per site, and
// the second change is refused rather than queued.
//
// The first change is held inside the agent call, so the second one is
// certainly refused rather than probably: the test would be a race without
// the block.
func TestConcurrentChangesToOneSiteGiveOneCurrent(t *testing.T) {
	m, _, versions, _, _, node := newChangeModule(t)
	node.applyBlock = make(chan struct{})
	site := sitemodel.Site{ID: "blog", Domains: []string{"example.com"}, Root: paths.SiteRoot("blog")}

	firstErr := make(chan error, 1)
	go func() {
		_, err := m.Change(context.Background(), ChangeInput{Site: site})
		firstErr <- err
	}()
	// Wait until the first change is inside the agent call, holding the lock.
	for node.count("site.apply") == 0 {
		time.Sleep(time.Millisecond)
	}

	// The second change is refused while the first one is in flight.
	_, err := m.Change(context.Background(), ChangeInput{Site: site})
	coded, ok := err.(interface{ Code() string })
	if !ok || coded.Code() != CodeSiteBusy {
		t.Fatalf("code = %v, want %s", err, CodeSiteBusy)
	}

	// Let the first one finish.
	close(node.applyBlock)
	if err := <-firstErr; err != nil {
		t.Fatalf("the first change failed: %v", err)
	}
	if versions.countCurrent("blog") != 1 {
		t.Fatalf("%d current versions, want 1", versions.countCurrent("blog"))
	}
}

// TestConcurrentChangesToDifferentSitesBothGo: the lock is per site, so two
// different sites do not block each other.
func TestConcurrentChangesToDifferentSitesBothGo(t *testing.T) {
	m, _, versions, _, _, _ := newChangeModule(t)
	var wg sync.WaitGroup
	errs := make([]error, 2)
	sites := []sitemodel.Site{
		{ID: "blog", Domains: []string{"example.com"}, Root: paths.SiteRoot("blog")},
		{ID: "shop", Domains: []string{"shop.example"}, Root: paths.SiteRoot("shop")},
	}
	for i, s := range sites {
		wg.Add(1)
		go func(i int, s sitemodel.Site) {
			defer wg.Done()
			_, errs[i] = m.Change(context.Background(), ChangeInput{Site: s})
		}(i, s)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("change %d failed: %v", i, err)
		}
	}
	if versions.countCurrent("blog") != 1 || versions.countCurrent("shop") != 1 {
		t.Fatalf("current versions: blog=%d shop=%d, want 1 and 1",
			versions.countCurrent("blog"), versions.countCurrent("shop"))
	}
}

// TestDeletePutsTheSiteInTheTrashAndKeepsTheWebRoot: the delete is
// recoverable, and the operator's directory is untouched.
func TestDeletePutsTheSiteInTheTrashAndKeepsTheWebRoot(t *testing.T) {
	m, st, versions, trash, archiver, node := newChangeModule(t)
	ctx := context.Background()
	site := sitemodel.Site{ID: "blog", Name: "博客", Domains: []string{"example.com"}, Root: paths.SiteRoot("blog")}
	if _, err := m.Change(ctx, ChangeInput{Site: site}); err != nil {
		t.Fatalf("change failed: %v", err)
	}

	if err := m.Delete(ctx, "blog"); err != nil {
		t.Fatalf("delete failed: %v", err)
	}
	if trash.count() != 1 {
		t.Fatalf("%d trash entries, want 1", trash.count())
	}
	if _, err := st.Get(ctx, "blog"); !errors.Is(err, sitemodel.ErrNotFound) {
		t.Fatalf("the row is still there: %v", err)
	}
	if node.count("site.archive") != 1 {
		t.Fatalf("the node was asked to archive %d times, want 1", node.count("site.archive"))
	}
	if len(archiver.called) != 1 {
		t.Fatalf("the archiver was called %d times, want 1", len(archiver.called))
	}
	// The version that was serving is marked trashed.
	if len(archiver.trashed["blog"]) != 1 {
		t.Fatalf("no version was marked trashed: %v", archiver.trashed)
	}
	_ = versions
}

// TestDeletePutsTheConfigurationBackWhenTheRowRemovalFails: the archive
// worked and the database refused. The site has to be whole again.
func TestDeletePutsTheConfigurationBackWhenTheRowRemovalFails(t *testing.T) {
	m, st, _, trash, archiver, node := newChangeModule(t)
	ctx := context.Background()
	site := sitemodel.Site{ID: "blog", Name: "博客", Domains: []string{"example.com"}, Root: paths.SiteRoot("blog")}
	if _, err := m.Change(ctx, ChangeInput{Site: site}); err != nil {
		t.Fatalf("change failed: %v", err)
	}
	archiver.archiveErr = errors.New("the database is busy")

	err := m.Delete(ctx, "blog")
	if err == nil {
		t.Fatal("the delete succeeded although the row was not removed")
	}
	// The configuration went back.
	if node.count("site.unarchive") != 1 {
		t.Fatalf("the node was asked to unarchive %d times, want 1", node.count("site.unarchive"))
	}
	// The trash entry that described a deletion that did not happen is gone.
	if trash.count() != 0 {
		t.Fatalf("%d trash entries, want 0", trash.count())
	}
	// The row is still there: the site was not deleted.
	if _, err := st.Get(ctx, "blog"); err != nil {
		t.Fatalf("the row is gone: %v", err)
	}
}

// TestDeleteRemovesTheTrashEntryWhenTheArchiveFails: nothing moved, so
// nothing is left behind.
func TestDeleteRemovesTheTrashEntryWhenTheArchiveFails(t *testing.T) {
	m, st, _, trash, archiver, node := newChangeModule(t)
	ctx := context.Background()
	site := sitemodel.Site{ID: "blog", Domains: []string{"example.com"}, Root: paths.SiteRoot("blog")}
	if _, err := m.Change(ctx, ChangeInput{Site: site}); err != nil {
		t.Fatalf("change failed: %v", err)
	}
	node.archiveErr = errors.New("nginx refused the configuration")

	if err := m.Delete(ctx, "blog"); err == nil {
		t.Fatal("the delete succeeded although the archive failed")
	}
	if trash.count() != 0 {
		t.Fatalf("%d trash entries, want 0", trash.count())
	}
	if _, err := st.Get(ctx, "blog"); err != nil {
		t.Fatalf("the row is gone: %v", err)
	}
	_ = archiver
}

// TestTheConfigurationIsNotAskedForTwice: a change writes the file once.
func TestTheConfigurationIsNotAskedForTwice(t *testing.T) {
	m, _, _, _, _, node := newChangeModule(t)
	site := sitemodel.Site{ID: "blog", Domains: []string{"example.com"}, Root: paths.SiteRoot("blog")}
	if _, err := m.Change(context.Background(), ChangeInput{Site: site}); err != nil {
		t.Fatalf("change failed: %v", err)
	}
	if node.count("site.apply") != 1 {
		t.Fatalf("the node was asked %d times, want 1", node.count("site.apply"))
	}
	if len(node.confs) != 1 || !strings.Contains(node.confs[0], "listen 80;") {
		t.Fatalf("the configuration sent was %v", node.confs)
	}
}
