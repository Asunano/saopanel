// Package registry is the single wiring point for panel modules.
//
// One import line in internal/modules/registry.go plus one Register call per
// module is the only shared change a new module needs (01 §2.3). Registration
// happens at startup, before serving, so the registry needs no locking; it must
// never do I/O (red line: no I/O in init/Register beyond recording).
package registry

import (
	"context"
	"errors"
	"fmt"
)

// Meta is the sidebar/menu description of a module.
type Meta struct {
	Title string
	Icon  string
	Order int
	Group string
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

// Registry holds registered modules in declaration order.
type Registry struct {
	mods  map[string]Module
	order []string
}

// New returns an empty registry.
func New() *Registry {
	return &Registry{mods: make(map[string]Module)}
}

// Register records m. Duplicate names are a programming error, not a runtime
// condition, so they fail loudly at startup.
func (r *Registry) Register(m Module) error {
	name := m.Name()
	if name == "" {
		return errors.New("registry: module name is empty")
	}
	if _, dup := r.mods[name]; dup {
		return fmt.Errorf("registry: module %q already registered", name)
	}
	r.mods[name] = m
	r.order = append(r.order, name)
	return nil
}

// Get looks a module up by name.
func (r *Registry) Get(name string) (Module, bool) {
	m, ok := r.mods[name]
	return m, ok
}

// Len reports how many modules are registered.
func (r *Registry) Len() int { return len(r.order) }

// Names returns module names in registration order (defensive copy).
func (r *Registry) Names() []string {
	out := make([]string, len(r.order))
	copy(out, r.order)
	return out
}
