package invoke

import (
	"context"
	"encoding/json"
	"testing"

	"saopanel/internal/core/registry"
	"saopanel/pkg/tool"
)

// rooted is a module that declares one ring, the way file does with $managed.
type rooted struct {
	name string
	res  tool.Resources
	run  bool
	two  bool // add a rename-shaped tool with two path arguments
}

func (m *rooted) Name() string                      { return m.name }
func (m *rooted) Meta() registry.Meta               { return registry.Meta{Title: m.name} }
func (m *rooted) Depends() []string                 { return nil }
func (m *rooted) Register(*registry.Registry) error { return nil }
func (m *rooted) Start(context.Context) error       { return nil }
func (m *rooted) Stop(context.Context) error        { return nil }
func (m *rooted) Resources() tool.Resources         { return m.res }

// Tools declares one path-carrying tool (mod.read) and one that takes a
// pattern, which is a string but not a path (mod.query).
func (m *rooted) Tools() []tool.Tool {
	call := func(context.Context, json.RawMessage) (any, error) {
		m.run = true
		return "ok", nil
	}
	out := []tool.Tool{
		{Name: "mod.read", Risk: tool.RiskRead, PathParams: []string{"path"}, Validate: noValidate, Call: call},
		{Name: "mod.query", Risk: tool.RiskRead, Validate: noValidate, Call: call},
	}
	if m.two {
		out = append(out, tool.Tool{Name: "mod.two", Risk: tool.RiskWrite,
			PathParams: []string{"path", "dest"}, Validate: noValidate, Call: call})
	}
	return out
}

func noValidate(json.RawMessage) error { return nil }

// expander is the policy surface: one managed root, one workspace root.
type expander struct{ roots map[string][]string }

func (e expander) ExpandRoots(spec []string) ([]string, error) {
	var out []string
	for _, s := range spec {
		out = append(out, e.roots[s]...)
	}
	return out, nil
}

func rootedDispatcher(t *testing.T, mod *rooted, exp RootExpander) *Dispatcher {
	t.Helper()
	reg := registry.New()
	if err := reg.Register(mod); err != nil {
		t.Fatalf("register: %v", err)
	}
	return NewDispatcher(reg, nil, nil, exp)
}

func call(t *testing.T, d *Dispatcher, name, args string) (Envelope, int) {
	t.Helper()
	return d.Invoke(context.Background(), Request{Tool: name, Args: json.RawMessage(args)})
}

func managed() expander {
	return expander{roots: map[string][]string{"$managed": {"/var/www"}}}
}

// TestInsideDeclaredRootsPasses is the happy path: policy expands $managed to
// /var/www, the argument lives there, the call runs.
func TestInsideDeclaredRootsPasses(t *testing.T) {
	mod := &rooted{name: "mod", res: tool.Resources{Roots: []string{"$managed"}}}
	env, status := call(t, rootedDispatcher(t, mod, managed()), "mod.read", `{"path":"/var/www/demo/index.html"}`)
	if !env.OK || status != 200 || !mod.run {
		t.Fatalf("inside a declared root must run: ok=%v status=%d err=%+v", env.OK, status, env.Error)
	}
}

// TestOutsideDeclaredRootsIsDenied: a declared path outside every root never
// reaches the tool, and never reaches an approval card.
func TestOutsideDeclaredRootsIsDenied(t *testing.T) {
	mod := &rooted{name: "mod", res: tool.Resources{Roots: []string{"$managed"}}}
	cases := map[string]string{
		"/etc/shadow":              "plain outside",
		"/var/wwwx/file":           "prefix is not a parent",
		"/var/www/../etc/passwd":   "traversal",
		"/var/www/../../etc/hosts": "double traversal",
	}
	for path, why := range cases {
		env, status := call(t, rootedDispatcher(t, mod, managed()), "mod.read", `{"path":"`+path+`"}`)
		if env.OK || status != 403 || env.Error.Code != CodeOutsideToolRoots {
			t.Fatalf("%s (%s): ok=%v status=%d err=%+v", path, why, env.OK, status, env.Error)
		}
		if mod.run {
			t.Fatalf("%s (%s): the tool ran anyway", path, why)
		}
	}
}

// TestDeclaredKeyOnly: a regex that starts with "/" is not a path. logs.query
// takes pattern="/error/" and must not be refused for it.
func TestDeclaredKeyOnly(t *testing.T) {
	mod := &rooted{name: "mod", res: tool.Resources{Roots: []string{"$managed"}}}
	env, status := call(t, rootedDispatcher(t, mod, managed()), "mod.query",
		`{"source":"panel","pattern":"/error/","lines":200}`)
	if !env.OK || status != 200 {
		t.Fatalf("a non-path argument starting with / must pass: ok=%v status=%d err=%+v", env.OK, status, env.Error)
	}
}

// TestUndeclaredPathKeyIsIgnored documents the other side of the bargain: the
// check trusts the declaration, so a tool that moves a path under a new key
// must declare it. The hole is closed by the lint-style test below rather than
// by scanning everything.
func TestUndeclaredPathKeyIsIgnored(t *testing.T) {
	mod := &rooted{name: "mod", res: tool.Resources{Roots: []string{"$managed"}}}
	env, _ := call(t, rootedDispatcher(t, mod, managed()), "mod.read", `{"other":"/etc/shadow"}`)
	if !env.OK {
		t.Fatalf("only declared keys are checked: %+v", env.Error)
	}
}

// TestPathToolWithoutDeclaredRootsIsRefused: naming a path argument and
// declaring no roots leaves nothing to check against, so the call fails closed.
func TestPathToolWithoutDeclaredRootsIsRefused(t *testing.T) {
	mod := &rooted{name: "mod"}
	env, _ := call(t, rootedDispatcher(t, mod, managed()), "mod.read", `{"path":"/var/www/x"}`)
	if env.OK || env.Error.Code != CodeInternal {
		t.Fatalf("must fail closed: ok=%v err=%+v", env.OK, env.Error)
	}
}

// TestDeclarationWithoutExpanderFailsClosed: no policy means no way to prove
// the path is inside, so the call is refused rather than allowed.
func TestDeclarationWithoutExpanderFailsClosed(t *testing.T) {
	mod := &rooted{name: "mod", res: tool.Resources{Roots: []string{"$managed"}}}
	env, _ := call(t, rootedDispatcher(t, mod, nil), "mod.read", `{"path":"/var/www/x"}`)
	if env.OK || env.Error.Code != CodeInternal || mod.run {
		t.Fatalf("must fail closed: ok=%v err=%+v", env.OK, env.Error)
	}
}

// TestSecondPathParamIsChecked: rename/move/copy carry two paths; dest must be
// inside too, or a write could land outside the declared roots.
func TestSecondPathParamIsChecked(t *testing.T) {
	mod := &rooted{name: "mod", res: tool.Resources{Roots: []string{"$managed"}}}
	mod.two = true
	env, status := call(t, rootedDispatcher(t, mod, managed()), "mod.two",
		`{"path":"/var/www/a","dest":"/etc/cron.d/x"}`)
	if env.OK || status != 403 || env.Error.Code != CodeOutsideToolRoots {
		t.Fatalf("dest outside roots must be denied: ok=%v status=%d err=%+v", env.OK, status, env.Error)
	}
}
