package docker

// Compose projects as files: the panel stores the YAML under its own tree and
// the agent runs the compose CLI. Creating or changing a project is a write, so
// it is audited with the project name and the service list, not the body.

import (
	"context"

	"saopanel/pkg/protocol"
)

func (m *Module) saveCompose(ctx context.Context, project, body string) (protocol.DockerComposeSaveResult, error) {
	raw, err := m.callTyped(ctx, protocol.DockerManageRequest{
		Action: protocol.DockerActionComposeSave, Project: project, YAML: body,
	})
	if err != nil {
		return protocol.DockerComposeSaveResult{}, err
	}
	out, err := decodeAgent[protocol.DockerComposeSaveResult](raw, "Compose 保存结果")
	if err == nil {
		dockerAudit(ctx, "docker.compose.save", map[string]any{
			"project": out.Project, "bytes": out.Bytes, "services": len(out.Services),
		})
	}
	return out, err
}

func (m *Module) composeFile(ctx context.Context, project string) (protocol.DockerComposeFile, error) {
	raw, err := m.callTyped(ctx, protocol.DockerManageRequest{
		Action: protocol.DockerActionComposeFile, Project: project,
	})
	if err != nil {
		return protocol.DockerComposeFile{}, err
	}
	return decodeAgent[protocol.DockerComposeFile](raw, "Compose 文件")
}

func (m *Module) applyCompose(ctx context.Context, project string) (protocol.DockerComposeSaveResult, error) {
	raw, err := m.callTyped(ctx, protocol.DockerManageRequest{
		Action: protocol.DockerActionComposeApply, Project: project,
	})
	if err != nil {
		return protocol.DockerComposeSaveResult{}, err
	}
	out, err := decodeAgent[protocol.DockerComposeSaveResult](raw, "Compose 启动结果")
	if err == nil {
		dockerAudit(ctx, "docker.compose.apply", map[string]any{
			"project": out.Project, "services": len(out.Services),
		})
	}
	return out, err
}

func (m *Module) composeLogs(ctx context.Context, project string, tail int) (protocol.DockerComposeLogs, error) {
	raw, err := m.callTyped(ctx, protocol.DockerManageRequest{
		Action: protocol.DockerActionComposeLogs, Project: project, Tail: tail,
	})
	if err != nil {
		return protocol.DockerComposeLogs{}, err
	}
	return decodeAgent[protocol.DockerComposeLogs](raw, "Compose 日志")
}

func (m *Module) removeCompose(ctx context.Context, project, confirm string,
	removeVolumes bool) (protocol.DockerComposeRemoveResult, error) {
	raw, err := m.callTyped(ctx, protocol.DockerManageRequest{
		Action: protocol.DockerActionComposeRemove, Project: project,
		Confirm: confirm, RemoveVolumes: removeVolumes,
	})
	if err != nil {
		return protocol.DockerComposeRemoveResult{}, err
	}
	out, err := decodeAgent[protocol.DockerComposeRemoveResult](raw, "Compose 删除结果")
	if err == nil {
		dockerAudit(ctx, "docker.compose.remove", map[string]any{
			"project": out.Project, "removed": out.Removed, "volumes": removeVolumes,
		})
	}
	return out, err
}
