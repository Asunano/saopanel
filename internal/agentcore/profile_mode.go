package agentcore

import "saopanel/internal/core/profile"

// applyProfile installs the profile the panel selected in Welcome. The runtime
// GC/memory limits and the memory guard's idle rule both follow it, so a panel
// setting change takes effect on the node's next reconnect.
func (a *Agent) applyProfile(tiny bool) {
	p := profile.Agent(tiny)
	if err := p.Apply(); err != nil {
		a.log.Warn("apply memory profile", "err", err)
	}
	a.mem.setTiny(tiny)
}
