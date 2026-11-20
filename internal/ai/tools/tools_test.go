package tools

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"saopanel/internal/core/policy"
	"saopanel/internal/core/registry"
	"saopanel/pkg/tool"
)

// module is a registry.Module that also declares resources, which is what a
// real module does through the optional provider interface.
type module struct {
	name  string
	tools []tool.Tool
	res   tool.Resources
}

func (m module) Name() string                      { return m.name }
func (m module) Meta() registry.Meta               { return registry.Meta{Title: m.name} }
func (m module) Depends() []string                 { return nil }
func (m module) Register(*registry.Registry) error { return nil }
func (m module) Start(context.Context) error       { return nil }
func (m module) Stop(context.Context) error        { return nil }
func (m module) Tools() []tool.Tool                { return m.tools }
func (m module) Resources() tool.Resources         { return m.res }

// call is the minimum the registry demands of a tool: one of Build/Call, so a
// declaration cannot be a promise with nothing behind it.
func call(context.Context, json.RawMessage) (any, error) { return nil, nil }

func readTool(name string) tool.Tool {
	return tool.Tool{Name: name, Title: "读", Risk: tool.RiskRead,
		Schema: json.RawMessage(`{"type":"object"}`), Call: call}
}

func writeTool(name string) tool.Tool {
	return tool.Tool{Name: name, Title: "写", Risk: tool.RiskWrite, Call: call}
}

// fixture has the acceptance cases: a module that declares rings, one that
// declares nothing, one switched off and one that tripped the breaker.
func fixture(t *testing.T) *registry.Registry {
	t.Helper()
	reg := registry.New()
	mods := []registry.Module{
		module{
			name:  "file",
			tools: []tool.Tool{readTool("file.read"), writeTool("file.write")},
			res:   tool.Resources{Roots: []string{policy.PlaceholderManaged, policy.PlaceholderWorkspace}},
		},
		module{
			name:  "logs",
			tools: []tool.Tool{readTool("logs.query")},
			res:   tool.Resources{Roots: []string{policy.PlaceholderManaged}},
		},
		module{
			name:  "unrooted",
			tools: []tool.Tool{readTool("unrooted.read"), writeTool("unrooted.write")},
		},
		module{
			name:  "off",
			tools: []tool.Tool{readTool("off.read")},
		},
		module{
			name:  "sick",
			tools: []tool.Tool{readTool("sick.read")},
		},
	}
	for _, m := range mods {
		if err := reg.Register(m); err != nil {
			t.Fatalf("register %s: %v", m.Name(), err)
		}
	}
	if err := reg.Disable("off"); err != nil {
		t.Fatalf("disable off: %v", err)
	}
	reg.SetHealth("sick", "unhealthy")
	return reg
}

// testPolicy is the real allowlist: the projection must work against policy,
// not against a mock that could agree with a bug.
func testPolicy() *policy.Policy { return policy.New(policy.Options{}) }

func list(t *testing.T, reg *registry.Registry, p *policy.Policy) []Tool {
	t.Helper()
	got, err := List(reg, p)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	return got
}

func TestListVisibility(t *testing.T) {
	got := Names(list(t, fixture(t), testPolicy()))
	// unrooted.write is listed too: risk decides approval, roots only constrain path
	// arguments, and a write tool that takes no path has no roots to declare.
	want := []string{"file.read", "file.write", "logs.query", "unrooted.read", "unrooted.write"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("List() = %v, want %v", got, want)
	}
}

// TestPlaceholdersExpandToLiveRoots: the declaration names a ring, the
// projection reports where that ring currently is.
func TestPlaceholdersExpandToLiveRoots(t *testing.T) {
	p := testPolicy()
	tools := list(t, fixture(t), p)

	write, ok := Find(tools, "file.write")
	if !ok {
		t.Fatal("file.write missing")
	}
	want := append(p.Roots(policy.ZoneManaged), p.Roots(policy.ZoneWorkspace)...)
	if !reflect.DeepEqual(write.Resources.Roots, want) {
		t.Fatalf("roots = %v, want %v", write.Resources.Roots, want)
	}
	for _, r := range write.Resources.Roots {
		if r == policy.PlaceholderManaged || r == policy.PlaceholderWorkspace {
			t.Fatalf("placeholder %q reached the model unexpanded", r)
		}
	}
}

// TestRootsFollowConfig: a grant added at runtime must change the next list,
// because the model's picture of its reach is rebuilt every turn.
func TestRootsFollowConfig(t *testing.T) {
	p := testPolicy()
	before, _ := Find(list(t, fixture(t), p), "file.write")

	if err := p.AddGrant(policy.Grant{
		Path: "/opt/extra", Mode: "rw", Zone: string(policy.ZoneManaged), Source: "user",
	}); err != nil {
		t.Fatalf("AddGrant: %v", err)
	}
	after, _ := Find(list(t, fixture(t), p), "file.write")

	if len(after.Resources.Roots) != len(before.Resources.Roots)+1 {
		t.Fatalf("roots did not follow the grant: %v -> %v", before.Resources.Roots, after.Resources.Roots)
	}
	found := false
	for _, r := range after.Resources.Roots {
		if r == "/opt/extra" {
			found = true
		}
	}
	if !found {
		t.Fatalf("grant /opt/extra missing from %v", after.Resources.Roots)
	}
}

// TestUnknownPlaceholderFailsLoud: a typo in a declaration must break the list,
// not quietly make a capability disappear.
func TestUnknownPlaceholderFailsLoud(t *testing.T) {
	reg := registry.New()
	if err := reg.Register(module{
		name:  "typo",
		tools: []tool.Tool{writeTool("typo.write")},
		res:   tool.Resources{Roots: []string{"$managde"}},
	}); err != nil {
		t.Fatalf("register: %v", err)
	}
	if _, err := List(reg, testPolicy()); err == nil {
		t.Fatal("unknown placeholder must be an error")
	}
}

// TestRootsWithoutExpanderFailLoud: a declaration and no policy is a wiring
// bug, not an empty grant.
func TestRootsWithoutExpanderFailLoud(t *testing.T) {
	if _, err := List(fixture(t), nil); err == nil {
		t.Fatal("declared roots without an expander must be an error")
	}
}

// TestHighRiskWithoutRootsIsVisible: the old rule hid these, and it made whole
// modules invisible to the assistant while the panel could still click them. A
// write tool with no path is approved by risk, not gated by roots.
func TestHighRiskWithoutRootsIsVisible(t *testing.T) {
	got := Names(list(t, fixture(t), testPolicy()))
	found := false
	for _, n := range got {
		if n == "unrooted.write" {
			found = true
		}
	}
	if !found {
		t.Fatalf("List() = %v, a write tool with no roots must still be listed", got)
	}
	// It is still marked as needing approval, which is what the loop checks.
	for _, tl := range list(t, fixture(t), testPolicy()) {
		if tl.Name == "unrooted.write" && tl.Resources.Readonly {
			t.Fatal("a write tool reported itself readonly")
		}
	}
}

func TestDisabledAndUnhealthyModulesAreHidden(t *testing.T) {
	for _, name := range Names(list(t, fixture(t), testPolicy())) {
		if name == "off.read" {
			t.Fatal("disabled module's tool is still listed")
		}
		if name == "sick.read" {
			t.Fatal("unhealthy module's tool is still listed")
		}
	}
}

func TestProjectionCarriesResourcesAndRisk(t *testing.T) {
	tools := list(t, fixture(t), testPolicy())

	read, ok := Find(tools, "file.read")
	if !ok {
		t.Fatal("file.read missing")
	}
	if !read.Resources.Readonly {
		t.Fatal("read tool must be flagged readonly")
	}
	if read.Risk != "read" || read.Desc != "读" {
		t.Fatalf("risk/desc = %q/%q", read.Risk, read.Desc)
	}
	if string(read.Schema) != `{"type":"object"}` {
		t.Fatalf("schema = %s", read.Schema)
	}
	if write, _ := Find(tools, "file.write"); write.Resources.Readonly {
		t.Fatal("write tool must not be flagged readonly")
	}
	// A module that declares nothing still shows its read tools; the empty
	// list must serialise as [] and not null.
	bare, _ := Find(tools, "unrooted.read")
	if bare.Resources.Roots == nil {
		t.Fatal("roots must be an empty slice so JSON is [] not null")
	}
}

// TestLogsAreReadOnly: the log module declares where it reads and may only
// read there (08 §6 ②).
func TestLogsAreReadOnly(t *testing.T) {
	logs, ok := Find(list(t, fixture(t), testPolicy()), "logs.query")
	if !ok {
		t.Fatal("logs.query missing")
	}
	if !logs.Resources.Readonly {
		t.Fatal("logs.query must be readonly")
	}
	if len(logs.Resources.Roots) == 0 {
		t.Fatal("logs.query must declare its sources")
	}
}

func TestListIsOrderedAndStable(t *testing.T) {
	reg, p := fixture(t), testPolicy()
	first, err := List(reg, p)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	second, _ := List(reg, p)
	if !reflect.DeepEqual(Names(first), Names(second)) {
		t.Fatalf("order changed between calls: %v vs %v", Names(first), Names(second))
	}
}

func TestNilRegistryIsEmpty(t *testing.T) {
	got, err := List(nil, testPolicy())
	if got != nil || err != nil {
		t.Fatalf("List(nil) = %v, %v", got, err)
	}
}

// errExpander proves the error path carries the module name.
type errExpander struct{}

func (errExpander) ExpandRoots([]string) ([]string, error) { return nil, errors.New("boom") }

func TestExpanderErrorNamesTheModule(t *testing.T) {
	_, err := List(fixture(t), errExpander{})
	if err == nil || !strings.Contains(err.Error(), "file") {
		t.Fatalf("err = %v, want the module name", err)
	}
}
