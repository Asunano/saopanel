// Package system owns the host service and process management surface.
//
// Every privileged operation runs on the node agent through a fixed tool; the
// panel only validates the request, checks the administrator role and audits
// the outcome. system.info remains the read-only build fact sheet from M0-2.
package system

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sync"

	"saopanel/internal/core/registry"
	"saopanel/pkg/protocol"
	"saopanel/pkg/tool"
)

// Name is the module id and HTTP mount (/api/system).
const Name = "system"

// Caller is the panel-to-agent door. *nodehub.Hub implements it.
type Caller interface {
	Call(ctx context.Context, name string, args json.RawMessage) (string, json.RawMessage, error)
}

// Module implements registry.Module.
type Module struct {
	reg  *registry.Registry
	mu   sync.RWMutex
	call Caller
}

// New builds the module. The caller is attached after the node hub exists.
func New() *Module { return &Module{} }

func (*Module) Name() string { return Name }

func (*Module) Meta() registry.Meta {
	return registry.Meta{Title: "系统", Icon: "cpu", Order: 20, Group: "系统"}
}

func (*Module) Depends() []string { return nil }

// Register captures the registry so system.info can report the running build.
func (m *Module) Register(r *registry.Registry) error {
	m.reg = r
	return nil
}

func (*Module) Start(context.Context) error { return nil }
func (*Module) Stop(context.Context) error  { return nil }

// Routes declares the built-in page. The page has three URL-backed tabs:
// overview, services and processes.
func (*Module) Routes() []registry.Route {
	return []registry.Route{{
		Path: "/system", Title: "系统", Kind: registry.RouteBuiltin, Component: "system",
	}}
}

// Resources declares the host surfaces this module intends to operate. Units
// are deliberately not enumerated here: systemd is dynamic, and the fixed
// agent tool enforces the protected-unit list at call time.
func (*Module) Resources() tool.Resources {
	return tool.Resources{Roots: []string{"/proc"}}
}

// HTTP serves /api/system. Every route is administrator-only.
func (m *Module) HTTP() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /services", m.handleServices)
	mux.HandleFunc("POST /services/{unit}/{action}", m.handleServiceAction)
	mux.HandleFunc("GET /processes", m.handleProcesses)
	mux.HandleFunc("DELETE /processes/{pid}", m.handleProcessKill)
	return mux
}

// SetAgent attaches the node link after the hub exists.
func (m *Module) SetAgent(c Caller) {
	m.mu.Lock()
	m.call = c
	m.mu.Unlock()
}

func (m *Module) caller() (Caller, error) {
	m.mu.RLock()
	c := m.call
	m.mu.RUnlock()
	if c == nil {
		return nil, protocol.SystemCoded(protocol.CodeSystemUnavailable, "没有可用的 agent")
	}
	return c, nil
}

func (m *Module) callTool(ctx context.Context, name string, req any) (json.RawMessage, error) {
	c, err := m.caller()
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(req)
	if err != nil {
		return nil, protocol.SystemCoded(protocol.CodeSystemRequest, "无法编码请求")
	}
	runCtx, cancel := context.WithTimeout(ctx, protocol.SystemTimeout(name))
	defer cancel()
	_, out, err := c.Call(runCtx, name, raw)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return nil, protocol.SystemCoded(protocol.CodeSystemTimeout, "系统操作超时")
		}
		return nil, err
	}
	return out, nil
}

func decodeResult[T any](raw json.RawMessage, what string) (T, error) {
	var out T
	if err := json.Unmarshal(raw, &out); err != nil {
		return out, protocol.SystemCoded(protocol.CodeSystemError, "agent 返回了无法解析的"+what)
	}
	return out, nil
}
