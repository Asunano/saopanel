// Package security is the 安全 module (M0-2 shell).
//
// Shell only: it declares its menu, route, tools and resource needs and
// implements nothing else. Behaviour lands with the milestone that owns it
// (00 §3.2 / 05 §1).
package security

import (
	"context"

	"saopanel/internal/core/registry"
	"saopanel/pkg/tool"
)

// Name is the module id. Tool names must be prefixed with it.
const Name = "security"

// Module implements registry.Module.
type Module struct{}

func (Module) Name() string { return Name }

// Meta drives the sidebar entry (title/icon/order/group).
func (Module) Meta() registry.Meta {
	return registry.Meta{Title: "安全", Icon: "shield", Order: 140, Group: "安全"}
}

func (Module) Depends() []string { return nil }

// Register is the module-private hook; a shell has nothing imperative to add.
func (Module) Register(*registry.Registry) error { return nil }

func (Module) Start(context.Context) error { return nil }
func (Module) Stop(context.Context) error  { return nil }

// Routes declares the page. RouteBuiltin means a Vue component ships with the
// panel; the component itself arrives in M0-4.
func (Module) Routes() []registry.Route {
	// Component "entrance" mounts the M0-6b settings panel: the entrance switch,
	// the read-only path plus reset, and the gate lifetime (06 §3.2.1).
	return []registry.Route{{
		Path:      "/security",
		Title:     "安全",
		Kind:      registry.RouteBuiltin,
		Component: "entrance",
	}}
}

// Tools is empty until this module's milestone registers real capabilities.
// A module without tools is invisible to the AI (05 red line 10).
func (Module) Tools() []tool.Tool { return nil }

// Resources declares nothing: undeclared resources are unusable (01 §7.5).
func (Module) Resources() tool.Resources { return tool.Resources{} }
