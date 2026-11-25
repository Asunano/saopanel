package main

// The Web App edge of the composition root: the app store installs, the site
// module creates the site, and the database module only links to the result.
// None of the three imports another.

import (
	"saopanel/internal/core/registry"
	appstorepkg "saopanel/internal/modules/appstore"
	databasepkg "saopanel/internal/modules/database"
	sitepkg "saopanel/internal/modules/site"
)

func handOverWebApps(reg *registry.Registry) {
	sm := siteModule(reg)
	if sm == nil {
		return
	}
	if am := appStoreModule(reg); am != nil {
		am.SetWebApps(sm)
	}
	if dm := databaseModule(reg); dm != nil {
		if am := appStoreModule(reg); am != nil {
			dm.SetWebApps(am)
		}
	}
}

func siteModule(reg *registry.Registry) *sitepkg.Module {
	if mod, ok := reg.Get(sitepkg.Name); ok {
		if m, ok := mod.(*sitepkg.Module); ok {
			return m
		}
	}
	return nil
}

func appStoreModule(reg *registry.Registry) *appstorepkg.Module {
	if mod, ok := reg.Get(appstorepkg.Name); ok {
		if m, ok := mod.(*appstorepkg.Module); ok {
			return m
		}
	}
	return nil
}

func databaseModule(reg *registry.Registry) *databasepkg.Module {
	if mod, ok := reg.Get(databasepkg.Name); ok {
		if m, ok := mod.(*databasepkg.Module); ok {
			return m
		}
	}
	return nil
}
