// Package registry is the single wiring point for panel modules.
//
// A new module needs its own package under internal/modules/<name>/, one line
// in internal/modules/registry.go (01 §2.3), and — if it is user-visible — one
// page in internal/panelnav. Registration happens at startup, before serving,
// so the registry carries no lock; it must never do I/O.
//
// The sidebar is not derived from modules: navigation comes from the static
// panelnav catalog (P7-1), so a page survives the deletion of the domain module
// that used to declare it. Modules keep their abilities, tools and permissions
// through optional provider interfaces. Module.Register is kept for imperative
// wiring a shell does not need yet.
package registry

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"saopanel/internal/panelnav"
	"saopanel/pkg/tool"
)

// Meta is the legacy module description. The sidebar is built from panelnav;
// Meta stays in the module contract but no longer decides navigation.
type Meta struct {
	Title string
	Icon  string
	Order int
	Group string
}

// RouteKind says how a page is rendered (01 §3.2).
type RouteKind string

const (
	// RouteBuiltin is a Vue component compiled into the panel.
	RouteBuiltin RouteKind = "builtin"
	// RouteYAML is a declarative ui.yaml page.
	RouteYAML RouteKind = "ui.yaml"
)

// Route is one page a module contributes.
type Route struct {
	Path  string
	Title string
	Kind  RouteKind
	// Component names the builtin view the SPA should mount (01 §3.2). An
	// empty value means the generic placeholder, so a new module is usable the
	// day it is registered without touching the frontend.
	Component string
}

// BuildInfo is injected by main so tools can report the running version
// without modules importing cmd.
type BuildInfo struct {
	Version   string
	Commit    string
	GoVersion string
	Started   time.Time
}

// Module is the contract every panel module implements (01 §2).
type Module interface {
	Name() string
	Meta() Meta
	Depends() []string
	Register(*Registry) error
	Start(context.Context) error
	Stop(context.Context) error
}

// Optional provider interfaces. A module that does not implement one simply
// contributes nothing of that kind.
type (
	RoutesProvider    interface{ Routes() []Route }
	ToolsProvider     interface{ Tools() []tool.Tool }
	PermsProvider     interface{ Perms() []string }
	ResourcesProvider interface{ Resources() tool.Resources }
	// HTTPProvider lets a module serve streaming endpoints that cannot fit
	// invoke's JSON envelope (1GB uploads, downloads). The registry only
	// stores and mounts it; api never imports a module.
	HTTPProvider interface{ HTTP() http.Handler }
	// MCPProvider exposes the module's JSON-RPC handler at the top-level
	// /mcp endpoint. The registry still owns enable/disable semantics.
	MCPProvider interface{ MCP() http.Handler }
)

// toolProvider is a non-menu namespace that publishes tools (e.g. "host", the
// node the panel is managing). It keeps the <namespace>.<verb> invariant
// without inventing a 15th sidebar module. res is the same resource declaration
// a module makes through ResourcesProvider, so a provider-owned tool with path
// arguments can be rooted (invoke's checkToolRoots).
type toolProvider struct {
	owner string
	res   tool.Resources
	tools []tool.Tool
}

// Entry is a registered module with everything it declared.
type Entry struct {
	Module    Module
	Meta      Meta
	Routes    []Route
	Tools     []tool.Tool
	Perms     []string
	Resources tool.Resources
	// HTTP is the module's streaming endpoint handler (upload/download). It is
	// mounted under /api/<module>/ and never carries business logic that could
	// have been a tool.
	HTTP http.Handler
	// MCP is the optional top-level JSON-RPC handler.
	MCP http.Handler
}

// Registry holds registered modules in declaration order.
type Registry struct {
	mods      map[string]*Entry
	order     []string
	tools     map[string]toolRef
	providers []toolProvider
	// mu guards the three mutable maps below. Registration happens before
	// serving, but the supervisor flips runtime/health while /api/modules is
	// being read, so the read path needs a lock.
	mu       sync.RWMutex
	disabled map[string]bool
	runtime  map[string]bool
	health   map[string]string
	build    BuildInfo
	// nav is the static page catalog the sidebar is projected from. It is
	// independent of r.mods on purpose: deleting a domain module must not
	// delete its page.
	nav *panelnav.Catalog
}

type toolRef struct {
	module string
	tool   tool.Tool
}

// New returns a registry whose sidebar is the shipped panelnav catalog.
func New() *Registry { return NewWithNav(panelnav.Default()) }

// NewWithNav returns an empty registry projected onto nav. A nil catalog means
// no pages at all, which is useful for tests that only exercise modules.
func NewWithNav(nav *panelnav.Catalog) *Registry {
	return &Registry{
		mods:     make(map[string]*Entry),
		tools:    make(map[string]toolRef),
		disabled: make(map[string]bool),
		runtime:  make(map[string]bool),
		health:   make(map[string]string),
		nav:      nav,
	}
}

// SetBuildInfo records the running build so tools can report it.
func (r *Registry) SetBuildInfo(b BuildInfo) { r.build = b }

// BuildInfo returns the injected build metadata.
func (r *Registry) BuildInfo() BuildInfo { return r.build }

// Register records m and everything it declares. Duplicate module names,
// malformed names and tools outside the module namespace are startup errors.
func (r *Registry) Register(m Module) error {
	name := m.Name()
	if name == "" {
		return fmt.Errorf("registry: module name is empty")
	}
	if strings.ContainsAny(name, "./ \t") {
		return fmt.Errorf("registry: invalid module name %q", name)
	}
	if _, dup := r.mods[name]; dup {
		return fmt.Errorf("registry: module %q already registered", name)
	}

	e := &Entry{Module: m, Meta: m.Meta()}

	// Module-private wiring first: it must not do I/O (red line 6), and some
	// modules capture the registry here so their Tools() can read BuildInfo.
	if err := m.Register(r); err != nil {
		return fmt.Errorf("registry: module %q register: %w", name, err)
	}

	if p, ok := m.(RoutesProvider); ok {
		e.Routes = p.Routes()
	}
	if p, ok := m.(ToolsProvider); ok {
		e.Tools = p.Tools()
	}
	if p, ok := m.(PermsProvider); ok {
		e.Perms = p.Perms()
	}
	if p, ok := m.(ResourcesProvider); ok {
		e.Resources = p.Resources()
	}
	if p, ok := m.(HTTPProvider); ok {
		e.HTTP = p.HTTP()
	}
	if p, ok := m.(MCPProvider); ok {
		e.MCP = p.MCP()
	}

	for _, t := range e.Tools {
		if err := r.checkTool(name, t); err != nil {
			return err
		}
	}
	for _, p := range e.Perms {
		if !strings.HasPrefix(p, name+":") {
			return fmt.Errorf("registry: perm %q of module %q must be named %q:<scope>", p, name, name)
		}
	}

	// Module-private wiring already ran above.
	r.mods[name] = e
	r.order = append(r.order, name)
	for _, t := range e.Tools {
		r.tools[t.Name] = toolRef{module: name, tool: t}
	}
	return nil
}

// RegisterToolProvider publishes tools owned by a namespace that has no menu
// entry (01 §2.1: tools are always <namespace>.<verb>). Validation is identical
// to module tools: namespaced, unique, and callable.
func (r *Registry) RegisterToolProvider(owner string, tools ...tool.Tool) error {
	return r.RegisterToolProviderWithResources(owner, tool.Resources{}, tools...)
}

// RegisterToolProviderWithResources is RegisterToolProvider plus the provider's
// resource declaration. A provider that owns path-taking tools must declare the
// roots those paths live in: checkToolRoots refuses a path tool whose owner
// declares none. A declaration's roots are read back through Resources.
func (r *Registry) RegisterToolProviderWithResources(owner string, res tool.Resources,
	tools ...tool.Tool) error {
	if owner == "" {
		return fmt.Errorf("registry: tool provider name is empty")
	}
	if strings.ContainsAny(owner, "./ \t") {
		return fmt.Errorf("registry: invalid tool provider %q", owner)
	}
	for _, t := range tools {
		if err := r.checkTool(owner, t); err != nil {
			return err
		}
	}
	r.providers = append(r.providers, toolProvider{owner: owner, res: res, tools: tools})
	for _, t := range tools {
		r.tools[t.Name] = toolRef{module: owner, tool: t}
	}
	return nil
}

// checkTool enforces the tool contract shared by modules and providers.
func (r *Registry) checkTool(owner string, t tool.Tool) error {
	if !strings.HasPrefix(t.Name, owner+".") || len(t.Name) == len(owner)+1 {
		return fmt.Errorf("registry: tool %q of %q must be named %q.<verb>", t.Name, owner, owner)
	}
	if _, dup := r.tools[t.Name]; dup {
		return fmt.Errorf("registry: tool %q already registered", t.Name)
	}
	if t.Call == nil && t.Build == nil {
		return fmt.Errorf("registry: tool %q has neither Build nor Call", t.Name)
	}
	return nil
}

// HTTPHandlers returns the mounted handler for every enabled module that has
// one. A disabled module's handler answers 404, matching its tools' fate.
func (r *Registry) HTTPHandlers() map[string]http.Handler {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make(map[string]http.Handler, len(r.order))
	for _, name := range r.order {
		e := r.mods[name]
		if e.HTTP == nil || r.disabled[name] || r.runtime[name] {
			continue
		}
		out[name] = e.HTTP
	}
	return out
}

// MCPHandler returns the single enabled module's MCP handler. Registration
// order decides if a future build contributes more than one; today only the
// AI module does.
func (r *Registry) MCPHandler() http.Handler {
	r.mu.RLock()
	defer r.mu.RUnlock()
	for _, name := range r.order {
		e := r.mods[name]
		if e.MCP == nil || r.disabled[name] || r.runtime[name] {
			continue
		}
		return e.MCP
	}
	return nil
}

// Len reports how many modules are registered, disabled ones included.
func (r *Registry) Len() int { return len(r.order) }

// Names returns module names in registration order (defensive copy).
func (r *Registry) Names() []string {
	out := make([]string, len(r.order))
	copy(out, r.order)
	return out
}

// Get looks a module up by name.
func (r *Registry) Get(name string) (Module, bool) {
	e, ok := r.mods[name]
	if !ok {
		return nil, false
	}
	return e.Module, true
}

// FindTool resolves a tool by name and reports which module owns it.
func (r *Registry) FindTool(name string) (string, tool.Tool, bool) {
	ref, ok := r.tools[name]
	if !ok {
		return "", tool.Tool{}, false
	}
	return ref.module, ref.tool, true
}

// ToolNames returns every registered tool name (declaration order: modules
// first, then providers).
func (r *Registry) ToolNames() []string {
	out := make([]string, 0, len(r.tools))
	for _, name := range r.order {
		for _, t := range r.mods[name].Tools {
			out = append(out, t.Name)
		}
	}
	for _, p := range r.providers {
		for _, t := range p.tools {
			out = append(out, t.Name)
		}
	}
	return out
}
