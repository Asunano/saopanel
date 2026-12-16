package invoke

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"testing"
	"time"

	"saopanel/internal/core/approval"
	"saopanel/internal/core/nodehub"
	"saopanel/internal/core/registry"
	"saopanel/pkg/tool"
)

type fakeModule struct {
	name  string
	tools []tool.Tool
}

func (f fakeModule) Name() string                      { return f.name }
func (f fakeModule) Meta() registry.Meta               { return registry.Meta{Title: f.name} }
func (f fakeModule) Depends() []string                 { return nil }
func (f fakeModule) Register(*registry.Registry) error { return nil }
func (f fakeModule) Start(context.Context) error       { return nil }
func (f fakeModule) Stop(context.Context) error        { return nil }
func (f fakeModule) Tools() []tool.Tool                { return f.tools }

type codedErr struct{ code string }

func (e codedErr) Error() string { return "denied for test" }
func (e codedErr) Code() string  { return e.code }

func newDispatcher(t *testing.T) *Dispatcher {
	t.Helper()
	reg := registry.New()
	err := reg.Register(fakeModule{name: "file", tools: []tool.Tool{
		{
			Name: "file.stat",
			Risk: tool.RiskRead,
			Call: func(context.Context, json.RawMessage) (any, error) {
				return map[string]any{"size": 42}, nil
			},
		},
		{
			Name:     "file.read",
			Risk:     tool.RiskRead,
			Validate: func(json.RawMessage) error { return errors.New("path is required") },
			Call: func(context.Context, json.RawMessage) (any, error) {
				return nil, codedErr{code: CodePermissionDenied}
			},
		},
		{
			Name: "file.write",
			Risk: tool.RiskWrite,
			Call: func(context.Context, json.RawMessage) (any, error) {
				return map[string]any{"ok": true}, nil
			},
		},
		{
			Name: "file.remove",
			Risk: tool.RiskDestructive,
			Call: func(context.Context, json.RawMessage) (any, error) {
				return map[string]any{"ok": true}, nil
			},
		},
	}})
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	if err := reg.Register(fakeModule{name: "cron", tools: []tool.Tool{{
		Name: "cron.run",
		Risk: tool.RiskWrite,
		Call: func(context.Context, json.RawMessage) (any, error) {
			return map[string]any{"ok": true}, nil
		},
	}}}); err != nil {
		t.Fatalf("register cron: %v", err)
	}
	registerRootModules(t, reg)
	return NewDispatcher(reg, nil, nil, nil)
}

func TestRoleGate(t *testing.T) {
	tests := []struct {
		name     string
		tool     string
		role     string
		apiKey   bool
		scopes   []string
		wantCode string
	}{
		{name: "viewer read", tool: "file.stat", role: "viewer"},
		// P9 root surfaces stay administrator-only through invoke.
		{name: "viewer files read", tool: "files.read", role: "viewer", wantCode: CodePermissionDenied},
		{name: "operator files read", tool: "files.read", role: "operator", wantCode: CodePermissionDenied},
		{name: "operator files extract", tool: "files.extract", role: "operator", wantCode: CodePermissionDenied},
		{name: "viewer site create", tool: "site.create", role: "viewer", wantCode: CodePermissionDenied},
		{name: "operator site create", tool: "site.create", role: "operator", wantCode: CodePermissionDenied},
		{name: "admin files read", tool: "files.read", role: "admin"},
		{name: "admin site create", tool: "site.create", role: "admin", wantCode: CodeApprovalRequired},
		{name: "viewer write", tool: "file.write", role: "viewer", wantCode: CodePermissionDenied},
		{name: "operator write", tool: "file.write", role: "operator", wantCode: CodeApprovalRequired},
		{name: "operator system-critical write", tool: "cron.run", role: "operator", wantCode: CodePermissionDenied},
		{name: "admin system-critical write", tool: "cron.run", role: "admin", wantCode: CodeApprovalRequired},
		{name: "operator destructive", tool: "file.remove", role: "operator", wantCode: CodePermissionDenied},
		{name: "admin destructive", tool: "file.remove", role: "admin", wantCode: CodeApprovalRequired},
		{name: "key admin without scope", tool: "file.remove", role: "admin", apiKey: true, wantCode: CodePermissionDenied},
		{name: "key admin with scope", tool: "file.remove", role: "admin", apiKey: true,
			scopes: []string{"destructive"}, wantCode: CodeApprovalRequired},
		{name: "unknown role", tool: "file.stat", role: "root", wantCode: CodePermissionDenied},
	}
	d := newDispatcher(t)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env, _ := d.Invoke(context.Background(), Request{
				Tool: tt.tool, Role: tt.role, APIKey: tt.apiKey, Scopes: tt.scopes,
			})
			if tt.wantCode == "" {
				if !env.OK {
					t.Fatalf("ok=false err=%+v", env.Error)
				}
				return
			}
			if env.Error == nil || env.Error.Code != tt.wantCode {
				t.Fatalf("error = %+v, want %s", env.Error, tt.wantCode)
			}
		})
	}
}

func TestInvokeSuccessEnvelope(t *testing.T) {
	env, status := newDispatcher(t).Invoke(context.Background(), Request{Tool: "file.stat", RequestID: "req-1"})
	if !env.OK || status != 200 {
		t.Fatalf("ok=%v status=%d err=%+v", env.OK, status, env.Error)
	}
	if env.Data == nil || env.Error != nil {
		t.Fatalf("unexpected envelope: %+v", env)
	}
	if env.Meta.Module != "file" || env.Meta.Tool != "file.stat" || env.Meta.RequestID != "req-1" {
		t.Fatalf("meta = %+v", env.Meta)
	}
}

func TestInvokeToolNotFound(t *testing.T) {
	env, status := newDispatcher(t).Invoke(context.Background(), Request{Tool: "nope.nope"})
	if env.OK || status != 404 || env.Error.Code != CodeToolNotFound {
		t.Fatalf("ok=%v status=%d err=%+v", env.OK, status, env.Error)
	}
	if env.Error.Msg == "" {
		t.Fatal("message must not be empty")
	}
}

func TestInvokeEmptyToolIsArgsInvalid(t *testing.T) {
	env, status := newDispatcher(t).Invoke(context.Background(), Request{Tool: "  "})
	if env.OK || status != 422 || env.Error.Code != CodeArgsInvalid {
		t.Fatalf("ok=%v status=%d err=%+v", env.OK, status, env.Error)
	}
}

func TestInvokeValidateFailure(t *testing.T) {
	env, status := newDispatcher(t).Invoke(context.Background(), Request{Tool: "file.read"})
	if env.OK || status != 422 || env.Error.Code != CodeArgsInvalid {
		t.Fatalf("ok=%v status=%d err=%+v", env.OK, status, env.Error)
	}
}

func TestInvokeMapsCodedError(t *testing.T) {
	reg := registry.New()
	_ = reg.Register(fakeModule{name: "file", tools: []tool.Tool{{
		Name: "file.remove",
		Risk: tool.RiskDestructive,
		Call: func(context.Context, json.RawMessage) (any, error) {
			return nil, codedErr{code: CodePermissionDenied}
		},
	}}})
	env, status := NewDispatcher(reg, nil, allowAll{}, nil).Invoke(context.Background(),
		Request{Tool: "file.remove", Approval: "n"})
	if env.OK || status != 403 || env.Error.Code != CodePermissionDenied {
		t.Fatalf("ok=%v status=%d err=%+v", env.OK, status, env.Error)
	}
}

// TestInvokeMapsOSPermissionError covers the real file.list failure on a
// root-owned directory: the tool returns an *fs.PathError, not a coded error.
func TestInvokeMapsOSPermissionError(t *testing.T) {
	cases := map[string]error{
		"bare":    os.ErrPermission,
		"wrapped": fmt.Errorf("list /opt/saopanel/www/text: %w", os.ErrPermission),
		"path":    &fs.PathError{Op: "open", Path: "/opt/saopanel/www/text", Err: os.ErrPermission},
	}
	for name, want := range cases {
		t.Run(name, func(t *testing.T) {
			reg := registry.New()
			_ = reg.Register(fakeModule{name: "file", tools: []tool.Tool{{
				Name: "file.list",
				Risk: tool.RiskRead,
				Call: func(context.Context, json.RawMessage) (any, error) {
					return nil, want
				},
			}}})
			env, status := NewDispatcher(reg, nil, nil, nil).Invoke(context.Background(),
				Request{Tool: "file.list"})
			if env.OK || status != 403 || env.Error.Code != CodePermissionDenied {
				t.Fatalf("ok=%v status=%d err=%+v", env.OK, status, env.Error)
			}
		})
	}
}

// codedPermErr both carries a code and unwraps to fs.ErrPermission: the typed
// code must win, otherwise policy denials would be flattened to 403.
type codedPermErr struct{}

func (codedPermErr) Error() string { return "denied by policy" }
func (codedPermErr) Code() string  { return CodeArgsInvalid }
func (codedPermErr) Unwrap() error { return os.ErrPermission }

func TestInvokeCodedErrorOutranksPermission(t *testing.T) {
	reg := registry.New()
	_ = reg.Register(fakeModule{name: "file", tools: []tool.Tool{{
		Name: "file.read",
		Risk: tool.RiskRead,
		Call: func(context.Context, json.RawMessage) (any, error) {
			return nil, codedPermErr{}
		},
	}}})
	env, status := NewDispatcher(reg, nil, nil, nil).Invoke(context.Background(),
		Request{Tool: "file.read"})
	if env.OK || status != 422 || env.Error.Code != CodeArgsInvalid {
		t.Fatalf("ok=%v status=%d err=%+v", env.OK, status, env.Error)
	}
}

// TestInvokeMapsTimeout keeps the deadline branch covered next to the new
// permission branch.
func TestInvokeMapsTimeout(t *testing.T) {
	reg := registry.New()
	_ = reg.Register(fakeModule{name: "file", tools: []tool.Tool{{
		Name:    "file.slow",
		Risk:    tool.RiskRead,
		Timeout: 50 * time.Millisecond,
		Call: func(ctx context.Context, _ json.RawMessage) (any, error) {
			<-ctx.Done()
			return nil, ctx.Err()
		},
	}}})
	env, status := NewDispatcher(reg, nil, nil, nil).Invoke(context.Background(),
		Request{Tool: "file.slow"})
	if env.OK || status != 504 || env.Error.Code != CodeTimeout {
		t.Fatalf("ok=%v status=%d err=%+v", env.OK, status, env.Error)
	}
}

// allowAll stands in for an approved, unconsumed nonce.
type allowAll struct{ err error }

func (a allowAll) Consume(context.Context, string, string, string) (approval.Approval, error) {
	if a.err != nil {
		return approval.Approval{}, a.err
	}
	return approval.Approval{ID: "a-test", Status: approval.Used}, nil
}

func TestInvokeGatesWriteTools(t *testing.T) {
	reg := registry.New()
	called := false
	_ = reg.Register(fakeModule{name: "file", tools: []tool.Tool{{
		Name: "file.write",
		Risk: tool.RiskWrite,
		Call: func(context.Context, json.RawMessage) (any, error) { called = true; return "ok", nil },
	}}})

	env, status := NewDispatcher(reg, nil, nil, nil).Invoke(context.Background(), Request{Tool: "file.write"})
	if env.OK || status != 403 || env.Error.Code != CodeApprovalRequired || called {
		t.Fatalf("unapproved: ok=%v status=%d err=%+v called=%v", env.OK, status, env.Error, called)
	}

	expired := allowAll{err: &approval.Error{ErrCode: approval.CodeExpired, Msg: "approval expired"}}
	env, status = NewDispatcher(reg, nil, expired, nil).Invoke(context.Background(),
		Request{Tool: "file.write", Approval: "old"})
	if env.OK || status != 409 || env.Error.Code != CodeApprovalExpired || called {
		t.Fatalf("expired: ok=%v status=%d err=%+v", env.OK, status, env.Error)
	}

	env, status = NewDispatcher(reg, nil, allowAll{}, nil).Invoke(context.Background(),
		Request{Tool: "file.write", Approval: "good"})
	if !env.OK || status != 200 || !called {
		t.Fatalf("approved: ok=%v status=%d err=%+v", env.OK, status, env.Error)
	}
}

func TestInvokeUsesContextPrincipal(t *testing.T) {
	d := newDispatcher(t)
	d.appr = allowAll{}
	viewer := approval.WithPrincipal(context.Background(), approval.Principal{
		Actor: "key:viewer", Role: "viewer", APIKey: true,
	})
	env, status := d.Invoke(viewer, Request{Tool: "file.write"})
	if env.OK || status != 403 || env.Error.Code != CodePermissionDenied {
		t.Fatalf("viewer context: ok=%v status=%d err=%+v", env.OK, status, env.Error)
	}

	// An admin key without the destructive scope must be tightened by the
	// context principal even when the Request carries no key fields.
	unscoped := approval.WithPrincipal(context.Background(), approval.Principal{
		Actor: "key:admin", Role: "admin", APIKey: true,
	})
	env, status = d.Invoke(unscoped, Request{Tool: "file.remove"})
	if env.OK || status != 403 || env.Error.Code != CodePermissionDenied {
		t.Fatalf("unscoped key context: ok=%v status=%d err=%+v", env.OK, status, env.Error)
	}
}

func TestStatusForMatchesDocTable(t *testing.T) {
	cases := map[string]int{
		"":                   200,
		CodeUnauthenticated:  401,
		CodePermissionDenied: 403,
		CodeToolNotFound:     404,
		CodeNodeNotFound:     404,
		CodeArgsInvalid:      422,
		CodeApprovalRequired: 403,
		CodeApprovalExpired:  409,
		CodeAppNotCompatible: 409,
		CodeJobConflict:      409,
		CodeNodeRequired:     409,
		CodeNodeOffline:      503,
		CodeTimeout:          504,
		CodeRateLimited:      429,
		CodeInternal:         500,
	}
	for code, want := range cases {
		if got := StatusFor(code); got != want {
			t.Fatalf("StatusFor(%q) = %d, want %d", code, got, want)
		}
	}
}

// TestNodeRequiredFromLinkError: the hub answers node_required when a tool has
// no explicit node and the panel has no home. LinkError exposes it through
// interface{ Code() string }, so invoke must surface that code — and its 409 —
// instead of falling through to the default 500. node_offline keeps its 503.
func TestNodeRequiredFromLinkError(t *testing.T) {
	if nodehub.CodeNodeRequired != CodeNodeRequired {
		t.Fatalf("nodehub code = %q, invoke code = %q", nodehub.CodeNodeRequired, CodeNodeRequired)
	}
	reg := registry.New()
	err := reg.Register(fakeModule{name: "docker", tools: []tool.Tool{
		{
			Name: "docker.list", Risk: tool.RiskRead,
			Call: func(context.Context, json.RawMessage) (any, error) {
				return nil, &nodehub.LinkError{CodeName: nodehub.CodeNodeRequired,
					Msg: "no node was selected and no home node is set"}
			},
		},
		{
			Name: "docker.ps", Risk: tool.RiskRead,
			Call: func(context.Context, json.RawMessage) (any, error) {
				return nil, &nodehub.LinkError{CodeName: nodehub.CodeNodeOffline,
					Msg: "home node node-1 is offline"}
			},
		},
	}})
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	d := NewDispatcher(reg, nil, nil, nil)

	env, status := d.Invoke(context.Background(), Request{Tool: "docker.list", Role: "admin"})
	if env.OK || status != 409 || env.Error == nil || env.Error.Code != CodeNodeRequired {
		t.Fatalf("node_required: ok=%v status=%d err=%+v", env.OK, status, env.Error)
	}
	env, status = d.Invoke(context.Background(), Request{Tool: "docker.ps", Role: "admin"})
	if env.OK || status != 503 || env.Error == nil || env.Error.Code != CodeNodeOffline {
		t.Fatalf("node_offline: ok=%v status=%d err=%+v", env.OK, status, env.Error)
	}
}
