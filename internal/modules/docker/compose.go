package docker

// Compose projects as files: the panel stores the YAML under its own tree and
// the agent runs the compose CLI. Creating or changing a project is a write, so
// it is audited with the project name and the service list, not the body.

import (
	"context"

	"saopanel/pkg/protocol"
)

// composeSave is the panel-side save body. Up is a pointer so an omitted field
// keeps the historical save-and-start; Pull is only honoured while starting.
// ProjectDir is an optional custom directory; empty means the agent's default.
type composeSave struct {
	Project    string
	YAML       string
	Env        string
	ProjectDir string
	Up         *bool
	Pull       bool
}

func (m *Module) saveCompose(ctx context.Context, in composeSave) (protocol.DockerComposeSaveResult, error) {
	raw, err := m.callTyped(ctx, protocol.DockerManageRequest{
		Action: protocol.DockerActionComposeSave, Project: in.Project, YAML: in.YAML,
		Env: in.Env, ProjectDir: in.ProjectDir, Up: in.Up, Pull: in.Pull,
	})
	if err != nil {
		return protocol.DockerComposeSaveResult{}, err
	}
	out, err := decodeAgent[protocol.DockerComposeSaveResult](raw, "Compose 保存结果")
	if err == nil {
		dockerAudit(ctx, "docker.compose.save", map[string]any{
			"project": out.Project, "bytes": out.Bytes, "services": len(out.Services),
			"project_dir": out.ProjectDir, "started": out.Started, "pulled": out.Pulled,
		})
	}
	return out, err
}

// composeStorage is the read-only root report; the agent owns the layout, so
// the panel must not answer from its own copy of the paths.
func (m *Module) composeStorage(ctx context.Context) (protocol.DockerComposeStorage, error) {
	raw, err := m.callTyped(ctx, protocol.DockerManageRequest{Action: protocol.DockerActionComposeStorage})
	if err != nil {
		return protocol.DockerComposeStorage{}, err
	}
	return decodeAgent[protocol.DockerComposeStorage](raw, "Compose 存储位置")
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
