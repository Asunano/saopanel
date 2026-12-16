package loop

// The loop pre-checks the same root declaration invoke enforces, so a refused
// path is a readable tool result instead of an invoke envelope the model never
// sees. Provider-owned tools (the AI's file and site skills) used to declare no
// roots at all, which made this check a no-op.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"

	"saopanel/internal/core/policy"
	"saopanel/internal/core/registry"
	"saopanel/pkg/tool"
)

// rootedProviderRunner wires one provider plus a real policy over a temporary
// data directory, so $managed expands under it.
func rootedProviderRunner(t *testing.T, owner string, res tool.Resources,
	tools ...tool.Tool) (*Runner, string) {
	t.Helper()
	dir := t.TempDir()
	reg := registry.New()
	if err := reg.RegisterToolProviderWithResources(owner, res, tools...); err != nil {
		t.Fatalf("register provider %q: %v", owner, err)
	}
	return &Runner{
		reg: reg, pol: policy.New(policy.Options{DataDir: dir}),
		log: slog.New(slog.NewTextHandler(io.Discard, nil)),
	}, dir
}

// loopPathTool is one read tool that counts whether it ever ran. validate must
// refuse before the tool is reached.
func loopPathTool(name string, ran *bool, keys ...string) tool.Tool {
	return tool.Tool{
		Name: name, Risk: tool.RiskRead, PathParams: keys,
		Call: func(context.Context, json.RawMessage) (any, error) {
			*ran = true
			return nil, nil
		},
	}
}

// requireCode asserts err is a CodedError with code.
func requireCode(t *testing.T, err error, code string) {
	t.Helper()
	var ce *CodedError
	if !errors.As(err, &ce) || ce.Code != code {
		t.Fatalf("refusal = %v, want code %s", err, code)
	}
}

// TestValidateRefusesProviderPathOutsideRoots: files.read must not reach the
// tool with /etc/shadow, while a path inside $managed validates.
func TestValidateRefusesProviderPathOutsideRoots(t *testing.T) {
	var ran bool
	r, dir := rootedProviderRunner(t, "files",
		tool.Resources{Roots: []string{"$managed"}},
		loopPathTool("files.read", &ran, "path"))

	_, err := r.validate(nil, "files.read", json.RawMessage(`{"path":"/etc/shadow"}`))
	requireCode(t, err, CodeOutsideRoots)
	if msg := err.Error(); !strings.Contains(msg, "/etc/shadow is outside files's declared roots (allowed: ") ||
		!strings.Contains(msg, dir) || len(msg) > 400 {
		t.Fatalf("refusal message = %q", msg)
	}
	if ran {
		t.Fatal("the refused call reached the tool")
	}

	inside := fmt.Sprintf(`{"path":%q}`, filepath.Join(dir, "www", "x"))
	if _, err := r.validate(nil, "files.read", json.RawMessage(inside)); err != nil {
		t.Fatalf("inside $managed refused: %v", err)
	}
}

// TestValidateExpandsPathArrays: files.archive's paths argument is an array;
// every entry is checked, so one outside value refuses the call.
func TestValidateExpandsPathArrays(t *testing.T) {
	var ran bool
	r, dir := rootedProviderRunner(t, "files",
		tool.Resources{Roots: []string{"$managed"}},
		loopPathTool("files.archive", &ran, "paths", "dest"))

	inside := filepath.Join(dir, "www", "a")
	dest := filepath.Join(dir, "www", "backup.tar.gz")
	args := fmt.Sprintf(`{"paths":[%q,"/etc/passwd"],"dest":%q}`, inside, dest)
	_, err := r.validate(nil, "files.archive", json.RawMessage(args))
	requireCode(t, err, CodeOutsideRoots)
	if ran {
		t.Fatal("the refused call reached the tool")
	}

	onlyInside := fmt.Sprintf(`{"paths":["",%q],"dest":%q}`, inside, dest)
	if _, err := r.validate(nil, "files.archive", json.RawMessage(onlyInside)); err != nil {
		t.Fatalf("inside entries refused: %v", err)
	}
}

// TestValidateSiteRootIsOptionalAndRooted: site.create's root is optional (the
// agent derives $www/<id>), but an explicit root must stay inside $managed.
func TestValidateSiteRootIsOptionalAndRooted(t *testing.T) {
	var ran bool
	r, dir := rootedProviderRunner(t, "site",
		tool.Resources{Roots: []string{"$managed"}},
		loopPathTool("site.create", &ran, "root"))

	if _, err := r.validate(nil, "site.create", json.RawMessage(`{"domains":["a.example.com"]}`)); err != nil {
		t.Fatalf("an omitted root must validate: %v", err)
	}

	rooted := fmt.Sprintf(`{"domains":["a.example.com"],"root":%q}`, filepath.Join(dir, "www", "a"))
	if _, err := r.validate(nil, "site.create", json.RawMessage(rooted)); err != nil {
		t.Fatalf("root inside $managed refused: %v", err)
	}

	_, err := r.validate(nil, "site.create", json.RawMessage(`{"domains":["a.example.com"],"root":"/etc"}`))
	requireCode(t, err, CodeOutsideRoots)
	if ran {
		t.Fatal("the refused call reached the tool")
	}
}
