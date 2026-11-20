// Package site is the 网站 module (M3 S1): a site is a row, and nginx is told
// about it through one file per site.
//
// The split is the point. The panel validates, renders and remembers; the
// agent (root) writes the file, proves it with `nginx -t`, reloads, and puts
// the old file back when either step fails. The panel has no write access to
// /etc/nginx and no business having one.
//
// S1 is static sites on port 80: no PHP, no proxy, no TLS, and no taking over
// the host's nginx. The only file this feature puts under /etc/nginx is the
// include pointer, and the agent refuses to replace one it did not write.
package site

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"sync"

	"saopanel/internal/core/registry"
	sitemodel "saopanel/internal/site"
	"saopanel/pkg/tool"
)

// Name is the module id. Tool names must be prefixed with it.
const Name = "site"

// Failure codes this module adds to the model's own.
const (
	// CodeNoStore is "this panel was built without a site table".
	CodeNoStore = "store_unavailable"
	// CodeNoAgent is "no node is connected, so nothing can reach nginx".
	CodeNoAgent = "node_offline"
)

// Store is the part of the site table this module uses.
//
// It is an interface for the same reason the app store's is: the rules worth
// testing - "apply first, persist second", "a taken domain is refused", "the
// root survives a delete" - must be testable without a database, and the first
// draft of this module had them inverted in a way only a test would catch.
type Store interface {
	Save(ctx context.Context, v sitemodel.Site) (sitemodel.Site, error)
	Get(ctx context.Context, id string) (sitemodel.Site, error)
	List(ctx context.Context) ([]sitemodel.Site, error)
	Delete(ctx context.Context, id string) error
	DomainOwner(ctx context.Context, domain, exceptID string) (string, error)
}

// Deps wires the module. Zero value is legal: `saopanel module list` never
// serves a request, so the list is empty and every write refuses instead of
// panicking.
type Deps struct {
	Store Store
	// ConfDir is where the agent keeps site files. The panel only needs it to
	// recognise its own blocks in `nginx -T`.
	ConfDir string
	// WebRoot is the tree a new root defaults to, and the one the model
	// accepts alongside /var/www.
	WebRoot string
	// LogDir is rendered into each site file; the agent creates it. Empty
	// means sitemodel.DefaultLogDir, which is also the agent's default.
	LogDir string
	// Client probes a site. Nil means a 3-second client that does not follow
	// redirects.
	Client *http.Client
	Logger *slog.Logger
}

// Caller is the panel → node door. *nodehub.Hub implements it; the interface
// exists so the module's rules are testable without a socket.
type Caller interface {
	Call(ctx context.Context, name string, args json.RawMessage) (string, json.RawMessage, error)
}

// Module implements registry.Module.
type Module struct {
	deps Deps
	mu   sync.RWMutex
	call Caller
}

// New builds the module.
func New(d Deps) *Module {
	if d.Logger == nil {
		d.Logger = slog.Default()
	}
	if d.ConfDir == "" {
		d.ConfDir = DefaultConfDir
	}
	if d.WebRoot == "" {
		d.WebRoot = sitemodel.DefaultWebRoot
	}
	if d.Client == nil {
		d.Client = probeClient()
	}
	return &Module{deps: d}
}

// DefaultConfDir matches the agent's default. The two are configured
// separately (panel.yaml vs agent.yaml) so a non-default install can point
// both at the same directory without this package guessing.
const DefaultConfDir = "/var/lib/saopanel/site-conf"

// SetAgent attaches the node link. The hub is built after the modules, so this
// is the second half of the wiring, the same way the app store gets its queue.
func (m *Module) SetAgent(c Caller) {
	m.mu.Lock()
	m.call = c
	m.mu.Unlock()
}

// caller returns the node link, or a coded error when there is none.
func (m *Module) caller() (Caller, error) {
	m.mu.RLock()
	c := m.call
	m.mu.RUnlock()
	if c == nil {
		return nil, &sitemodel.Error{CodeName: CodeNoAgent, Msg: "this panel has no node link"}
	}
	return c, nil
}

func (*Module) Name() string { return Name }

func (*Module) Meta() registry.Meta {
	return registry.Meta{Title: "网站", Icon: "globe", Order: 110, Group: "站点"}
}

// Depends keeps the declared edge to the web server module: a site without an
// nginx is a row that renders nothing.
func (*Module) Depends() []string { return []string{"web-server"} }

func (*Module) Register(*registry.Registry) error { return nil }
func (*Module) Start(context.Context) error       { return nil }
func (*Module) Stop(context.Context) error        { return nil }

func (*Module) Routes() []registry.Route {
	return []registry.Route{{Path: "/site", Title: "网站", Kind: registry.RouteBuiltin, Component: "site"}}
}

// HTTP serves the site endpoints. The registry mounts them under /api/site/.
func (m *Module) HTTP() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /sites", m.handleList)
	mux.HandleFunc("POST /sites", m.handleSave)
	mux.HandleFunc("PUT /sites/{id}", m.handleSave)
	mux.HandleFunc("DELETE /sites/{id}", m.handleDelete)
	mux.HandleFunc("POST /sites/{id}/probe", m.handleProbe)
	mux.HandleFunc("POST /sites/preview", m.handlePreview)
	return mux
}

// Resources declares nothing: the panel writes its own table and speaks to the
// agent. The root directory and /etc/nginx are the agent's, and it has its own
// allowlist.
func (*Module) Resources() tool.Resources { return tool.Resources{} }

// store is the zero-store answer: a panel built without a table refuses every
// call instead of panicking on a nil dereference.
func (m *Module) store() (Store, error) {
	if m.deps.Store == nil {
		return nil, errors.New(CodeNoStore + ": this panel has no site table")
	}
	return m.deps.Store, nil
}
