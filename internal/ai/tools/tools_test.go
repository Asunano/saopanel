package tools

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"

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

// fixture is the three cases the acceptance list names, plus one healthy
// module that declares roots so the "high risk without roots" rule has a
// counter-example to compare against.
func fixture(t *testing.T) *registry.Registry {
	t.Helper()
	reg := registry.New()
	mods := []registry.Module{
		module{
			name:  "file",
			tools: []tool.Tool{readTool("file.read"), writeTool("file.write")},
			res:   tool.Resources{Roots: []string{"/var/www", "/data"}},
		},
		module{
			name:  "logs",
			tools: []tool.Tool{readTool("logs.query")},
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

func TestListVisibility(t *testing.T) {
	got := Names(List(fixture(t)))
	want := []string{
		"file.read",
		"file.write",
		"logs.query",
		"unrooted.read",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("List() = %v, want %v", got, want)
	}
}

// TestHighRiskWithoutRootsIsHidden is the rule that keeps an approval card
// honest: a write tool whose module declares no roots cannot say what it
// changes, so the model never sees it.
func TestHighRiskWithoutRootsIsHidden(t *testing.T) {
	list := List(fixture(t))
	if _, ok := Find(list, "unrooted.write"); ok {
		t.Fatal("write tool without declared roots must not be listed")
	}
	if _, ok := Find(list, "file.write"); !ok {
		t.Fatal("write tool with declared roots must be listed")
	}
}

// TestDisabledModuleIsHidden: 08 §6 ⑥ — turning a module off must empty its
// part of the list, not merely deny it later.
func TestDisabledModuleIsHidden(t *testing.T) {
	for _, name := range Names(List(fixture(t))) {
		if name == "off.read" {
			t.Fatal("disabled module's tool is still listed")
		}
	}
}

func TestUnhealthyModuleIsHidden(t *testing.T) {
	for _, name := range Names(List(fixture(t))) {
		if name == "sick.read" {
			t.Fatal("unhealthy module's tool is still listed")
		}
	}
}

func TestProjectionCarriesResourcesAndRisk(t *testing.T) {
	list := List(fixture(t))

	read, ok := Find(list, "file.read")
	if !ok {
		t.Fatal("file.read missing")
	}
	if !read.Resources.Readonly {
		t.Fatal("read tool must be flagged readonly")
	}
	if !reflect.DeepEqual(read.Resources.Roots, []string{"/var/www", "/data"}) {
		t.Fatalf("roots = %v", read.Resources.Roots)
	}
	if read.Risk != "read" || read.Desc != "读" {
		t.Fatalf("risk/desc = %q/%q", read.Risk, read.Desc)
	}
	if string(read.Schema) != `{"type":"object"}` {
		t.Fatalf("schema = %s", read.Schema)
	}

	write, ok := Find(list, "file.write")
	if !ok {
		t.Fatal("file.write missing")
	}
	if write.Resources.Readonly {
		t.Fatal("write tool must not be flagged readonly")
	}

	// A module that declares nothing still shows its read tools; the empty
	// list must serialise as [] and not null.
	bare, _ := Find(list, "unrooted.read")
	if bare.Resources.Roots == nil {
		t.Fatal("roots must be an empty slice so JSON is [] not null")
	}
}

// TestListIsOrderedAndStable: the list is prompt input, so two calls must
// agree (03 §3.1 prompt cache).
func TestListIsOrderedAndStable(t *testing.T) {
	reg := fixture(t)
	first, second := Names(List(reg)), Names(List(reg))
	if !reflect.DeepEqual(first, second) {
		t.Fatalf("order changed between calls: %v vs %v", first, second)
	}
}

func TestNilRegistryIsEmpty(t *testing.T) {
	if got := List(nil); got != nil {
		t.Fatalf("List(nil) = %v", got)
	}
}
