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
}

func (m *rooted) Name() string                      { return m.name }
func (m *rooted) Meta() registry.Meta               { return registry.Meta{Title: m.name} }
func (m *rooted) Depends() []string                 { return nil }
func (m *rooted) Register(*registry.Registry) error { return nil }
func (m *rooted) Start(context.Context) error       { return nil }
func (m *rooted) Stop(context.Context) error        { return nil }
func (m *rooted) Resources() tool.Resources         { return m.res }

func (m *rooted) Tools() []tool.Tool {
	return []tool.Tool{{
		Name: m.name + ".read", Risk: tool.RiskRead,
		Validate: func(json.RawMessage) error { return nil },
		Call: func(context.Context, json.RawMessage) (any, error) {
			m.run = true
			return "ok", nil
		},
	}}
}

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

func call(t *testing.T, d *Dispatcher, args string) (Envelope, int) {
	t.Helper()
	return d.Invoke(context.Background(), Request{Tool: "mod.read", Args: json.RawMessage(args)})
}

// TestInsideDeclaredRootsPasses is the happy path: policy expands $managed to
// /var/www, the argument lives there, the call runs.
func TestInsideDeclaredRootsPasses(t *testing.T) {
	mod := &rooted{name: "mod", res: tool.Resources{Roots: []string{"$managed"}}}
	exp := expander{roots: map[string][]string{"$managed": {"/var/www"}}}
	env, status := call(t, rootedDispatcher(t, mod, exp), `{"path":"/var/www/demo/index.html"}`)
	if !env.OK || status != 200 || !mod.run {
		t.Fatalf("inside a declared root must run: ok=%v status=%d err=%+v", env.OK, status, env.Error)
	}
}

// TestOutsideDeclaredRootsIsDenied is the acceptance item: a path outside every
// declared root never reaches the tool, and never reaches an approval card.
func TestOutsideDeclaredRootsIsDenied(t *testing.T) {
	mod := &rooted{name: "mod", res: tool.Resources{Roots: []string{"$managed"}}}
	exp := expander{roots: map[string][]string{"$managed": {"/var/www"}}}
	cases := map[string]string{
		"/etc/shadow":              "plain outside",
		"/var/wwwx/file":           "prefix is not a parent",
		"/var/www/../etc/passwd":   "traversal",
		"/var/www/../../etc/hosts": "double traversal",
	}
	for arg, why := range cases {
		env, status := call(t, rootedDispatcher(t, mod, exp), `{"path":"`+arg+`"}`)
		if env.OK || status != 403 || env.Error.Code != CodeOutsideToolRoots {
			t.Fatalf("%s (%s): ok=%v status=%d err=%+v", arg, why, env.OK, status, env.Error)
		}
		if mod.run {
			t.Fatalf("%s (%s): the tool ran anyway", arg, why)
		}
	}
}

// TestNestedPathArgumentIsChecked: the check walks the whole argument tree, so
// a path in a nested object or an array is not a way around it.
func TestNestedPathArgumentIsChecked(t *testing.T) {
	mod := &rooted{name: "mod", res: tool.Resources{Roots: []string{"$managed"}}}
	exp := expander{roots: map[string][]string{"$managed": {"/var/www"}}}
	for _, args := range []string{
		`{"opts":{"path":"/etc/shadow"}}`,
		`{"paths":["/var/www/ok","/etc/shadow"]}`,
	} {
		env, status := call(t, rootedDispatcher(t, mod, exp), args)
		if env.OK || status != 403 || env.Error.Code != CodeOutsideToolRoots {
			t.Fatalf("%s: ok=%v status=%d err=%+v", args, env.OK, status, env.Error)
		}
	}
}

// TestNoDeclarationIsNotARestriction: modules that declare nothing keep their
// M1-B behaviour; their tools are either read-only or invisible to the AI.
func TestNoDeclarationIsNotARestriction(t *testing.T) {
	mod := &rooted{name: "mod"}
	env, status := call(t, rootedDispatcher(t, mod, nil), `{"path":"/etc/hosts"}`)
	if !env.OK || status != 200 {
		t.Fatalf("undeclared module must not be restricted: ok=%v status=%d err=%+v", env.OK, status, env.Error)
	}
}

// TestDeclarationWithoutExpanderFailsClosed: no policy means no way to prove
// the path is inside, so the call is refused rather than allowed.
func TestDeclarationWithoutExpanderFailsClosed(t *testing.T) {
	mod := &rooted{name: "mod", res: tool.Resources{Roots: []string{"$managed"}}}
	env, _ := call(t, rootedDispatcher(t, mod, nil), `{"path":"/var/www/x"}`)
	if env.OK || env.Error.Code != CodeInternal || mod.run {
		t.Fatalf("must fail closed: ok=%v err=%+v", env.OK, env.Error)
	}
}

// TestNonPathArgumentsAreIgnored: source ids, modes and queries are strings but
// not paths, so a read tool over journal sources still works.
func TestNonPathArgumentsAreIgnored(t *testing.T) {
	mod := &rooted{name: "mod", res: tool.Resources{Roots: []string{"$managed"}}}
	exp := expander{roots: map[string][]string{"$managed": {"/var/www"}}}
	env, status := call(t, rootedDispatcher(t, mod, exp), `{"source":"panel","lines":200,"since":"1h"}`)
	if !env.OK || status != 200 {
		t.Fatalf("non-path args must pass: ok=%v status=%d err=%+v", env.OK, status, env.Error)
	}
}
