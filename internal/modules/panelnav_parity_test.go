package modules_test

// P7-1 regression narrowed by P7-3: the static panelnav catalog is the sidebar
// source, so every module that still declares Meta/Routes must match its page,
// while a deleted domain module must leave its page behind. system was deleted
// first, then file, cron and logs, and now site, appstore and database; redis
// was folded into the database page and its standalone page removed. Their
// pages still call the BFF/agent v1 API, and /api/modules must keep reporting
// all 14 pages.

import (
	"testing"

	"saopanel/internal/core/registry"
	"saopanel/internal/modules"
	"saopanel/internal/panelnav"
)

func TestPanelnavParityWithRegisteredModules(t *testing.T) {
	reg := registry.New()
	if err := modules.Register(reg, modules.Deps{}); err != nil {
		t.Fatalf("register modules: %v", err)
	}
	catalog := panelnav.Default()
	if catalog.Len() != 14 {
		t.Fatalf("catalog pages = %d, want 14", catalog.Len())
	}
	if got := len(reg.Names()); got != 7 {
		t.Fatalf("registered modules = %d, want 7 after deleting takeover, system, redis, file, cron, logs, site, appstore and database", got)
	}
	for _, name := range reg.Names() {
		assertModulePageParity(t, reg, catalog, name)
	}
}

// TestPanelnavPagesSurviveModuleDeletion pins the point of the decoupling: a
// page whose domain module was deleted stays navigable, because navigation
// comes from the catalog, not registration.
func TestPanelnavPagesSurviveModuleDeletion(t *testing.T) {
	reg := registry.New()
	if err := modules.Register(reg, modules.Deps{}); err != nil {
		t.Fatalf("register modules: %v", err)
	}
	catalog := panelnav.Default()
	menus := make(map[string]registry.Menu, catalog.Len())
	for _, m := range reg.AllMenus() {
		menus[m.Name] = m
	}
	for _, name := range []string{"system", "file", "cron", "logs", "site", "appstore", "database"} {
		if _, registered := reg.Get(name); registered {
			t.Fatalf("module %q must be deleted", name)
		}
		page, ok := catalog.Lookup(name)
		if !ok {
			t.Fatalf("deleted module %q lost its page", name)
		}
		if !page.Enabled {
			t.Fatalf("page %q = %+v, want enabled", name, page)
		}
		menu, ok := menus[name]
		if !ok {
			t.Fatalf("/api/modules lost page %q", name)
		}
		if !menu.Enabled || menu.Path != page.Path || menu.Component != page.Component {
			t.Fatalf("menu %q = %+v, page = %+v", name, menu, page)
		}
	}
}

func assertModulePageParity(t *testing.T, reg *registry.Registry, catalog *panelnav.Catalog, name string) {
	t.Helper()
	page, ok := catalog.Lookup(name)
	if !ok {
		t.Fatalf("module %q has no panelnav page", name)
	}
	mod, ok := reg.Get(name)
	if !ok {
		t.Fatalf("module %q vanished from the registry", name)
	}
	meta := mod.Meta()
	if meta.Title != page.Title || meta.Icon != page.Icon ||
		meta.Order != page.Order || meta.Group != page.Group {
		t.Fatalf("module %q Meta = %+v, page = %+v", name, meta, page)
	}
	routes, ok := mod.(registry.RoutesProvider)
	if !ok {
		t.Fatalf("module %q no longer declares routes", name)
	}
	list := routes.Routes()
	if len(list) != 1 {
		t.Fatalf("module %q routes = %+v, want one", name, list)
	}
	if list[0].Path != page.Path || list[0].Component != page.Component || list[0].Title != page.Title {
		t.Fatalf("module %q route = %+v, page = %+v", name, list[0], page)
	}
}
