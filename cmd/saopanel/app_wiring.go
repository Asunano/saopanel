package main

import (
	"context"
	"os"
	"strings"

	appstate "saopanel/internal/appstore/state"
	databasepkg "saopanel/internal/modules/database"
	"saopanel/internal/paths"
)

// localAppsFor adapts the app store's state table to the database module's one
// question: which apps are installed here, and what do they provide.
func localAppsFor(store *appstate.Store) databasepkg.LocalApps {
	return databasepkg.LocalAppsFunc(func(ctx context.Context) ([]databasepkg.InstalledApp, error) {
		records, err := store.List(ctx)
		if err != nil {
			return nil, err
		}
		out := make([]databasepkg.InstalledApp, 0, len(records))
		for _, r := range records {
			if r.State != appstate.Running && r.State != appstate.Stopped {
				continue
			}
			out = append(out, databasepkg.InstalledApp{ID: r.ID, Capabilities: r.Capabilities})
		}
		return out, nil
	})
}

func appsRoot(b *boot) string {
	if v := strings.TrimSpace(os.Getenv("SAOPANEL_APPS_ROOT")); v != "" {
		return v
	}
	return paths.Apps()
}

func unitDir() string {
	if v := strings.TrimSpace(os.Getenv("SAOPANEL_UNIT_DIR")); v != "" {
		return v
	}
	return paths.UnitDir()
}

func manifestDir(b *boot) string {
	if v := strings.TrimSpace(os.Getenv("SAOPANEL_APP_DIR")); v != "" {
		return v
	}
	return paths.Manifests()
}
