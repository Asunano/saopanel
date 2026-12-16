package docker

// Host provisioning: is Docker installed, is the daemon answering, and can the
// panel install it. These two actions stay reachable while the module is
// disabled — a machine without Docker is exactly the state where the page must
// offer the install path, and refusing it would leave the operator with a dead
// page and no button.

import (
	"context"

	"saopanel/pkg/protocol"
)

// dockerHostAction reports whether an action belongs to host provisioning. Only
// these may reach the agent while docker.enabled is false.
func dockerHostAction(action string) bool {
	return action == protocol.DockerActionHost || action == protocol.DockerActionHostInstall ||
		action == protocol.DockerActionHostService
}

func (m *Module) hostStatus(ctx context.Context) (protocol.DockerHostStatus, error) {
	raw, err := m.callTyped(ctx, protocol.DockerManageRequest{Action: protocol.DockerActionHost})
	if err != nil {
		return protocol.DockerHostStatus{}, err
	}
	return decodeAgent[protocol.DockerHostStatus](raw, "Docker 主机状态")
}

// installDocker starts the agent's fixed plan. The agent re-checks the typed
// confirmation and refuses a second concurrent run, so the panel cannot turn a
// retry click into two package manager sessions.
func (m *Module) installDocker(ctx context.Context, confirm string) (protocol.DockerHostStatus, error) {
	raw, err := m.callTyped(ctx, protocol.DockerManageRequest{
		Action: protocol.DockerActionHostInstall, Confirm: confirm,
	})
	if err != nil {
		return protocol.DockerHostStatus{}, err
	}
	out, err := decodeAgent[protocol.DockerHostStatus](raw, "Docker 安装状态")
	if err == nil {
		dockerAudit(ctx, "docker.host.install", map[string]any{
			"installed": out.Installed, "package_manager": out.PackageManager,
			"init": out.Init, "steps": len(installSteps(out)),
		})
	}
	return out, err
}

func installSteps(status protocol.DockerHostStatus) []protocol.DockerInstallStep {
	if status.Install == nil {
		return nil
	}
	return status.Install.Steps
}
