package site

// The rules behind restore and purge: exact bytes, a new version number, and
// no resurrection of a site that the caller did not ask to restore.

import (
	"context"
	"errors"
	"testing"
	"time"

	sitemodel "saopanel/internal/site"
)

func seedVersionedSite(t *testing.T, m *Module) sitemodel.Site {
	t.Helper()
	res, err := m.Change(context.Background(), ChangeInput{
		Site:  sitemodel.Site{ID: "blog", Name: "博客", Domains: []string{"example.com"}},
		Actor: "tester", Tool: "site.save",
	})
	if err != nil {
		t.Fatalf("seed site: %v", err)
	}
	return res.Site
}

func onlyTrash(t *testing.T, trash *fakeTrash) sitemodel.Trash {
	t.Helper()
	if len(trash.rows) != 1 {
		t.Fatalf("trash holds %d entries, want 1", len(trash.rows))
	}
	for _, entry := range trash.rows {
		return entry
	}
	return sitemodel.Trash{}
}

func codeOf(err error) string {
	var coded interface{ Code() string }
	if errors.As(err, &coded) {
		return coded.Code()
	}
	return ""
}

func TestRestoreAVersionGoesThroughTheSixSteps(t *testing.T) {
	m, _, versions, _, _, node := newChangeModule(t)
	ctx := context.Background()
	first := seedVersionedSite(t, m)
	second, err := m.Change(ctx, ChangeInput{
		Site:  sitemodel.Site{ID: "blog", Name: "博客二", Domains: []string{"example.com"}},
		Actor: "tester", Tool: "site.save",
	})
	if err != nil {
		t.Fatalf("second change: %v", err)
	}
	target, err := versions.GetVersion(ctx, "blog", first.Version)
	if err != nil {
		t.Fatalf("read target version: %v", err)
	}
	applies := node.count("site.apply")

	res, err := m.RestoreVersion(ctx, "blog", first.Version, "tester", "site.restore")
	if err != nil {
		t.Fatalf("restore: %v", err)
	}
	if node.count("site.apply") != applies+1 {
		t.Fatalf("site.apply calls = %d, want %d", node.count("site.apply"), applies+1)
	}
	if res.Site.Version != second.Version+1 {
		t.Fatalf("restored version = %d, want %d", res.Site.Version, second.Version+1)
	}
	if versions.status("blog", first.Version) != sitemodel.StatusSuperseded {
		t.Fatalf("first version is %s, want superseded", versions.status("blog", first.Version))
	}
	if versions.status("blog", second.Version) != sitemodel.StatusSuperseded {
		t.Fatalf("second version is %s, want superseded", versions.status("blog", second.Version))
	}
	if versions.status("blog", res.Site.Version) != sitemodel.StatusCurrent {
		t.Fatalf("restored version is %s, want current", versions.status("blog", res.Site.Version))
	}
	if versions.countCurrent("blog") != 1 {
		t.Fatalf("%d current versions, want 1", versions.countCurrent("blog"))
	}
	if got := node.confs[len(node.confs)-1]; got != target.Conf {
		t.Fatalf("the restored bytes differ from version %d", first.Version)
	}
}

func TestRestoreTheCurrentVersionIsRefused(t *testing.T) {
	m, _, versions, _, _, node := newChangeModule(t)
	ctx := context.Background()
	site := seedVersionedSite(t, m)
	applies := node.count("site.apply")

	_, err := m.RestoreVersion(ctx, "blog", site.Version, "tester", "site.restore")
	if code := codeOf(err); code != CodeVersionIsCurrent {
		t.Fatalf("code = %q, want %q (err=%v)", code, CodeVersionIsCurrent, err)
	}
	if node.count("site.apply") != applies {
		t.Fatalf("a refused restore reached the node: %v", node.calls)
	}
	if len(versions.rows["blog"]) != 1 {
		t.Fatalf("a refused restore wrote a version: %+v", versions.rows["blog"])
	}
}

func TestRestoreKeepsTheNewerVersions(t *testing.T) {
	m, _, versions, _, _, _ := newChangeModule(t)
	ctx := context.Background()
	first := seedVersionedSite(t, m)
	second, err := m.Change(ctx, ChangeInput{
		Site:  sitemodel.Site{ID: "blog", Name: "博客二", Domains: []string{"example.com"}},
		Actor: "tester", Tool: "site.save",
	})
	if err != nil {
		t.Fatalf("second change: %v", err)
	}
	res, err := m.RestoreVersion(ctx, "blog", first.Version, "tester", "site.restore")
	if err != nil {
		t.Fatalf("restore: %v", err)
	}
	for _, version := range []int{first.Version, second.Version, res.Site.Version} {
		if _, err := versions.GetVersion(ctx, "blog", version); err != nil {
			t.Fatalf("version %d disappeared: %v", version, err)
		}
	}
	if versions.status("blog", res.Site.Version) != sitemodel.StatusCurrent {
		t.Fatalf("restored version is %s, want current", versions.status("blog", res.Site.Version))
	}
}

func TestRestoreFromTheTrashBringsTheSiteBack(t *testing.T) {
	m, st, versions, trash, _, node := newChangeModule(t)
	ctx := context.Background()
	seedVersionedSite(t, m)
	if err := m.Delete(ctx, "blog"); err != nil {
		t.Fatalf("delete: %v", err)
	}
	entry := onlyTrash(t, trash)
	callsBefore := len(node.calls)

	res, err := m.RestoreTrash(ctx, entry.ID, "tester", "site.trash.restore")
	if err != nil {
		t.Fatalf("restore trash: %v", err)
	}
	if res.Site.ID != "blog" {
		t.Fatalf("restored site = %+v", res.Site)
	}
	if _, err := st.Get(ctx, "blog"); err != nil {
		t.Fatalf("the site row did not come back: %v", err)
	}
	if versions.currentOf("blog") == 0 {
		t.Fatal("the restored site has no current version")
	}
	if restored := trash.rows[entry.ID]; restored.RestoredAt == nil {
		t.Fatal("the trash entry was not marked restored")
	}
	if got := node.confs[len(node.confs)-1]; got != entry.Conf {
		t.Fatal("the restored bytes differ from the trash entry")
	}
	for _, call := range node.calls[callsBefore:] {
		if call == "site.delete" || call == "site.archive" || call == "site.unarchive" {
			t.Fatalf("restore changed the trash on the node: %v", node.calls[callsBefore:])
		}
	}
}

func TestPurgeRemovesTheEntryAndNothingElse(t *testing.T) {
	m, st, _, trash, _, node := newChangeModule(t)
	ctx := context.Background()
	seedVersionedSite(t, m)
	if err := m.Delete(ctx, "blog"); err != nil {
		t.Fatalf("delete: %v", err)
	}
	entry := onlyTrash(t, trash)
	deletes := node.count("site.delete")

	if err := m.PurgeTrash(ctx, entry.ID); err != nil {
		t.Fatalf("purge: %v", err)
	}
	if trash.count() != 0 {
		t.Fatalf("the entry survived the purge: %+v", trash.rows)
	}
	if node.count("site.purgeTrash") != 1 {
		t.Fatalf("site.purgeTrash calls = %d, want 1", node.count("site.purgeTrash"))
	}
	if node.count("site.delete") != deletes {
		t.Fatalf("purge removed something besides the trash entry: %v", node.calls)
	}
	if _, err := st.Get(ctx, "blog"); !errors.Is(err, sitemodel.ErrNotFound) {
		t.Fatalf("purge resurrected the site or changed its row: %v", err)
	}
}

func TestAnExpiredEntryCannotBeRestored(t *testing.T) {
	m, _, _, trash, _, node := newChangeModule(t)
	ctx := context.Background()
	old := time.Now().UTC().AddDate(0, 0, -sitemodel.MaxTrashDays-1)
	if err := trash.InsertTrash(ctx, sitemodel.Trash{
		ID: "trash-old", SiteID: "ghost", Conf: "server { listen 80; }",
		DeletedAt: old,
	}); err != nil {
		t.Fatalf("insert trash: %v", err)
	}

	_, err := m.RestoreTrash(ctx, "trash-old", "tester", "site.trash.restore")
	if code := codeOf(err); code != CodeTrashExpired {
		t.Fatalf("code = %q, want %q (err=%v)", code, CodeTrashExpired, err)
	}
	if node.count("site.apply") != 0 {
		t.Fatalf("an expired restore reached the node: %v", node.calls)
	}
}

// TestRestoreReturnsTheCommittedVersionOnARealDatabase is the regression the
// fake store could not see: the real Store.Save intentionally leaves
// sp_sites.version where it was, and CommitVersion moves it. A response built
// from Save's return value therefore reported the old version even though the
// transaction had committed the new one.
func TestRestoreReturnsTheCommittedVersionOnARealDatabase(t *testing.T) {
	m, st, _ := newRealDeleteModule(t)
	ctx := context.Background()
	saveRealSite(t, st, "blog")
	site, err := st.Get(ctx, "blog")
	if err != nil {
		t.Fatalf("read site: %v", err)
	}
	site.Name = "博客二"
	if _, _, err := m.Save(ctx, site); err != nil {
		t.Fatalf("second save: %v", err)
	}

	res, err := m.RestoreVersion(ctx, "blog", 1, "tester", "site.restore")
	if err != nil {
		t.Fatalf("restore: %v", err)
	}
	if res.Site.Version != 3 {
		t.Fatalf("response site version = %d, want 3", res.Site.Version)
	}
	row, err := st.Get(ctx, "blog")
	if err != nil {
		t.Fatalf("read site after restore: %v", err)
	}
	if row.Version != 3 {
		t.Fatalf("stored site version = %d, want 3", row.Version)
	}
	current, err := st.CurrentVersion(ctx, "blog")
	if err != nil {
		t.Fatalf("read current version: %v", err)
	}
	if current.Version != 3 {
		t.Fatalf("current version = %d, want 3", current.Version)
	}
}
