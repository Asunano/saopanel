package protocol

// DockerCreateSpec is the closed create vocabulary. It can express a published
// port, an environment list, binds, a restart policy and an argv override.
// Privileged mode, host networking, capabilities and arbitrary HostConfig are
// not expressible.
//
// A bind source is either an absolute host path inside the panel's own www/
// data roots, or a *relative* path resolved under the effective BindRoot. A
// bare name is a relative path, not a named volume: "data:/ctr" binds
// <BindRoot>/data into the container. Existing named Docker volumes cannot be
// attached through this vocabulary.
type DockerCreateSpec struct {
	Image   string   `json:"image"`
	Name    string   `json:"name,omitempty"`
	Ports   []string `json:"ports,omitempty"`
	Env     []string `json:"env,omitempty"`
	Binds   []string `json:"binds,omitempty"`
	Restart string   `json:"restart,omitempty"`
	Cmd     []string `json:"cmd,omitempty"`
	// P10 T9: one existing user network plus CPU/memory ceilings. A zero limit
	// means "not limited" and is omitted from the daemon body, never sent as 0.
	// host/none are refused; privileged and arbitrary HostConfig stay
	// inexpressible.
	Network     string `json:"network,omitempty"`
	MemoryBytes int64  `json:"memory_bytes,omitempty"`
	NanoCPUs    int64  `json:"nano_cpus,omitempty"`
	// P11: the host root relative bind sources resolve against. Empty means the
	// agent's default, <panel root>/docker/binds/<resolved container name>. An
	// explicit value is preserved after validation; it never widens the
	// absolute-bind roots (www/data) or any privileged/host switch.
	BindRoot string `json:"bind_root,omitempty"`
}
