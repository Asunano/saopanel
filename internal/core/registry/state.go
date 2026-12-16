package registry

// Runtime visibility: which modules the panel currently offers, and why one
// might be missing. Config disablement and the supervisor's circuit breaker
// are kept apart on purpose — a reload must not re-enable a module that
// tripped at runtime.

import (
	"fmt"
	"strings"

	"saopanel/pkg/tool"
)

// Disable removes modules from the menu and from resolve. Disabling is a
// deployment decision (config `disabled_modules`), not a runtime toggle: v1 hot
// enable/disable lands with M5.
//
// Unknown names are an error: a typo in the config must fail at startup instead
// of silently keeping a module the operator believes is off.
func (r *Registry) Disable(names ...string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, name := range names {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		if _, ok := r.mods[name]; !ok {
			return fmt.Errorf("registry: cannot disable unknown module %q", name)
		}
		r.disabled[name] = true
	}
	return nil
}

// IsDisabled reports whether a module is off, by config or by the supervisor.
func (r *Registry) IsDisabled(name string) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.disabled[name] || r.runtime[name]
}

// DisableRuntime switches a module off at runtime (supervisor circuit breaker).
// It is separate from Disable so a config reload cannot silently re-enable a
// module that tripped the breaker.
func (r *Registry) DisableRuntime(name string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.mods[name]; ok {
		r.runtime[name] = true
		r.health[name] = "unhealthy"
	}
}

// EnableRuntime is the manual counterpart: the operator repaired the module
// and asks for it back. Start is the supervisor's job, not the registry's.
func (r *Registry) EnableRuntime(name string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.runtime, name)
	delete(r.health, name)
}

// SetHealth records a health label for the roster; empty means "ok".
func (r *Registry) SetHealth(name, state string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.mods[name]; !ok {
		return
	}
	if state == "" || state == "ok" {
		delete(r.health, name)
		return
	}
	r.health[name] = state
}

// Health reports the health label, defaulting to "ok".
func (r *Registry) Health(name string) string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if h := r.health[name]; h != "" {
		return h
	}
	return "ok"
}

// Resources reports what a module or tool provider declared it may touch
// (01 §7.3). Modules are consulted first: a module keeps its own declaration
// when a provider shares its namespace. A name that does not exist reports the
// zero value: an undeclared resource is not a granted one.
//
// This is the read side of the declaration; enforcement still happens in
// policy at call time.
func (r *Registry) Resources(name string) tool.Resources {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if e, ok := r.mods[name]; ok {
		return e.Resources
	}
	for _, p := range r.providers {
		if p.owner == name {
			return p.res
		}
	}
	return tool.Resources{}
}

// EnabledLen reports how many modules are active (menu-visible).
func (r *Registry) EnabledLen() int {
	r.mu.RLock()
	defer r.mu.RUnlock()
	n := 0
	for _, name := range r.order {
		if !r.disabled[name] && !r.runtime[name] {
			n++
		}
	}
	return n
}
