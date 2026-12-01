package main

// The security module is registered before the panel database exists. This
// handover supplies the read-only handle and the two runtime facts the baseline
// needs, without making the module table depend on storage.

import (
	"saopanel/internal/core/nodehub"
	"saopanel/internal/core/registry"
	"saopanel/internal/core/sse"
	aipkg "saopanel/internal/modules/ai"
	monitorpkg "saopanel/internal/modules/monitor"
	securitypkg "saopanel/internal/modules/security"
	systempkg "saopanel/internal/modules/system"
)

func buildSecurityAwareModules(b *boot, c *core) (*registry.Registry, aipkg.Deps, *sse.Hub, error) {
	reg, aiDeps, streams, err := buildModules(b, c)
	if err != nil {
		return nil, aiDeps, streams, err
	}
	wireSecurity(reg, c.db.SQL(), b.dataDir, b.listen)
	return reg, aiDeps, streams, nil
}

func wireSecurityNode(reg *registry.Registry, hub *nodehub.Hub) {
	if reg == nil || hub == nil {
		return
	}
	wireOperationsNode(reg, hub)
	module, ok := reg.Get(securitypkg.Name)
	if !ok {
		return
	}
	m, ok := module.(*securitypkg.Module)
	if !ok {
		return
	}
	m.SetAgent(hub)
}

// wireOperationsNode gives WP1's host operations modules the node link. It is
// called from the existing hand-over path so serve.go keeps its lifecycle-only
// role.
func wireOperationsNode(reg *registry.Registry, hub *nodehub.Hub) {
	if mod, ok := reg.Get(systempkg.Name); ok {
		if m, ok := mod.(*systempkg.Module); ok {
			m.SetAgent(hub)
		}
	}
	if mod, ok := reg.Get(monitorpkg.Name); ok {
		if m, ok := mod.(*monitorpkg.Module); ok {
			m.SetNodes(hub)
		}
	}
}

func wireSecurity(reg *registry.Registry, db securitypkg.Queryer, dataDir, listen string) {
	if reg == nil || db == nil {
		return
	}
	module, ok := reg.Get(securitypkg.Name)
	if !ok {
		return
	}
	m, ok := module.(*securitypkg.Module)
	if !ok {
		return
	}
	m.SetRuntime(db, dataDir, listen)
}
