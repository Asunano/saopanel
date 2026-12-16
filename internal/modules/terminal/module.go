// Package terminal is the administrator PTY module. The panel is only the
// door and the browser bridge: the shell itself runs on the node agent, never
// in the panel process.
package terminal

import (
	"context"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"saopanel/internal/core/registry"
	"saopanel/internal/core/rt"
	"saopanel/pkg/protocol"
	"saopanel/pkg/tool"
)

// Name is the module id and the mount prefix (/api/terminal).
const Name = "terminal"

const (
	defaultMaxPerNode = 2
	defaultIdle       = 10 * time.Minute
	defaultLifetime   = 30 * time.Minute
)

// Peer is one live PTY. *nodehub.TerminalSession satisfies it structurally;
// the module never imports nodehub, so its policy is testable with a fake.
type Peer interface {
	ID() string
	NodeID() string
	Input([]byte) error
	Resize(cols, rows uint16) error
	Close(reason string) error
	Events() <-chan protocol.TerminalEvent
	Release(n int)
	Opened() protocol.TerminalOpened
}

// Dialer opens a terminal on the freshest online node. The composition root
// adapts *nodehub.Hub to this interface.
type Dialer interface {
	TerminalNode(context.Context) (string, error)
	DialTerminal(context.Context, string) (Peer, error)
	// DialContainerTerminal opens an exec session inside one container. The
	// module only reaches it with a container the docker module authorised.
	DialContainerTerminal(context.Context, string, string) (Peer, error)
}

// ContainerPolicy is the docker module's allowlist, asked again when a
// container ticket is spent. Minting already checked the container; the socket
// asks a second time so a ticket can never outlive the decision that produced
// it, and so a module wired without a policy refuses container shells instead
// of trusting the ticket. *docker.Module implements it.
type ContainerPolicy interface {
	AuthorizeContainer(ctx context.Context, container string) error
}

// Deps configures policy. Zero values keep the production defaults.
type Deps struct {
	Logger     *slog.Logger
	Now        func() time.Time
	TicketTTL  time.Duration
	MaxPerNode int
	Idle       time.Duration
	Lifetime   time.Duration
}

// Module implements registry.Module.
type Module struct {
	deps Deps

	mu       sync.Mutex
	dialer   Dialer
	policy   ContainerPolicy
	tickets  map[string]*ticket
	active   map[string]int
	sessions map[string]*browserSession
	ctx      context.Context
}

func New(d Deps) *Module {
	if d.Logger == nil {
		d.Logger = slog.Default()
	}
	if d.Now == nil {
		d.Now = time.Now
	}
	if d.TicketTTL <= 0 {
		d.TicketTTL = defaultTicketTTL
	}
	if d.MaxPerNode <= 0 {
		d.MaxPerNode = defaultMaxPerNode
	}
	if d.Idle <= 0 {
		d.Idle = defaultIdle
	}
	if d.Lifetime <= 0 {
		d.Lifetime = defaultLifetime
	}
	return &Module{
		deps:     d,
		tickets:  make(map[string]*ticket),
		active:   make(map[string]int),
		sessions: make(map[string]*browserSession),
	}
}

func (m *Module) Name() string { return Name }

func (m *Module) Meta() registry.Meta {
	return registry.Meta{Title: "终端", Icon: "terminal", Order: 40, Group: "系统"}
}

func (m *Module) Depends() []string { return nil }

func (m *Module) Register(*registry.Registry) error { return nil }

// SetDialer is second-half wiring: the hub exists after module registration.
func (m *Module) SetDialer(d Dialer) {
	m.mu.Lock()
	m.dialer = d
	m.mu.Unlock()
}

// SetContainerPolicy is the docker module's handover: the container allowlist
// is re-checked when a container ticket is spent. Without it a container ticket
// is refused, never dialled on trust.
func (m *Module) SetContainerPolicy(p ContainerPolicy) {
	m.mu.Lock()
	m.policy = p
	m.mu.Unlock()
}

func (m *Module) containerPolicy() ContainerPolicy {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.policy
}

// containerAllowed is the socket-time half of the container allowlist. A host
// shell is always allowed; a container needs a policy and its approval.
func (m *Module) containerAllowed(ctx context.Context, container string) bool {
	if container == "" {
		return true
	}
	policy := m.containerPolicy()
	if policy == nil {
		return false
	}
	return policy.AuthorizeContainer(ctx, container) == nil
}

func (m *Module) Start(ctx context.Context) error {
	m.mu.Lock()
	m.ctx = ctx
	m.mu.Unlock()
	rt.Go("terminal.shutdown", func(context.Context) {
		<-ctx.Done()
		m.closeAll("panel_shutdown")
	})
	return nil
}

func (m *Module) Stop(context.Context) error {
	m.closeAll("module_stop")
	return nil
}

// Routes names the builtin component; ModuleView imports it.
func (m *Module) Routes() []registry.Route {
	return []registry.Route{{Path: "/terminal", Title: "终端", Kind: registry.RouteBuiltin, Component: "terminal"}}
}

// Tools stays empty: an AI tool that can type into a root shell would bypass
// the human approval model entirely.
func (m *Module) Tools() []tool.Tool { return nil }

func (m *Module) Resources() tool.Resources { return tool.Resources{} }

// HTTP serves the ticket endpoint and the browser WebSocket. The registry
// mounts it under /api/terminal.
func (m *Module) HTTP() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /sessions", m.handleCreateSession)
	mux.HandleFunc("GET /ws", m.handleWebSocket)
	return mux
}

func (m *Module) now() time.Time { return m.deps.Now() }

func (m *Module) reserve(node string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.active[node] >= m.deps.MaxPerNode {
		return false
	}
	m.active[node]++
	return true
}

func (m *Module) release(node string) {
	m.mu.Lock()
	if m.active[node] > 0 {
		m.active[node]--
	}
	if m.active[node] == 0 {
		delete(m.active, node)
	}
	m.mu.Unlock()
}

func (m *Module) addSession(s *browserSession) {
	m.mu.Lock()
	m.sessions[s.id] = s
	m.mu.Unlock()
}

func (m *Module) dropSession(id string) {
	m.mu.Lock()
	delete(m.sessions, id)
	m.mu.Unlock()
}

func (m *Module) closeAll(reason string) {
	m.mu.Lock()
	all := make([]*browserSession, 0, len(m.sessions))
	for _, s := range m.sessions {
		all = append(all, s)
	}
	m.mu.Unlock()
	for _, s := range all {
		s.finish(serverFrame{Type: "exit", Reason: reason}, reason)
	}
}

func (m *Module) getDialer() Dialer {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.dialer
}
