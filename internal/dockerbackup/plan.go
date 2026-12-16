package dockerbackup

// The plan a restore resolves before it writes anything: which ports the bundle
// publishes, which of them the caller asked to rewrite, and the ownership of
// every bind and volume. Building it is pure validation, so a bad override or a
// busy port is refused before the first byte lands in the project directory.

import (
	"strings"

	"saopanel/pkg/protocol"
)

// restorePlan is the resolved request of one restore attempt.
type restorePlan struct {
	// ports is the bundle's own port set, before any rewrite.
	ports []composePort
	// rewrites are the resolved host-port overrides.
	rewrites []appliedPortOverride
	// effective is the port set the restored compose files will publish.
	effective []composePort
	// ownership is the resolved ownership of each bind and volume.
	ownership ownershipPlan
}

func buildPlan(bundle Bundle, opt RestoreOptions) (restorePlan, error) {
	ports, err := bundlePorts(bundle)
	if err != nil {
		return restorePlan{}, err
	}
	rewrites, err := resolvePortOverrides(ports, opt.PortOverrides)
	if err != nil {
		return restorePlan{}, err
	}
	ownership, err := planOwnership(bundle.Manifest, opt)
	if err != nil {
		return restorePlan{}, err
	}
	return restorePlan{ports: ports, rewrites: rewrites,
		effective: applyPortOverrides(ports, rewrites), ownership: ownership}, nil
}

// portFindings probes the ports the restore would publish and reports the ones
// it rewrote into a collision.
func (r *Restorer) portFindings(plan restorePlan) []protocol.DockerBackupConflict {
	ports := expandPorts(plan.effective)
	out := r.portConflicts(ports)
	return append(out, duplicatePortConflicts(ports)...)
}

// expandPorts turns mappings into one hostPort per number, marking the ones this
// restore rewrote.
func expandPorts(items []composePort) []hostPort {
	var out []hostPort
	for _, item := range items {
		for _, port := range item.ports() {
			port.Overridden = item.rewritten
			out = append(out, port)
		}
	}
	return out
}

// duplicatePortConflicts refuses a collision an override introduced. A collision
// the bundle already had is the project's own problem: compose reports it on up,
// and the preflight does not invent a policy for it.
func duplicatePortConflicts(ports []hostPort) []protocol.DockerBackupConflict {
	groups := map[string][]hostPort{}
	var order []string
	for _, port := range ports {
		key := formatHostPort(port)
		if _, seen := groups[key]; !seen {
			order = append(order, key)
		}
		groups[key] = append(groups[key], port)
	}
	var out []protocol.DockerBackupConflict
	for _, key := range order {
		group := groups[key]
		if len(group) < 2 || !anyOverridden(group) {
			continue
		}
		out = append(out, describeConflict("port", key,
			"改写后的端口与项目内其它映射重复："+describeMappings(group)))
	}
	return out
}

func anyOverridden(ports []hostPort) bool {
	for _, port := range ports {
		if port.Overridden {
			return true
		}
	}
	return false
}

func describeMappings(ports []hostPort) string {
	parts := make([]string, 0, len(ports))
	for i, port := range ports {
		if i == 2 {
			parts = append(parts, "…")
			break
		}
		parts = append(parts, port.Service+"("+port.File+")")
	}
	return strings.Join(parts, "、")
}
