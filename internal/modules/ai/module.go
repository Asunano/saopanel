// Package ai is the AI助手 module (M1-C: chat endpoint; the loop follows).
//
// The module owns its endpoint so that switching it off really removes it:
// registry.HTTPHandlers() skips a disabled module, so /api/ai/* answers 404 and
// the menu entry disappears — one decision, three effects (01 §2.6).
package ai

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"saopanel/internal/ai/client"
	"saopanel/internal/ai/provider"
	"saopanel/internal/core/policy"
	"saopanel/internal/core/registry"
	"saopanel/internal/core/sse"
	"saopanel/pkg/tool"
)

// Name is the module id. Tool names must be prefixed with it.
const Name = "ai"

// Deps is what the chat endpoint needs from the composition root. A nil
// Providers means the AI layer is not wired at all: the handler refuses with
// provider_not_configured instead of panicking.
type Deps struct {
	Providers *provider.Service
	Policy    *policy.Policy
	Streams   *sse.Hub
	Logger    *slog.Logger
	// Client is injectable so tests can point the module at a fake endpoint
	// without going through the database.
	Client *client.Client
	// Retry delays the single retry on timeout/unreachable.
	Retry time.Duration
}

// providerChoice is the part of a Provider a turn needs.
type providerChoice struct {
	ID      string
	BaseURL string
	Model   string
}

// Module implements registry.Module.
type Module struct {
	deps Deps
	reg  *registry.Registry
}

// New builds the module with its dependencies. The registry is captured in
// Register, which is the only hook the composition root gives a module.
func New(d Deps) *Module { return &Module{deps: d} }

func (*Module) Name() string { return Name }

// Meta drives the sidebar entry (title/icon/order/group).
func (*Module) Meta() registry.Meta {
	return registry.Meta{Title: "AI助手", Icon: "sparkles", Order: 80, Group: "智能"}
}

func (*Module) Depends() []string { return nil }

// Register keeps the registry so the chat handler can project the tool list.
// No I/O: the projection happens per request.
func (m *Module) Register(r *registry.Registry) error {
	m.reg = r
	return nil
}

// Start/Stop have nothing to do: a turn opens and closes its own resources, and
// an idle panel must not hold an HTTP client warm for a feature nobody uses.
func (*Module) Start(context.Context) error { return nil }
func (*Module) Stop(context.Context) error  { return nil }

// Routes declares the page. RouteBuiltin means a Vue component ships with the
// panel; the chat view lands with the frontend package.
func (*Module) Routes() []registry.Route {
	return []registry.Route{{Path: "/ai", Title: "AI助手", Kind: registry.RouteBuiltin}}
}

// Tools is empty: the AI does not expose ai.* tools to itself (03 §12.1).
func (*Module) Tools() []tool.Tool { return nil }

// Resources declares nothing: the assistant reads through other modules' tools,
// and an undeclared resource is unusable (01 §7.5).
func (*Module) Resources() tool.Resources { return tool.Resources{} }

// HTTP serves POST /chat, mounted at /api/ai by the registry.
func (m *Module) HTTP() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /chat", m.handleChat)
	return mux
}

func (m *Module) client() *client.Client {
	if m.deps.Client != nil {
		return m.deps.Client
	}
	return client.New()
}

func (m *Module) log() *slog.Logger {
	if m.deps.Logger != nil {
		return m.deps.Logger
	}
	return slog.Default()
}

func (m *Module) retryDelay() time.Duration {
	if m.deps.Retry > 0 {
		return m.deps.Retry
	}
	return 300 * time.Millisecond
}
