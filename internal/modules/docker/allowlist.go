package docker

import (
	"context"

	"saopanel/internal/dockerctl"
	"saopanel/pkg/protocol"
)

// allowed reports whether a resolved container name is managed by this panel.
// The grammar lives in dockerctl.ContainerAllowed, shared with the BFF v1
// policy so the module route and the proxy cannot disagree. The Docker name
// must be resolved first: an API call may use an id.
func (m *Module) allowed(name string) bool {
	return dockerctl.ContainerAllowed(m.allowAll(), m.allowedContainers(), name)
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
