package docker

import (
	"context"
	"strings"

	"saopanel/internal/dockerctl"
	"saopanel/pkg/protocol"
)

// allowed reports whether a resolved container name is managed by this panel.
// An entry is either an exact name or a prefix ending in "*". The Docker name
// must be resolved first: an API call may use an id.
func (m *Module) allowed(name string) bool {
	if m.allowAll() {
		return true
	}
	name = strings.TrimPrefix(strings.TrimSpace(name), "/")
	if name == "" {
		return false
	}
	for _, entry := range m.allowedContainers() {
		entry = strings.TrimSpace(entry)
		switch {
		case entry == "":
			continue
		case strings.HasSuffix(entry, "*"):
			if strings.HasPrefix(name, strings.TrimSuffix(entry, "*")) {
				return true
			}
		case name == entry:
			return true
		}
	}
	return false
}

// allowedDetail accepts either an explicit allowlist entry or a container this
// panel created for an app. The labels are written by the installer and cannot
// be supplied by a Docker API caller.
func (m *Module) allowedDetail(detail protocol.DockerContainerDetail) bool {
	if detail.Managed && detail.AppID != "" {
		return true
	}
	return m.allowed(detail.Name)
}

// AppContainer returns one managed app container's safe inspect projection.
// The appstore module uses it to show live status without importing this
// package or talking to the Docker socket itself.
func (m *Module) AppContainer(ctx context.Context, appID, name string) (protocol.DockerContainerDetail, error) {
	if !m.enabled() {
		return protocol.DockerContainerDetail{}, dockerctl.Coded(protocol.CodeDockerDisabled,
			"Docker 模块未启用")
	}
	detail, err := m.inspectContainer(ctx, name)
	if err != nil {
		return protocol.DockerContainerDetail{}, err
	}
	if !detail.Managed || detail.AppID != appID {
		return protocol.DockerContainerDetail{}, notAllowed(name)
	}
	return detail, nil
}

func notAllowed(name string) error {
	return dockerctl.Coded(protocol.CodeDockerNotAllowed,
		"容器 "+name+" 不在 docker.allowed_containers 白名单")
}
