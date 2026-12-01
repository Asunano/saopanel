package main

// Redis management needs the node link but not the security center. Keeping
// this handover in its own file avoids writing into the firewall/security line.

import (
	"saopanel/internal/core/nodehub"
	"saopanel/internal/core/registry"
	redispkg "saopanel/internal/modules/redis"
)

func wireRedisNode(reg *registry.Registry, hub *nodehub.Hub) {
	if reg == nil || hub == nil {
		return
	}
	module, ok := reg.Get(redispkg.Name)
	if !ok {
		return
	}
	m, ok := module.(*redispkg.Module)
	if !ok {
		return
	}
	m.SetAgent(hub)
}
