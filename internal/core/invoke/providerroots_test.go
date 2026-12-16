package invoke

// Provider-owned tools (the AI's executable skills) are not modules. Before
// RegisterToolProviderWithResources they could not declare roots at all, so the
// path guard had nothing to check and every path argument passed. These tests
// pin the other half: a provider declaration is what checkToolRoots enforces.

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"testing"

	"saopanel/internal/core/policy"
	"saopanel/internal/core/registry"
	"saopanel/pkg/tool"
)

// providerDispatcher registers one provider with a real policy rooted at a
// temporary data directory, so $managed expands to <dir>/www and friends.
func providerDispatcher(t *testing.T, owner string, res tool.Resources,
	tools ...tool.Tool) (*Dispatcher, string) {
	t.Helper()
	dir := t.TempDir()
	reg := registry.New()
	if err := reg.RegisterToolProviderWithResources(owner, res, tools...); err != nil {
		t.Fatalf("register provider %q: %v", owner, err)
	}
	return NewDispatcher(reg, nil, nil, policy.New(policy.Options{DataDir: dir})), dir
}

// pathTool is one read tool that declares the given path argument keys.
func pathTool(name string, keys ...string) tool.Tool {
	return tool.Tool{
		Name: name, Risk: tool.RiskRead, PathParams: keys,
		Call: func(context.Context, json.RawMessage) (any, error) {
			return map[string]any{"ok": true}, nil
		},
	}
}

// TestProviderFileReadIsRooted: files.read is the AI's file door; it must not
// read outside the managed ring just because its owner is a provider.
func TestProviderFileReadIsRooted(t *testing.T) {
	d, dir := providerDispatcher(t, "files",
		tool.Resources{Roots: []string{"$managed"}}, pathTool("files.read", "path"))

	args := fmt.Sprintf(`{"path":%q}`, filepath.Join(dir, "www", "x"))
	if env, status := call(t, d, "files.read", args); !env.OK || status != 200 {
		t.Fatalf("inside $managed must pass: ok=%v status=%d err=%+v", env.OK, status, env.Error)
	}

	env, status := call(t, d, "files.read", `{"path":"/etc/shadow"}`)
	if env.OK || status != 403 || env.Error.Code != CodeOutsideToolRoots {
		t.Fatalf("outside $managed must be %s: ok=%v status=%d err=%+v",
			CodeOutsideToolRoots, env.OK, status, env.Error)
	}
}

// TestProviderArchivePathsArrayIsRooted: files.archive carries paths as an
// array; one outside entry refuses the whole call, and empty entries are not
// mistaken for the filesystem root.
func TestProviderArchivePathsArrayIsRooted(t *testing.T) {
	d, dir := providerDispatcher(t, "files",
		tool.Resources{Roots: []string{"$managed"}},
		pathTool("files.archive", "paths", "dest"))

	inside := filepath.Join(dir, "www", "a")
	dest := filepath.Join(dir, "www", "backup.tar.gz")
	outside := fmt.Sprintf(`{"paths":[%q,"/etc/passwd"],"dest":%q}`, inside, dest)
	if env, status := call(t, d, "files.archive", outside); env.OK || status != 403 ||
		env.Error.Code != CodeOutsideToolRoots {
		t.Fatalf("one outside path must refuse the archive: ok=%v status=%d err=%+v",
			env.OK, status, env.Error)
	}

	ok := fmt.Sprintf(`{"paths":["",%q],"dest":%q}`, inside, dest)
	if env, status := call(t, d, "files.archive", ok); !env.OK || status != 200 {
		t.Fatalf("inside entries must pass: ok=%v status=%d err=%+v", env.OK, status, env.Error)
	}
}

// TestProviderSiteRootIsOptionalAndRooted: site.* accepts an omitted root
// (the agent derives $www/<id>), but an explicit root is held to $managed.
func TestProviderSiteRootIsOptionalAndRooted(t *testing.T) {
	d, dir := providerDispatcher(t, "site",
		tool.Resources{Roots: []string{"$managed"}}, pathTool("site.create", "root"))

	inside := fmt.Sprintf(`{"domains":["shop.example.com"],"root":%q}`,
		filepath.Join(dir, "www", "shop"))
	if env, status := call(t, d, "site.create", inside); !env.OK || status != 200 {
		t.Fatalf("root inside $managed must pass: ok=%v status=%d err=%+v", env.OK, status, env.Error)
	}

	env, status := call(t, d, "site.create", `{"domains":["shop.example.com"],"root":"/etc"}`)
	if env.OK || status != 403 || env.Error.Code != CodeOutsideToolRoots {
		t.Fatalf("root /etc must be %s: ok=%v status=%d err=%+v",
			CodeOutsideToolRoots, env.OK, status, env.Error)
	}

	if env, status := call(t, d, "site.create", `{"domains":["shop.example.com"]}`); !env.OK || status != 200 {
		t.Fatalf("an omitted root must not be an error: ok=%v status=%d err=%+v",
			env.OK, status, env.Error)
	}
}
