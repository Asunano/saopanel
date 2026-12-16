package exec

// WS-1: the executable skills are provider-owned tools. Until the provider
// could declare resources and the tools could declare their path arguments, the
// invoke/loop guard had nothing to check, so files.read could read any file the
// agent policy allowed. These tests pin the real declarations, not a stand-in.

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"reflect"
	"testing"

	coreapproval "saopanel/internal/core/approval"
	"saopanel/internal/core/invoke"
	"saopanel/internal/core/policy"
	"saopanel/internal/core/registry"
)

type allowApprover struct{}

func (allowApprover) Consume(context.Context, string, string, string) (coreapproval.Approval, error) {
	return coreapproval.Approval{}, nil
}

// TestExecToolsDeclareTheirPathParams is the declaration table. A new path
// argument must be listed here and in the tool, otherwise the guard silently
// skips it.
func TestExecToolsDeclareTheirPathParams(t *testing.T) {
	want := map[string][]string{
		"files.list":             {"path"},
		"files.read":             {"path"},
		"files.write":            {"path"},
		"files.mkdir":            {"path"},
		"files.upload":           {"source_path", "target_path"},
		"files.extract":          {"path", "dest"},
		"files.archive":          {"paths", "dest"},
		"files.rename":           {"path", "dest"},
		"files.move":             {"path", "dest"},
		"files.copy":             {"path", "dest"},
		"files.delete":           {"path"},
		"files.trash.list":       nil,
		"files.trash.restore":    nil,
		"files.search":           {"root"},
		"files.stat":             {"path"},
		"files.properties":       {"path"},
		"files.touch":            {"path"},
		"files.chmod":            {"path"},
		"files.chown":            {"path"},
		"files.rename.batch":     {"items[].path"},
		"files.copy.batch":       {"paths", "dest"},
		"files.move.batch":       {"paths", "dest"},
		"files.delete.batch":     {"paths"},
		"files.delete.permanent": {"paths"},
		"files.trash.purge":      nil,
		"site.preview":           {"root"},
		"site.create":            {"root"},
		"site.apply":             {"root"},
	}
	ts := newToolset(t, &fakeLink{})
	for name, keys := range want {
		tl, ok := ts[name]
		if !ok {
			t.Fatalf("%s is not registered", name)
		}
		if !reflect.DeepEqual(tl.PathParams, keys) {
			t.Fatalf("%s PathParams = %v, want %v", name, tl.PathParams, keys)
		}
	}
}

// TestRegisterDeclaresProviderRoots: the file and site namespaces declare the
// managed ring through the provider registration. A namespace whose tools take
// ids rather than paths declares nothing: the approval card must not claim it
// reaches $managed.
func TestRegisterDeclaresProviderRoots(t *testing.T) {
	reg := registry.New()
	if err := Register(reg, New(Options{}).Tools()); err != nil {
		t.Fatalf("register: %v", err)
	}
	for _, owner := range []string{"site", "files"} {
		got := reg.Resources(owner).Roots
		if !reflect.DeepEqual(got, []string{policy.PlaceholderManaged}) {
			t.Fatalf("%s roots = %v, want [%s]", owner, got, policy.PlaceholderManaged)
		}
	}
	if got := reg.Resources("docker").Roots; len(got) != 0 {
		t.Fatalf("docker roots = %v, want none", got)
	}
}

// TestRealPathToolsAreGuardedBeforeTheNode drives the actual tools through the
// real dispatcher: a denied path must be refused by the guard, never sent to
// the agent, while an inside path runs.
func TestRealPathToolsAreGuardedBeforeTheNode(t *testing.T) {
	dir := t.TempDir()
	link := &fakeLink{}
	reg := registry.New()
	if err := Register(reg, New(Options{Link: link}).Tools()); err != nil {
		t.Fatalf("register: %v", err)
	}
	d := invoke.NewDispatcher(reg, nil, nil, policy.New(policy.Options{DataDir: dir}))
	run := func(name, args string) (invoke.Envelope, int) {
		t.Helper()
		return d.Invoke(context.Background(),
			invoke.Request{Tool: name, Args: json.RawMessage(args)})
	}

	inside := fmt.Sprintf(`{"path":%q}`, filepath.Join(dir, "www", "x"))
	if env, status := run("files.read", inside); !env.OK || status != 200 {
		t.Fatalf("files.read inside $managed: ok=%v status=%d err=%+v", env.OK, status, env.Error)
	}
	if env, _ := run("files.read", `{"path":"/etc/shadow"}`); env.OK ||
		env.Error.Code != invoke.CodeOutsideToolRoots {
		t.Fatalf("files.read outside $managed: ok=%v err=%+v", env.OK, env.Error)
	}
	for _, tc := range []struct{ name, args string }{
		{"files.write", `{"path":"/etc/x","content":"x"}`},
		{"files.mkdir", `{"path":"/etc/x"}`},
		{"files.rename", fmt.Sprintf(`{"path":%q,"dest":"/etc/x"}`, filepath.Join(dir, "www", "x"))},
		{"files.move", fmt.Sprintf(`{"path":%q,"dest":"/etc/x"}`, filepath.Join(dir, "www", "x"))},
		{"files.copy", fmt.Sprintf(`{"path":%q,"dest":"/etc/x"}`, filepath.Join(dir, "www", "x"))},
		{"files.delete", `{"path":"/etc/x"}`},
	} {
		if env, _ := run(tc.name, tc.args); env.OK ||
			env.Error.Code != invoke.CodeOutsideToolRoots {
			t.Fatalf("%s outside $managed: ok=%v err=%+v", tc.name, env.OK, env.Error)
		}
	}

	archive := fmt.Sprintf(`{"paths":[%q,"/etc/passwd"],"dest":%q}`,
		filepath.Join(dir, "www", "a"), filepath.Join(dir, "www", "b.tar.gz"))
	if env, _ := run("files.archive", archive); env.OK ||
		env.Error.Code != invoke.CodeOutsideToolRoots {
		t.Fatalf("files.archive with one outside path: ok=%v err=%+v", env.OK, env.Error)
	}

	if env, _ := run("site.create", `{"domains":["a.example.com"],"root":"/etc"}`); env.OK ||
		env.Error.Code != invoke.CodeOutsideToolRoots {
		t.Fatalf("site.create root /etc: ok=%v err=%+v", env.OK, env.Error)
	}
	if env, status := run("site.preview", `{"domains":["a.example.com"]}`); !env.OK || status != 200 {
		t.Fatalf("site.preview with no root: ok=%v status=%d err=%+v", env.OK, status, env.Error)
	}

	// Two calls were allowed through; no refused call reached the node.
	if len(link.calls) != 2 {
		t.Fatalf("node calls = %d, want 2", len(link.calls))
	}
}

// TestNewFileToolsAreGuardedBeforeTheNode covers the P1 path declarations:
// every new path argument is held inside $managed before the node is reached.
func TestNewFileToolsAreGuardedBeforeTheNode(t *testing.T) {
	dir := t.TempDir()
	link := &fakeLink{}
	reg := registry.New()
	if err := Register(reg, New(Options{Link: link}).Tools()); err != nil {
		t.Fatalf("register: %v", err)
	}
	d := invoke.NewDispatcher(reg, nil, nil, policy.New(policy.Options{DataDir: dir}))
	run := func(name, args string) (invoke.Envelope, int) {
		t.Helper()
		return d.Invoke(context.Background(),
			invoke.Request{Tool: name, Args: json.RawMessage(args)})
	}
	inside := filepath.Join(dir, "www", "a")
	outsideDest := filepath.Join(dir, "www", "dest")
	outside := []struct{ name, args string }{
		{"files.search", `{"root":"/etc/x","query":"a"}`},
		{"files.stat", `{"path":"/etc/x"}`},
		{"files.properties", `{"path":"/etc/x"}`},
		{"files.touch", `{"path":"/etc/x"}`},
		{"files.chmod", `{"path":"/etc/x","mode":"0644"}`},
		{"files.chown", `{"path":"/etc/x","user":"root","group":"root"}`},
		{"files.rename.batch", fmt.Sprintf(`{"items":[{"path":%q,"name":"b"},{"path":"/etc/x","name":"c"}]}`, inside)},
		{"files.copy.batch", fmt.Sprintf(`{"paths":[%q,"/etc/x"],"dest":%q}`, inside, outsideDest)},
		{"files.move.batch", fmt.Sprintf(`{"paths":[%q],"dest":"/etc/x"}`, inside)},
		{"files.delete.batch", fmt.Sprintf(`{"paths":[%q,"/etc/x"]}`, inside)},
		{"files.delete.permanent", fmt.Sprintf(`{"paths":[%q,"/etc/x"],"confirm":"DELETE"}`, inside)},
	}
	for _, tc := range outside {
		env, _ := run(tc.name, tc.args)
		if env.OK || env.Error.Code != invoke.CodeOutsideToolRoots {
			t.Fatalf("%s outside $managed: ok=%v err=%+v", tc.name, env.OK, env.Error)
		}
	}
	if len(link.calls) != 0 {
		t.Fatalf("refused calls reached the node: %+v", link.calls)
	}
}

// TestNestedBatchPathInsideRootPasses: items[].path inside $managed passes the
// guard and reaches the agent, while an outside item is refused.
func TestNestedBatchPathInsideRootPasses(t *testing.T) {
	dir := t.TempDir()
	link := &fakeLink{}
	reg := registry.New()
	if err := Register(reg, New(Options{Link: link}).Tools()); err != nil {
		t.Fatalf("register: %v", err)
	}
	d := invoke.NewDispatcher(reg, nil, allowApprover{}, policy.New(policy.Options{DataDir: dir}))
	inside := filepath.Join(dir, "www", "a")
	args := fmt.Sprintf(`{"items":[{"path":%q,"name":"b"},{"path":%q,"name":"c"}]}`,
		inside, filepath.Join(dir, "www", "other"))
	env, status := d.Invoke(context.Background(), invoke.Request{
		Tool: "files.rename.batch", Args: json.RawMessage(args)})
	if !env.OK || status != 200 || len(link.calls) != 1 {
		t.Fatalf("inside rename.batch: ok=%v status=%d calls=%d err=%+v",
			env.OK, status, len(link.calls), env.Error)
	}
	env, _ = d.Invoke(context.Background(), invoke.Request{
		Tool: "files.rename.batch", Args: json.RawMessage(
			fmt.Sprintf(`{"items":[{"path":%q,"name":"b"},{"path":"/etc/x","name":"c"}]}`, inside))})
	if env.OK || env.Error.Code != invoke.CodeOutsideToolRoots || len(link.calls) != 1 {
		t.Fatalf("outside items[].path: ok=%v calls=%d err=%+v", env.OK, len(link.calls), env.Error)
	}
}
