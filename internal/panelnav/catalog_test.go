package panelnav

import (
	"reflect"
	"testing"
)

// page returns a structurally valid page so a test can vary one field.
func page(key string) Page {
	return Page{
		Key:       key,
		Path:      "/" + key,
		Component: key,
		Title:     key,
		Icon:      "home",
		Order:     1,
		Group:     "测试",
		Enabled:   true,
	}
}

func TestDefaultCatalogIsCompleteAndExact(t *testing.T) {
	want := []Page{
		{Key: "dashboard", Path: "/dashboard", Component: "home", Title: "首页", Icon: "home", Order: 10, Group: "概览", Enabled: true},
		{Key: "monitor", Path: "/monitor", Component: "monitor", Title: "监控", Icon: "speedometer", Order: 30, Group: "概览", Enabled: true},
		{Key: "site", Path: "/site", Component: "site", Title: "网站", Icon: "globe", Order: 110, Group: "站点", Enabled: true},
		{Key: "appstore", Path: "/appstore", Component: "appstore", Title: "应用商店", Icon: "apps", Order: 20, Group: "站点", Enabled: true},
		{Key: "database", Path: "/database", Component: "database", Title: "数据库", Icon: "database", Order: 130, Group: "站点", Enabled: true},
		{Key: "docker", Path: "/docker", Component: "docker", Title: "容器", Icon: "box", Order: 120, Group: "站点", Enabled: true},
		{Key: "file", Path: "/file", Component: "file", Title: "文件", Icon: "folder", Order: 60, Group: "运维", Enabled: true},
		{Key: "logs", Path: "/logs", Component: "logs", Title: "日志", Icon: "file-text", Order: 70, Group: "运维", Enabled: true},
		{Key: "cron", Path: "/cron", Component: "cron", Title: "计划任务", Icon: "clock", Order: 100, Group: "运维", Enabled: true},
		{Key: "terminal", Path: "/terminal", Component: "terminal", Title: "终端", Icon: "terminal", Order: 40, Group: "系统", Enabled: true},
		{Key: "security", Path: "/security", Component: "security", Title: "安全", Icon: "shield", Order: 140, Group: "安全", Enabled: true},
		{Key: "system", Path: "/system", Component: "system", Title: "系统", Icon: "cpu", Order: 20, Group: "系统", Enabled: true},
		{Key: "ai", Path: "/ai", Component: "ai", Title: "AI助手", Icon: "sparkles", Order: 80, Group: "智能", Enabled: true},
		{Key: "settings", Path: "/settings", Component: "settings", Title: "设置", Icon: "settings", Order: 50, Group: "系统", Enabled: true},
	}

	got := Default().Pages()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("default catalog = %+v, want %+v", got, want)
	}
}

func TestDefaultCatalogHasDeterministicSidebarOrder(t *testing.T) {
	want := []string{
		"dashboard", "monitor", "site", "appstore", "database",
		"docker", "file", "logs", "cron", "terminal", "security",
		"system", "ai", "settings",
	}
	for run := 0; run < 3; run++ {
		pages := Default().Pages()
		if len(pages) != len(want) {
			t.Fatalf("run %d: %d pages, want %d", run, len(pages), len(want))
		}
		for i, key := range want {
			if pages[i].Key != key {
				t.Fatalf("run %d: page %d = %q, want %q", run, i, pages[i].Key, key)
			}
		}
	}
}

func TestNewKeepsTheGivenSidebarOrder(t *testing.T) {
	c, err := New([]Page{page("second"), page("first")})
	if err != nil {
		t.Fatal(err)
	}
	pages := c.Pages()
	if pages[0].Key != "second" || pages[1].Key != "first" {
		t.Fatalf("order = %q, %q; declaration order is the contract", pages[0].Key, pages[1].Key)
	}
}

func TestPagesReturnsACopy(t *testing.T) {
	first := Default().Pages()
	first[0] = page("mutated")
	first[1].Key = "mutated"

	second := Default().Pages()
	if second[0].Key != "dashboard" || second[1].Key != "monitor" {
		t.Fatalf("catalog was mutated through Pages(): %+v", second[:2])
	}
}

func TestLookupAndLen(t *testing.T) {
	c := Default()
	if c.Len() != 14 {
		t.Fatalf("len = %d, want 14", c.Len())
	}
	p, ok := c.Lookup("database")
	if !ok || p.Path != "/database" || p.Component != "database" {
		t.Fatalf("Lookup(database) = %+v, %v", p, ok)
	}
	if _, ok := c.Lookup("missing"); ok {
		t.Fatal("unknown key must not resolve")
	}
}

func TestNewRejectsDuplicates(t *testing.T) {
	dupKey := []Page{page("site"), page("site")}
	if _, err := New(dupKey); err == nil {
		t.Fatal("duplicate key must be rejected")
	}

	dupPath := []Page{page("site"), page("sites")}
	dupPath[1].Path = dupPath[0].Path
	if _, err := New(dupPath); err == nil {
		t.Fatal("duplicate path must be rejected")
	}
}

func TestNewRejectsUnrenderablePages(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*Page)
	}{
		{"empty key", func(p *Page) { p.Key = "" }},
		{"key with slash", func(p *Page) { p.Key = "a/b" }},
		{"key with dot", func(p *Page) { p.Key = "a.b" }},
		{"empty path", func(p *Page) { p.Path = "" }},
		{"relative path", func(p *Page) { p.Path = "site" }},
		{"trailing slash", func(p *Page) { p.Path = "/site/" }},
		{"empty component", func(p *Page) { p.Component = "" }},
		{"empty title", func(p *Page) { p.Title = "" }},
		{"empty icon", func(p *Page) { p.Icon = "" }},
		{"non-positive order", func(p *Page) { p.Order = 0 }},
		{"empty group", func(p *Page) { p.Group = "" }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := page("site")
			tc.mutate(&p)
			if _, err := New([]Page{p}); err == nil {
				t.Fatalf("page %+v must be rejected", p)
			}
		})
	}
}

func TestNewAcceptsEmptyCatalog(t *testing.T) {
	c, err := New(nil)
	if err != nil {
		t.Fatalf("empty catalog: %v", err)
	}
	if c.Len() != 0 || c.Pages() != nil {
		t.Fatalf("empty catalog = len %d pages %v", c.Len(), c.Pages())
	}
	var nilCatalog *Catalog
	if nilCatalog.Len() != 0 || nilCatalog.Pages() != nil {
		t.Fatal("nil catalog must read as empty")
	}
}
