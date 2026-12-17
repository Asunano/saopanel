// Package settings is the 设置 module.
//
// It owns the editable, non-secret subset of panel.yaml and the administrator
// UI behind /api/settings. Saving never hot-applies: the response says so and
// the process does not restart itself.
package settings

import (
	"context"
	"log/slog"
	"net/http"

	backuppkg "saopanel/internal/backup"
	"saopanel/internal/config"
	"saopanel/internal/core/registry"
	"saopanel/internal/update"
	"saopanel/pkg/tool"
)

// Name is the module id and HTTP mount (/api/settings).
const Name = "settings"

// Deps wires the module. The zero value is legal for `module list`; the HTTP
// handler then answers 503 instead of guessing a config path.
type Deps struct {
	ConfigPath string
	// Network resolves the request source with the same trusted-proxy rules
	// the API middleware uses. Nil means loopback-only proxy trust and no
	// source allowlist.
	Network *config.NetworkPolicy
	Logger  *slog.Logger
	// Update is the signed release-feed checker. Nil means the update API
	// answers 503 and the page explains that it is not wired.
	Update *update.Service
}

// Module implements registry.Module.
type Module struct {
	deps Deps
	// openRemoteFn overrides remote opening in tests; nil reads panel.yaml.
	openRemoteFn func() (*backuppkg.Remote, error)
}

// New builds the settings module with explicit dependencies.
func New(d Deps) *Module {
	if d.Logger == nil {
		d.Logger = slog.Default()
	}
	return &Module{deps: d}
}

func (*Module) Name() string { return Name }

// Meta drives the sidebar entry (title/icon/order/group).
func (*Module) Meta() registry.Meta {
	return registry.Meta{Title: "设置", Icon: "settings", Order: 50, Group: "系统"}
}

func (*Module) Depends() []string { return nil }

// Register publishes the panel-operations tools under the panel namespace.
// Configuration editing, update.apply and restore stay human-only.
func (m *Module) Register(r *registry.Registry) error {
	return r.RegisterToolProvider("panel", m.panelTools()...)
}

func (m *Module) Start(ctx context.Context) error {
	if m.deps.Update != nil {
		m.deps.Update.Start(ctx)
	}
	return nil
}

func (*Module) Stop(context.Context) error { return nil }

// Routes declares the page. RouteBuiltin means a Vue component ships with the
// panel.
func (*Module) Routes() []registry.Route {
	return []registry.Route{{Path: "/settings", Title: "设置", Kind: registry.RouteBuiltin, Component: "settings"}}
}

// Tools is empty: the panel.* tools are registered through RegisterToolProvider.
// Panel configuration is a human-only surface and must not be available to the
// AI even through an approval.
func (*Module) Tools() []tool.Tool { return nil }

// Resources declares nothing: the module only edits panel-owned YAML.
func (*Module) Resources() tool.Resources { return tool.Resources{} }

// HTTP serves the panel settings endpoints under /api/settings/.
func (m *Module) HTTP() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /panel", m.handleGet)
	mux.HandleFunc("PUT /panel", m.handlePut)
	mux.HandleFunc("GET /mirror", m.handleMirrorGet)
	mux.HandleFunc("PUT /mirror", m.handleMirrorPut)
	mux.HandleFunc("GET /update", m.handleUpdateGet)
	mux.HandleFunc("PUT /update", m.handleUpdatePut)
	mux.HandleFunc("POST /update/check", m.handleUpdateCheck)
	mux.HandleFunc("POST /update/apply", m.handleUpdateApply)
	mux.HandleFunc("GET /backup/remote", m.handleRemoteBackupGet)
	mux.HandleFunc("PUT /backup/remote", m.handleRemoteBackupPut)
	mux.HandleFunc("POST /backup/remote/test", m.handleRemoteBackupTest)
	mux.HandleFunc("GET /backup/remote/objects", m.handleRemoteObjects)
	return mux
}
