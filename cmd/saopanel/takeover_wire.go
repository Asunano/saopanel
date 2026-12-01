package main

import (
	"saopanel/internal/core/nodehub"
	"saopanel/internal/core/registry"
	takeoverpkg "saopanel/internal/modules/takeover"
)

func wireTakeoverNode(reg *registry.Registry, hub *nodehub.Hub) {
	if reg == nil || hub == nil {
		return
	}
	module, ok := reg.Get(takeoverpkg.Name)
	if !ok {
		return
	}
	m, ok := module.(*takeoverpkg.Module)
	if !ok {
		return
	}
	m.SetAgent(hub)
}
