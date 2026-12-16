package agentcore

// P11: the bind root a single-container create resolves relative sources
// against. The request may name one (already validated by dockerctl); the empty
// case is the panel-owned default under the Docker tree, keyed by the resolved
// container name so two containers cannot share a directory by accident.

import (
	"path/filepath"
	"strings"

	"saopanel/internal/dockerctl"
	"saopanel/internal/paths"
	"saopanel/pkg/protocol"
)

// createBindRoot returns the effective absolute bind root for a normalized
// spec. It never touches the filesystem: the client creates directories only
// when a relative bind actually exists.
func createBindRoot(spec protocol.DockerCreateSpec) (string, error) {
	if root := strings.TrimSpace(spec.BindRoot); root != "" {
		return root, nil
	}
	name, err := dockerctl.NormalizeContainerRef(spec.Name)
	if err != nil {
		return "", err
	}
	return filepath.Join(defaultDockerBindsRoot(), name), nil
}

// defaultDockerBindsRoot is <panel root>/docker/binds: the Docker-owned tree
// internal/paths names, so the panel has exactly one answer for it.
func defaultDockerBindsRoot() string {
	return paths.Default().BindsRoot()
}
