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
	"sync"
	"time"

	"saopanel/internal/ai/agentlink"
	"saopanel/internal/ai/attachments"
	"saopanel/internal/ai/automation"
	"saopanel/internal/ai/client"
	aidocs "saopanel/internal/ai/docs"
	aiexec "saopanel/internal/ai/exec"
	aihist "saopanel/internal/ai/history"
	ailp "saopanel/internal/ai/loop"
	"saopanel/internal/ai/mcp"
	"saopanel/internal/ai/observability"
	"saopanel/internal/ai/provider"
	"saopanel/internal/ai/skills"
	aitools "saopanel/internal/ai/tools"
	"saopanel/internal/core/nodehub"
	"saopanel/internal/core/policy"
	"saopanel/internal/core/registry"
	"saopanel/internal/core/rt"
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
	// History is the durable transcript store. It is optional so tests and a
	// panel built without the AI database layer still run; the history routes
	// answer 503 rather than panicking when it is nil.
	History *aihist.Store
	// Store is the test seam for the legacy provider routes. It is nil in
	// production, where the routes use Providers.
	Store ProviderStore
	// Channels is the test seam for the channel/model routes. Nil in
	// production: those routes use Providers, which implements ChannelStore.
	Channels ChannelStore
	Policy   *policy.Policy
	Streams  *sse.Hub
	Logger   *slog.Logger
	// Client is injectable so tests can point the module at a fake endpoint
	// without going through the database.
	Client *client.Client
	// Retry delays the single retry on timeout/unreachable.
	Retry time.Duration
	// Unavailable is set when the layer is enabled but could not be prepared
	// (a master key that cannot be opened). The panel still starts: a broken
	// assistant must not take the whole panel down with it (08 §6 ⑥), so the
	// module stays in the menu, reports unhealthy, and answers 503 here.
	Unavailable error
	// Loop is the orchestration the chat endpoint drives. A nil Loop means the
	// streaming-only behaviour from the previous package (tests use both).
	Loop Loop
	// Nodes validates an explicit node selector before a turn starts. The
	// concrete *nodehub.Hub satisfies it; nil keeps the legacy "most recent
	// node" behaviour and makes an explicit node_id a 503 instead of a guess.
	Nodes NodeLister
	// Link is the panel -> node API door for attachments and executable skills.
	// The composition root installs it after the hub and BFF exist, so a nil
	// link (tests, a panel without nodes) answers 503 rather than guessing an
	// address.
	Link agentlink.Link
	// ExecAllow is the ai.exec.allow binary whitelist for cmd.run. Empty means
	// cmd.run stays unpublished.
	ExecAllow []string
}

// NodeLister is the roster the chat endpoint needs to answer "unknown" and
// "offline" before streaming opens. Keeping it narrow avoids importing the hub
// itself into the module's wiring.
type NodeLister interface {
	List() []nodehub.NodeView
}

// Loop is the orchestration surface the module needs. internal/ai/loop
// implements it; keeping it an interface means the HTTP layer never grows a
// prompt or a tool-call branch.
type Loop interface {
	Turn(ctx context.Context, sessionID string, in ailp.TurnInput, emit ailp.Emitter) (ailp.TurnResult, error)
	Resume(ctx context.Context, approvalID, decision, scope string, emit ailp.Emitter) (ailp.TurnResult, error)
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

	docs   *aidocs.Store
	skills *skills.Store
	stats  *observability.Store
	auto   *automation.Service
	mcp    *mcp.Server
	// attach is the ai_attachments metadata index; exec runs the executable
	// skill tools. Both are nil without the AI database handle.
	attach *attachments.Store
	exec   *aiexec.Runner

	stopOnce sync.Once
	stop     chan struct{}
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
	m.initStores()
	if m.docs == nil {
		return nil
	}
	if err := r.RegisterToolProvider("docs", m.docTools()...); err != nil {
		return err
	}
	if err := r.RegisterToolProvider("plan", m.planTools()...); err != nil {
		return err
	}
	// The executable skills are real tools (P9-6). They are published under
	// their own namespaces; the skills filter decides which the model may see and
	// the loop refuses a name whose skill is off.
	if m.exec != nil {
		if err := aiexec.Register(r, m.exec.Tools()); err != nil {
			return err
		}
	}
	return nil
}

// Start launches the daily inspection scheduler and the attachment expiry sweep.
// It is a no-op when the AI database layer is not wired; the chat path itself
// still opens no resources until a turn is requested.
func (m *Module) Start(context.Context) error {
	if m.stop != nil || (m.auto == nil && m.attach == nil) {
		return nil
	}
	m.stop = make(chan struct{})
	if m.auto != nil {
		rt.Go("ai.automation", func(context.Context) { m.automationLoop() })
	}
	if m.attach != nil {
		rt.Go("ai.attachments", func(context.Context) { m.attachmentLoop() })
	}
	return nil
}

func (m *Module) Stop(context.Context) error {
	m.stopOnce.Do(func() {
		if m.stop != nil {
			close(m.stop)
			m.stop = nil
		}
	})
	return nil
}

// Routes declares the page. RouteBuiltin means a Vue component ships with the
// panel; the chat view lands with the frontend package.
func (*Module) Routes() []registry.Route {
	return []registry.Route{{Path: "/ai", Title: "AI助手", Kind: registry.RouteBuiltin, Component: "ai"}}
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
	mux.HandleFunc("POST /approve", m.handleApprove)
	// Model configuration for the settings page. Only masked rows leave here.
	mux.HandleFunc("GET /providers", m.handleProvidersList)
	mux.HandleFunc("PUT /providers", m.handleProviderSave)
	mux.HandleFunc("POST /providers/test", m.handleProviderTest)
	mux.HandleFunc("DELETE /providers/{id}", m.handleProviderDelete)
	// Channels own the credential; models hang under them.
	mux.HandleFunc("GET /channels", m.handleChannelsList)
	mux.HandleFunc("PUT /channels", m.handleChannelSave)
	mux.HandleFunc("DELETE /channels/{id}", m.handleChannelDelete)
	mux.HandleFunc("POST /channels/models", m.handleChannelModelFetch)
	mux.HandleFunc("PUT /channels/{id}/models", m.handleChannelModelsAdd)
	mux.HandleFunc("PUT /models/{id}", m.handleModelUpdate)
	mux.HandleFunc("DELETE /models/{id}", m.handleModelDelete)
	// Durable transcript routes. The loop still owns execution state; these
	// endpoints only list, reopen and remove what the browser showed.
	mux.HandleFunc("GET /conversations", m.handleConversationsList)
	mux.HandleFunc("GET /conversations/{id}", m.handleConversationGet)
	mux.HandleFunc("PUT /conversations/{id}", m.handleConversationSave)
	mux.HandleFunc("DELETE /conversations/{id}", m.handleConversationDelete)
	mux.HandleFunc("GET /docs", m.handleDocsList)
	mux.HandleFunc("POST /docs", m.handleDocsCreate)
	mux.HandleFunc("GET /docs/{id}", m.handleDocsGet)
	mux.HandleFunc("PATCH /docs/{id}", m.handleDocsPatch)
	mux.HandleFunc("DELETE /docs/{id}", m.handleDocsDelete)
	mux.HandleFunc("GET /skills", m.handleSkillsList)
	mux.HandleFunc("PUT /skills", m.handleSkillsSave)
	mux.HandleFunc("GET /stats", m.handleStats)
	mux.HandleFunc("GET /automation", m.handleAutomationGet)
	mux.HandleFunc("PUT /automation", m.handleAutomationSave)
	mux.HandleFunc("POST /automation/run", m.handleAutomationRun)
	mux.HandleFunc("POST /mcp", m.handleMCP)
	// P9-6 attachments: init/chunk/complete/delete plus the per-conversation
	// list. Chunks stream to the node; the chat body only ever carries ids.
	mux.HandleFunc("POST /attachments", m.handleAttachmentInit)
	mux.HandleFunc("PUT /attachments/{id}/chunks/{index}", m.handleAttachmentChunk)
	mux.HandleFunc("POST /attachments/{id}/complete", m.handleAttachmentComplete)
	mux.HandleFunc("DELETE /attachments/{id}", m.handleAttachmentDelete)
	mux.HandleFunc("GET /conversations/{id}/attachments", m.handleConversationAttachments)
	return mux
}

// UseLoop attaches the orchestrator. It is called once at startup, after the
// registry exists: the loop needs the registry, and the registry needs the
// module, so one of them has to be wired second.
func (m *Module) UseLoop(l Loop) {
	m.deps.Loop = l
	cfg, ok := l.(interface {
		SetToolFilter(func([]aitools.Tool) []aitools.Tool)
		SetSkillHints(func() string)
	})
	if !ok || m.skills == nil {
		return
	}
	cfg.SetToolFilter(m.toolFilter)
	cfg.SetSkillHints(m.skillHints)
}

// SetNodes wires the roster after the hub exists. The composition root builds
// modules before the hub, so this is the same second-half wiring UseLoop uses.
func (m *Module) SetNodes(n NodeLister) {
	m.deps.Nodes = n
}

// SetAgentLink installs the panel -> node door. The executable tools and the
// attachment routes share it, so a call from chat and a call from the attachment
// page authenticate, sign and route identically.
func (m *Module) SetAgentLink(l agentlink.Link) {
	m.deps.Link = l
	if m.exec != nil {
		m.exec.SetLink(l)
	}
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
