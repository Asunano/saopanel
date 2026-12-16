package invoke

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"saopanel/internal/core/registry"
	"saopanel/pkg/tool"
)

// rooted is a module that declares one ring, the way file does with $managed.
type rooted struct {
	name   string
	res    tool.Resources
	run    bool
	two    bool // add a rename-shaped tool with two path arguments
	nested bool // add a batch tool with a nested items[].path argument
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
	if m.nested {
		out = append(out, tool.Tool{Name: "mod.nested", Risk: tool.RiskRead,
			PathParams: []string{"items[].path"}, Validate: noValidate, Call: call})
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
		if want := path + " is outside mod's declared roots (allowed: /var/www)"; env.Error.Msg != want {
			t.Fatalf("%s (%s): msg = %q, want %q", path, why, env.Error.Msg, want)
		}
		if mod.run {
			t.Fatalf("%s (%s): the tool ran anyway", path, why)
		}
	}
}

// TestOutsideRootsMessageListsAllowedRootsBounded: the refusal names allowed
// roots, lists at most six before an ellipsis, and stays within 400 bytes.
func TestOutsideRootsMessageListsAllowedRootsBounded(t *testing.T) {
	roots := []string{"/var/www", "/var/www", "/srv/a", "/srv/b", "/srv/c",
		"/srv/d", "/srv/e", "/srv/f"}
	exp := expander{roots: map[string][]string{"$managed": roots}}
	mod := &rooted{name: "mod", res: tool.Resources{Roots: []string{"$managed"}}}
	env, _ := call(t, rootedDispatcher(t, mod, exp), "mod.read", `{"path":"/tmp/x"}`)
	if env.Error == nil || env.Error.Code != CodeOutsideToolRoots {
		t.Fatalf("err = %+v", env.Error)
	}
	msg := env.Error.Msg
	if !strings.HasPrefix(msg, "/tmp/x is outside mod's declared roots (allowed: ") ||
		!strings.Contains(msg, "/srv/e") || !strings.Contains(msg, "…") ||
		strings.Contains(msg, "/srv/f") {
		t.Fatalf("root list is not capped at six: %q", msg)
	}
	if len(msg) > 400 {
		t.Fatalf("message is %d bytes, over 400: %q", len(msg), msg)
	}

	long := make([]string, 0, 10)
	for i := 0; i < 10; i++ {
		long = append(long, "/"+strings.Repeat("long-root-", 20)+string(rune('a'+i)))
	}
	longExp := expander{roots: map[string][]string{"$managed": long}}
	path := "/" + strings.Repeat("very-long-path-", 40)
	env, _ = call(t, rootedDispatcher(t, mod, longExp), "mod.read", `{"path":"`+path+`"}`)
	if env.Error == nil || env.Error.Code != CodeOutsideToolRoots {
		t.Fatalf("long err = %+v", env.Error)
	}
	if len(env.Error.Msg) > 400 {
		t.Fatalf("long message is %d bytes, over 400", len(env.Error.Msg))
	}
}

// TestOutsideRootsMessageForAllowRoots: the per-call override uses the same
// bounded wording with the roots the caller allowed.
func TestOutsideRootsMessageForAllowRoots(t *testing.T) {
	mod := &rooted{name: "mod", res: tool.Resources{Roots: []string{"$managed"}}}
	d := rootedDispatcher(t, mod, managed())
	env, _ := d.Invoke(context.Background(), Request{
		Tool: "mod.read", Args: json.RawMessage(`{"path":"/etc/x"}`),
		AllowRoots: []string{"/srv/allowed", "/srv/other"},
	})
	if env.OK || env.Error.Code != CodeOutsideToolRoots ||
		!strings.Contains(env.Error.Msg, "(allowed: /srv/allowed, /srv/other)") ||
		len(env.Error.Msg) > 400 {
		t.Fatalf("allow-roots refusal = ok=%v err=%+v", env.OK, env.Error)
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

// TestNestedArrayObjectPathParamIsChecked: a declared token such as
// items[].path checks every object's path; one outside entry refuses the batch.
func TestNestedArrayObjectPathParamIsChecked(t *testing.T) {
	mod := &rooted{name: "mod", res: tool.Resources{Roots: []string{"$managed"}}, nested: true}
	d := rootedDispatcher(t, mod, managed())
	env, status := call(t, d, "mod.nested",
		`{"items":[{"path":"/var/www/a"},{"name":"no-path"},{"path":"/etc/x"}]}`)
	if env.OK || status != 403 || env.Error.Code != CodeOutsideToolRoots || mod.run {
		t.Fatalf("nested outside path must be denied: ok=%v status=%d err=%+v",
			env.OK, status, env.Error)
	}
	env, status = call(t, d, "mod.nested",
		`{"items":[{"path":"/var/www/a"},{"name":"no-path"},{"path":"/var/www/b"}]}`)
	if !env.OK || status != 200 || !mod.run {
		t.Fatalf("nested inside paths must pass: ok=%v status=%d err=%+v", env.OK, status, env.Error)
	}
}

// TestPathArgsReadsNestedArrayObject: the exported helper keeps declaration
// order and skips empty/non-string shapes.
func TestPathArgsReadsNestedArrayObject(t *testing.T) {
	tl := tool.Tool{PathParams: []string{"items[].path", "paths", "dest"}}
	args := json.RawMessage(`{"items":[{"path":"/a"},{"path":""},{"path":3},
		{"path":"/b"}],"paths":["/c","/d"],"dest":"/e"}`)
	got := PathArgs(tl, args)
	want := []string{"/a", "/b", "/c", "/d", "/e"}
	if len(got) != len(want) {
		t.Fatalf("PathArgs = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("PathArgs = %v, want %v", got, want)
		}
	}
}
