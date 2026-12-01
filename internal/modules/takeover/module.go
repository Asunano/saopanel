// Package takeover exposes host runtime detection and Nginx adoption.
//
// The panel is a thin HTTP surface: all privileged work happens in the node
// agent behind the fixed runtime.detect and nginx.adopt tools.
package takeover

import (
	"context"
	"net/http"
	"sync"

	"saopanel/internal/core/registry"
	"saopanel/pkg/tool"
)

// Name is the module id and HTTP mount (/api/takeover).
const Name = "takeover"

// Module implements registry.Module.
type Module struct {
	mu   sync.RWMutex
	call Caller
}

func New() *Module { return &Module{} }

func (*Module) Name() string { return Name }

func (*Module) Meta() registry.Meta {
	return registry.Meta{Title: "接管", Icon: "refresh", Order: 145, Group: "系统"}
}

// Routes declares the page. RouteBuiltin means a Vue component ships with the
// panel; the component is mounted by ModuleView.
func (*Module) Routes() []registry.Route {
	return []registry.Route{{Path: "/takeover", Title: "接管", Kind: registry.RouteBuiltin, Component: "takeover"}}
}

func (*Module) Depends() []string                 { return nil }
func (*Module) Register(*registry.Registry) error { return nil }
func (*Module) Start(context.Context) error       { return nil }
func (*Module) Stop(context.Context) error        { return nil }
func (*Module) Tools() []tool.Tool                { return nil }
func (*Module) Resources() tool.Resources         { return tool.Resources{} }

func (m *Module) HTTP() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /runtimes", m.handleRuntimes)
	mux.HandleFunc("GET /nginx", m.handleNginxStatus)
	mux.HandleFunc("POST /nginx", m.handleNginxAdopt)
	return mux
}
