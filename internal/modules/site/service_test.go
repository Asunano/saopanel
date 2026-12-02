package site

// The rules a write follows: apply first, persist second, and undo the file
// when the row cannot be recorded.

import (
	"context"
	"errors"
	"strings"
	"testing"

	"saopanel/internal/paths"
	sitemodel "saopanel/internal/site"
)

// TestSaveAppliesThenPersists.
func TestSaveAppliesThenPersists(t *testing.T) {
	st, c := newFakeStore(), &fakeCaller{readCode: "nginx_missing"}
	m := newTestModule(t, st, c)
	v, warnings, err := m.Save(context.Background(), wantSite())
	if err != nil {
		t.Fatal(err)
	}
	if len(warnings) != 0 {
		t.Fatalf("warnings = %v", warnings)
	}
	if got := c.only(); len(got) != 1 || got[0] != "site.apply" {
		t.Fatalf("calls = %v, want one site.apply", got)
	}
	if len(c.conf) != 1 || !strings.Contains(c.conf[0], "server_name example.com;") {
		t.Fatalf("the rendered config did not reach the agent: %q", c.conf)
	}
	if v.ID != "blog" || v.Root != paths.SiteRoot("blog") {
		t.Fatalf("saved = %+v", v)
	}
	if len(st.rows) != 1 {
		t.Fatalf("rows = %d", len(st.rows))
	}
}

// TestSavePersistsCategory: the category is part of the site a save returns
// and the row the list reads, not a front-end-only label.
func TestSavePersistsCategory(t *testing.T) {
	st, c := newFakeStore(), &fakeCaller{readCode: "nginx_missing"}
	m := newTestModule(t, st, c)
	in := wantSite()
	in.Category = "客户项目"
	saved, _, err := m.Save(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	if saved.Category != "客户项目" {
		t.Fatalf("saved category = %q, want 客户项目", saved.Category)
	}
	got, err := st.Get(context.Background(), "blog")
	if err != nil {
		t.Fatal(err)
	}
	if got.Category != "客户项目" {
		t.Fatalf("stored category = %q, want 客户项目", got.Category)
	}
}

// TestSaveRefusedByNginxLeavesNoRow: the failure has to be visible as a failure,
// not as a site that is listed but not served.
func TestSaveRefusedByNginxLeavesNoRow(t *testing.T) {
	st := newFakeStore()
	c := &fakeCaller{readCode: "nginx_missing", applyErr: &sitemodel.Error{
		CodeName: "nginx_test_failed", Msg: "nginx -t: unexpected end of file"}}
	m := newTestModule(t, st, c)
	_, _, err := m.Save(context.Background(), wantSite())
	if err == nil {
		t.Fatal("a config nginx refused was accepted")
	}
	var coded interface{ Code() string }
	if !errors.As(err, &coded) || coded.Code() != "nginx_test_failed" {
		t.Fatalf("err = %v, want nginx_test_failed", err)
	}
	if len(st.rows) != 0 {
		t.Fatalf("a refused config became a row: %+v", st.rows)
	}
}

// TestSaveThatCannotPersistPutsTheFileBack: for a create the rollback is a
// delete, for an update it is a re-apply of the previous rendering.
func TestSaveThatCannotPersistPutsTheFileBack(t *testing.T) {
	t.Run("create", func(t *testing.T) {
		st := newFakeStore()
		st.saveErr = errors.New("disk full")
		c := &fakeCaller{readCode: "nginx_missing"}
		m := newTestModule(t, st, c)
		if _, _, err := m.Save(context.Background(), wantSite()); err == nil {
			t.Fatal("a save that could not be recorded was accepted")
		}
		if got := c.only(); len(got) != 2 || got[0] != "site.apply" || got[1] != "site.delete" {
			t.Fatalf("calls = %v, want apply then delete", got)
		}
	})

	t.Run("update", func(t *testing.T) {
		st := newFakeStore()
		old, err := sitemodel.Normalize(sitemodel.Site{ID: "blog", Domains: []string{"old.example"}}, paths.WWW())
		if err != nil {
			t.Fatal(err)
		}
		st.rows["blog"] = old
		st.saveErr = errors.New("disk full")
		c := &fakeCaller{readCode: "nginx_missing"}
		m := newTestModule(t, st, c)
		if _, _, err := m.Save(context.Background(), wantSite()); err == nil {
			t.Fatal("a save that could not be recorded was accepted")
		}
		got := c.only()
		if len(got) != 2 || got[0] != "site.apply" || got[1] != "site.apply" {
			t.Fatalf("calls = %v, want apply then re-apply", got)
		}
		if !strings.Contains(c.conf[1], "server_name old.example;") {
			t.Fatalf("the rollback did not restore the previous config: %q", c.conf[1])
		}
	})
}

// TestSaveRefusesATakenDomain: nginx would accept two files for one name and
// serve whichever loaded first.
func TestSaveRefusesATakenDomain(t *testing.T) {
	st := newFakeStore()
	first, err := sitemodel.Normalize(sitemodel.Site{ID: "shop", Domains: []string{"example.com"}}, paths.WWW())
	if err != nil {
		t.Fatal(err)
	}
	st.rows["shop"] = first
	c := &fakeCaller{readCode: "nginx_missing"}
	m := newTestModule(t, st, c)
	_, _, err = m.Save(context.Background(), wantSite())
	var coded interface{ Code() string }
	if !errors.As(err, &coded) || coded.Code() != "domain_taken" {
		t.Fatalf("err = %v, want domain_taken", err)
	}
	if len(c.only()) != 0 {
		t.Fatalf("a taken domain still reached the host: %v", c.only())
	}
}

// TestSaveWarnsAboutAForeignServerName: replacing an existing vhost is a
// legitimate thing to do, so it is a warning and the write goes through.
func TestSaveWarnsAboutAForeignServerName(t *testing.T) {
	st := newFakeStore()
	c := &fakeCaller{dump: `# configuration file /etc/nginx/conf.d/legacy.conf:
server {
    listen 80;
    server_name example.com;
}
`}
	m := newTestModule(t, st, c)
	_, warnings, err := m.Save(context.Background(), wantSite())
	if err != nil {
		t.Fatal(err)
	}
	if len(warnings) != 1 || !strings.Contains(warnings[0], "/etc/nginx/conf.d/legacy.conf") {
		t.Fatalf("warnings = %v", warnings)
	}
}

// TestDeleteKeepsTheRoot: the module never sends a root to be removed, and the
// agent has no verb that would.
//
// The configuration is archived rather than deleted: it goes to the trash and
// waits there, so a delete that was a mistake can be taken back.
func TestDeleteKeepsTheRoot(t *testing.T) {
	st := newFakeStore()
	v, err := sitemodel.Normalize(wantSite(), paths.WWW())
	if err != nil {
		t.Fatal(err)
	}
	st.rows["blog"] = v
	c := &fakeCaller{}
	m := newTestModule(t, st, c)
	if err := m.Delete(context.Background(), "blog"); err != nil {
		t.Fatal(err)
	}
	if got := c.only(); len(got) != 1 || got[0] != "site.archive" {
		t.Fatalf("calls = %v, want one site.archive", got)
	}
	if len(st.rows) != 0 {
		t.Fatal("the row survived its delete")
	}
}

// TestDeleteStopsWhenTheHostRefuses: a configuration that could not be moved
// aside must not leave a row that says the site is gone.
func TestDeleteStopsWhenTheHostRefuses(t *testing.T) {
	st := newFakeStore()
	v, _ := sitemodel.Normalize(wantSite(), paths.WWW())
	st.rows["blog"] = v
	c := &fakeCaller{archiveErr: &sitemodel.Error{CodeName: "archive_failed", Msg: "read-only file system"}}
	m := newTestModule(t, st, c)
	if err := m.Delete(context.Background(), "blog"); err == nil {
		t.Fatal("a delete the host refused was reported as done")
	}
	if len(st.rows) != 1 {
		t.Fatal("the row was removed while the file stayed")
	}
}
