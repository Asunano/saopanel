package registry

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"testing"

	"saopanel/internal/panelnav"
	"saopanel/pkg/tool"
)

type fakeModule struct {
	name  string
	tools []tool.Tool
	perms []string
	mcp   http.Handler
}

func (f fakeModule) Name() string                { return f.name }
func (f fakeModule) Meta() Meta                  { return Meta{Title: f.name} }
func (f fakeModule) Depends() []string           { return nil }
func (f fakeModule) Register(*Registry) error    { return nil }
func (f fakeModule) Start(context.Context) error { return nil }
func (f fakeModule) Stop(context.Context) error  { return nil }
func (f fakeModule) Tools() []tool.Tool          { return f.tools }
func (f fakeModule) Perms() []string             { return f.perms }
func (f fakeModule) MCP() http.Handler           { return f.mcp }

func readTool(name string) tool.Tool {
	return tool.Tool{
		Name: name,
		Risk: tool.RiskRead,
		Call: func(context.Context, json.RawMessage) (any, error) { return nil, nil },
	}
}

func TestRegisterKeepsOrderAndRejectsDuplicates(t *testing.T) {
	r := New()
	if err := r.Register(fakeModule{name: "dashboard"}); err != nil {
		t.Fatalf("register dashboard: %v", err)
	}
	if err := r.Register(fakeModule{name: "system"}); err != nil {
		t.Fatalf("register system: %v", err)
	}

	got, want := r.Names(), []string{"dashboard", "system"}
	if len(got) != len(want) {
		t.Fatalf("names = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("names = %v, want %v", got, want)
		}
	}

	if err := r.Register(fakeModule{name: "dashboard"}); err == nil {
		t.Fatal("duplicate registration must fail")
	}
	if r.Len() != 2 {
		t.Fatalf("len = %d, want 2", r.Len())
	}
}

func TestMCPHandlerFollowsModuleState(t *testing.T) {
	h := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})
	r := New()
	if err := r.Register(fakeModule{name: "ai", mcp: h}); err != nil {
		t.Fatal(err)
	}
	if r.MCPHandler() == nil {
		t.Fatal("MCP handler not aggregated")
	}
	r.DisableRuntime("ai")
	if r.MCPHandler() != nil {
		t.Fatal("disabled module must not expose MCP")
	}
	r.EnableRuntime("ai")
	if r.MCPHandler() == nil {
		t.Fatal("re-enabled module lost MCP")
	}
}

func TestRegisterRejectsBadNames(t *testing.T) {
	cases := []string{"", "a/b", "a.b", "a b"}
	for _, name := range cases {
		if err := New().Register(fakeModule{name: name}); err == nil {
			t.Fatalf("name %q must be rejected", name)
		}
	}
}

func TestToolsMustBeNamespaced(t *testing.T) {
	r := New()
	err := r.Register(fakeModule{name: "system", tools: []tool.Tool{readTool("host.info")}})
	if err == nil {
		t.Fatal("tool outside module namespace must be rejected")
	}

	r = New()
	if err := r.Register(fakeModule{name: "system", tools: []tool.Tool{readTool("system.")}}); err == nil {
		t.Fatal("tool with empty verb must be rejected")
	}

	if err := r.Register(fakeModule{name: "system", tools: []tool.Tool{readTool("system.info")}}); err != nil {
		t.Fatalf("valid tool: %v", err)
	}
	if mod, _, ok := r.FindTool("system.info"); !ok || mod != "system" {
		t.Fatalf("FindTool = %q, %v", mod, ok)
	}
}

func TestToolNeedsImplementation(t *testing.T) {
	if err := New().Register(fakeModule{name: "logs", tools: []tool.Tool{{Name: "logs.tail"}}}); err == nil {
		t.Fatal("tool without Build/Call must be rejected")
	}
}

func TestPermsMustBeNamespaced(t *testing.T) {
	if err := New().Register(fakeModule{name: "site", perms: []string{"other:read"}}); err == nil {
		t.Fatal("perm outside module namespace must be rejected")
	}
}

func TestMenusComeFromCatalogNotModuleMeta(t *testing.T) {
	r := New()
	if err := r.Register(fakeModule{name: "monitor"}); err != nil {
		t.Fatal(err)
	}
	// Registering a module does not add a page: the static catalog owns the
	// roster, so the menu stays complete even when only one module is wired.
	menus := r.Menus()
	if len(menus) != len(panelnav.Default().Pages()) {
		t.Fatalf("menus = %d, want %d catalog pages", len(menus), len(panelnav.Default().Pages()))
	}
	menu, ok := findMenu(menus, "monitor")
	if !ok {
		t.Fatal("monitor page is missing from the catalog menu")
	}
	// fakeModule.Meta reports Title "monitor"; the catalog title must win.
	if menu.Path != "/monitor" || menu.Component != "monitor" || menu.Title != "监控" {
		t.Fatalf("monitor menu = %+v, want catalog fields", menu)
	}
}

func TestPageSurvivesItsModule(t *testing.T) {
	r := New() // no modules registered at all
	menu, ok := findMenu(r.Menus(), "site")
	if !ok {
		t.Fatal("site page disappeared with its module")
	}
	if menu.Path != "/site" || menu.Component != "site" || !menu.Enabled {
		t.Fatalf("orphan site menu = %+v, want enabled catalog page", menu)
	}
}

func TestCatalogFieldsAndModuleStateProjectMenu(t *testing.T) {
	nav, err := panelnav.New([]panelnav.Page{{
		Key: "fake", Path: "/fake-page", Component: "fakeview", Title: "假页",
		Icon: "box", Order: 7, Group: "测试", Enabled: true,
	}})
	if err != nil {
		t.Fatal(err)
	}
	r := NewWithNav(nav)
	if err := r.Register(fakeModule{name: "fake"}); err != nil {
		t.Fatal(err)
	}
	menu, ok := findMenu(r.AllMenus(), "fake")
	if !ok {
		t.Fatal("catalog page not projected")
	}
	if menu.Title != "假页" || menu.Path != "/fake-page" || menu.Component != "fakeview" ||
		menu.Icon != "box" || menu.Order != 7 || menu.Group != "测试" {
		t.Fatalf("menu = %+v, want the catalog page fields", menu)
	}

	if err := r.Disable("fake"); err != nil {
		t.Fatal(err)
	}
	menu, _ = findMenu(r.AllMenus(), "fake")
	if menu.Enabled {
		t.Fatal("a page whose module is disabled must be reported off")
	}
	if _, listed := findMenu(r.Menus(), "fake"); listed {
		t.Fatal("a disabled page must leave the sidebar")
	}

	r.EnableRuntime("fake")
	r.DisableRuntime("fake")
	menu, _ = findMenu(r.AllMenus(), "fake")
	if menu.Enabled || menu.Health != "unhealthy" {
		t.Fatalf("circuit-broken page = %+v, want disabled and unhealthy", menu)
	}
}

func TestNilCatalogHasNoPages(t *testing.T) {
	r := NewWithNav(nil)
	if err := r.Register(fakeModule{name: "dashboard"}); err != nil {
		t.Fatal(err)
	}
	if menus := r.AllMenus(); len(menus) != 0 {
		t.Fatalf("menus = %+v, want none", menus)
	}
}

func TestDisableHidesMenuAndUnknownIsAnError(t *testing.T) {
	r := New()
	for _, m := range []Module{fakeModule{name: "dashboard"}, fakeModule{name: "site"}, fakeModule{name: "docker"}} {
		if err := r.Register(m); err != nil {
			t.Fatal(err)
		}
	}

	if err := r.Disable("site"); err != nil {
		t.Fatal(err)
	}
	menus := r.Menus()
	if len(menus) != len(panelnav.Default().Pages())-1 {
		t.Fatalf("menus = %d, want all catalog pages except site", len(menus))
	}
	for _, m := range menus {
		if m.Name == "site" {
			t.Fatal("disabled module still in the menu")
		}
	}
	if !r.IsDisabled("site") || r.EnabledLen() != 2 || r.Len() != 3 {
		t.Fatalf("disabled=%v enabled=%d total=%d", r.IsDisabled("site"), r.EnabledLen(), r.Len())
	}
	if err := r.Disable("typo"); err == nil {
		t.Fatal("unknown module name must fail startup")
	}
}

func findMenu(menus []Menu, name string) (Menu, bool) {
	for _, m := range menus {
		if m.Name == name {
			return m, true
		}
	}
	return Menu{}, false
}

// resModule adds a resource declaration to fakeModule.
type resModule struct {
	fakeModule
	res tool.Resources
}

func (m resModule) Resources() tool.Resources { return m.res }

// TestProviderResourcesAreReadBack: a provider that owns path-taking tools
// must be able to declare where those paths may live; Resources is how invoke
// reads the declaration back.
func TestProviderResourcesAreReadBack(t *testing.T) {
	r := New()
	if err := r.RegisterToolProviderWithResources("files",
		tool.Resources{Roots: []string{"$managed"}}, readTool("files.read")); err != nil {
		t.Fatalf("register provider: %v", err)
	}
	if got := r.Resources("files").Roots; !reflect.DeepEqual(got, []string{"$managed"}) {
		t.Fatalf("provider roots = %v, want [$managed]", got)
	}
	// The compatibility wrapper publishes tools with no declaration.
	if err := r.RegisterToolProvider("host", readTool("host.info")); err != nil {
		t.Fatalf("register legacy provider: %v", err)
	}
	if got := r.Resources("host"); !got.Empty() {
		t.Fatalf("legacy provider resources = %+v, want the zero value", got)
	}
	if got := r.Resources("unknown"); !got.Empty() {
		t.Fatalf("unknown name resources = %+v, want the zero value", got)
	}
}

// TestModuleResourcesWin: a module and a provider may share a namespace; the
// module is the owner the projection names, so its declaration is the answer.
func TestModuleResourcesWin(t *testing.T) {
	r := New()
	if err := r.RegisterToolProviderWithResources("files",
		tool.Resources{Roots: []string{"$managed"}}, readTool("files.read")); err != nil {
		t.Fatalf("register provider: %v", err)
	}
	mod := resModule{
		fakeModule: fakeModule{name: "files", tools: []tool.Tool{readTool("files.list")}},
		res:        tool.Resources{Roots: []string{"/srv/module-only"}},
	}
	if err := r.Register(mod); err != nil {
		t.Fatalf("register module: %v", err)
	}
	if got := r.Resources("files").Roots; !reflect.DeepEqual(got, []string{"/srv/module-only"}) {
		t.Fatalf("roots = %v, want the module declaration", got)
	}
}
