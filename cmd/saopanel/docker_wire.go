package main

// Docker management needs the node link but not the security center. Keeping
// this handover in its own file avoids touching unrelated module assembly.

import (
	"saopanel/internal/core/nodehub"
	"saopanel/internal/core/registry"
	dockerpkg "saopanel/internal/modules/docker"
	terminalpkg "saopanel/internal/modules/terminal"
)

func wireDockerNode(reg *registry.Registry, hub *nodehub.Hub) {
	if reg == nil || hub == nil {
		return
	}
	module, ok := reg.Get(dockerpkg.Name)
	if !ok {
		return
	}
	m, ok := module.(*dockerpkg.Module)
	if !ok {
		return
	}
	m.SetAgent(hub)
	m.SetTerminal(terminalIssuerFor(reg))
	// The docker module owns the container allowlist, so it also answers the
	// terminal socket's re-check. A missing terminal module is harmless: the
	// issuer handover above already reports it.
	setTerminalContainerPolicy(reg, m)
}

// setTerminalContainerPolicy hands the terminal module the docker module's
// AuthorizeContainer. Without this handover a container ticket is refused at
// the WebSocket instead of dialled, which is the fail-closed default.
func setTerminalContainerPolicy(reg *registry.Registry, policy terminalpkg.ContainerPolicy) {
	module, ok := reg.Get(terminalpkg.Name)
	if !ok {
		return
	}
	t, ok := module.(*terminalpkg.Module)
	if !ok {
		return
	}
	t.SetContainerPolicy(policy)
}

// terminalIssuerFor adapts the terminal module to the docker module's one-method
// interface. A missing terminal module leaves the container terminal refused
// with a clear message instead of a nil dereference.
func terminalIssuerFor(reg *registry.Registry) dockerpkg.TerminalIssuer {
	module, ok := reg.Get(terminalpkg.Name)
	if !ok {
		return nil
	}
	issuer, ok := module.(dockerpkg.TerminalIssuer)
	if !ok {
		return nil
	}
	return issuer
}
