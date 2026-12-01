package registry

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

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

func TestMenusDeriveFromMeta(t *testing.T) {
	r := New()
	if err := r.Register(fakeModule{name: "monitor"}); err != nil {
		t.Fatal(err)
	}
	menus := r.Menus()
	if len(menus) != 1 || menus[0].Name != "monitor" || menus[0].Path != "/monitor" {
		t.Fatalf("menus = %+v", menus)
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
	if len(menus) != 2 {
		t.Fatalf("menus = %d, want 2", len(menus))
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
