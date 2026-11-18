package invoke

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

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
	}})
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	return NewDispatcher(reg, nil)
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
	env, status := NewDispatcher(reg, nil).Invoke(context.Background(), Request{Tool: "file.remove"})
	if env.OK || status != 403 || env.Error.Code != CodePermissionDenied {
		t.Fatalf("ok=%v status=%d err=%+v", env.OK, status, env.Error)
	}
}

func TestStatusForMatchesDocTable(t *testing.T) {
	cases := map[string]int{
		"":                   200,
		CodeUnauthenticated:  401,
		CodePermissionDenied: 403,
		CodeToolNotFound:     404,
		CodeArgsInvalid:      422,
		CodeApprovalRequired: 202,
		CodeApprovalExpired:  409,
		CodeAppNotCompatible: 409,
		CodeJobConflict:      409,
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
