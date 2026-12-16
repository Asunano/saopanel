package modules

import (
	"fmt"

	"saopanel/internal/core/registry"
	"saopanel/internal/modules/ai"
	"saopanel/internal/modules/dashboard"
	"saopanel/internal/modules/docker"
	"saopanel/internal/modules/monitor"
	"saopanel/internal/modules/security"
	"saopanel/internal/modules/settings"
	"saopanel/internal/modules/terminal"
)

// Deps carries the wiring a few modules need. Zero values are valid for
// `saopanel module list`, which never calls a tool: the AI module then answers
// provider_not_configured instead of starting a stream.
type Deps struct {
	AI ai.Deps
	// Docker carries the explicit enable switch, socket and container
	// allowlist. Zero means disabled: the module is registered but publishes no
	// tools and refuses management calls.
	Docker docker.Deps
	// Settings carries the panel.yaml path and the same network policy the
	// HTTP layer uses to resolve a client address.
	Settings settings.Deps
	// Monitor carries the durable metrics store and alert cadence.
	Monitor monitor.Deps
}

// Register wires the 7 panel modules into r. The sidebar order comes from
// the panelnav catalog, not from registration order: a module supplies
// abilities, panelnav supplies pages. system and redis were deleted in P7-3,
// then file, cron and logs, and now site, appstore and database; their pages
// remain in the catalog and call the BFF/agent v1 API.
//
// This is the only shared file a new module touches (01 §2.3): one import plus
// one line. Lint-arch forbids modules importing each other, but this file is
// the registry's composition root and exempt by design.
func Register(r *registry.Registry, d Deps) error {
	for _, m := range []registry.Module{
		&dashboard.Module{},
		monitor.New(d.Monitor),
		docker.New(d.Docker),
		terminal.New(terminal.Deps{}),
		&security.Module{},
		ai.New(d.AI),
		settings.New(d.Settings),
	} {
		if err := r.Register(m); err != nil {
			return fmt.Errorf("modules: %w", err)
		}
	}
	return nil
}
