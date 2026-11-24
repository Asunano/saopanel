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
	"saopanel/internal/modules/security"
	"saopanel/internal/modules/settings"
	"saopanel/internal/modules/site"
	"saopanel/internal/modules/system"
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
}

// Register wires all 14 modules into r, in menu order.
//
// This is the only shared file a new module touches (01 §2.3): one import plus
// one line. Lint-arch forbids modules importing each other, but this file is
// the registry's composition root and exempt by design.
func Register(r *registry.Registry, d Deps) error {
	for _, m := range []registry.Module{
		&dashboard.Module{},
		&monitor.Module{},
		site.New(d.Site),
		appstorepkg.New(d.Appstore),
		database.New(d.Database),
		&docker.Module{},
		file.New(d.File),
		logs.New(d.Logs),
		cronpkg.New(d.Cron),
		&terminal.Module{},
		&security.Module{},
		&system.Module{},
		ai.New(d.AI),
		&settings.Module{},
	} {
		if err := r.Register(m); err != nil {
			return fmt.Errorf("modules: %w", err)
		}
	}
	return nil
}
