package modules

import (
	"fmt"

	"saopanel/internal/core/registry"
	"saopanel/internal/modules/ai"
	appstorepkg "saopanel/internal/modules/appstore"
	cronpkg "saopanel/internal/modules/cron"
	"saopanel/internal/modules/dashboard"
	"saopanel/internal/modules/database"
	"saopanel/internal/modules/docker"
	"saopanel/internal/modules/file"
	"saopanel/internal/modules/logs"
	"saopanel/internal/modules/monitor"
	redispkg "saopanel/internal/modules/redis"
	"saopanel/internal/modules/security"
	"saopanel/internal/modules/settings"
	"saopanel/internal/modules/site"
	"saopanel/internal/modules/system"
	takeoverpkg "saopanel/internal/modules/takeover"
	"saopanel/internal/modules/terminal"
)

// Deps carries the wiring a few modules need. Zero values are valid for
// `saopanel module list`, which never calls a tool: the AI module then answers
// provider_not_configured instead of starting a stream.
type Deps struct {
	File file.Deps
	Logs logs.Deps
	AI   ai.Deps
	// Appstore carries the installer; nil means the module lists manifests only.
	Appstore appstorepkg.Deps
	// Cron carries the task store and the scheduler; zero means the module
	// serves an empty list and refuses to save.
	Cron cronpkg.Deps
	// Site carries the site table and the paths the agent was told to use;
	// zero means the page lists nothing and every write refuses.
	Site site.Deps
	// Database carries the read-only database registry. Zero means the page
	// lists nothing and every operation refuses.
	Database database.Deps
	// Redis carries the shared local backup directory. The module answers
	// redis_unavailable until the node hub is attached.
	Redis redispkg.Deps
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

// Register wires all 16 modules into r, in menu order.
//
// This is the only shared file a new module touches (01 §2.3): one import plus
// one line. Lint-arch forbids modules importing each other, but this file is
// the registry's composition root and exempt by design.
func Register(r *registry.Registry, d Deps) error {
	for _, m := range []registry.Module{
		&dashboard.Module{},
		monitor.New(d.Monitor),
		site.New(d.Site),
		appstorepkg.New(d.Appstore),
		database.New(d.Database),
		redispkg.New(d.Redis),
		takeoverpkg.New(),
		docker.New(d.Docker),
		file.New(d.File),
		logs.New(d.Logs),
		cronpkg.New(d.Cron),
		terminal.New(terminal.Deps{}),
		&security.Module{},
		system.New(),
		ai.New(d.AI),
		settings.New(d.Settings),
	} {
		if err := r.Register(m); err != nil {
			return fmt.Errorf("modules: %w", err)
		}
	}
	return nil
}
