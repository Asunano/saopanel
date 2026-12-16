package docker

import (
	"context"
	"encoding/json"
	"strings"

	"saopanel/internal/core/approval"
	"saopanel/internal/core/audit"
	"saopanel/internal/dockerctl"
	"saopanel/pkg/protocol"
)

// Status is always answerable for an administrator. A disabled module and an
// unreachable daemon are both reported as data, not as an empty page.
func (m *Module) Status(ctx context.Context) protocol.DockerStatus {
	out := protocol.DockerStatus{
		Enabled: m.enabled(), Socket: m.socket(),
	}
	if !m.enabled() {
		out.ReasonCode = protocol.CodeDockerDisabled
		out.Reason = "Docker 管理默认关闭；设置 docker.enabled: true 并配置 docker.allowed_containers"
		return out
	}
	nodeID, raw, err := m.callAgent(ctx, protocol.DockerManageRequest{Action: protocol.DockerActionStatus})
	out.NodeID = nodeID
	if err != nil {
		out.ReasonCode = dockerReasonCode(err)
		out.Reason = err.Error()
		return out
	}
	runtime, err := decodeAgent[protocol.DockerRuntimeStatus](raw, " Docker 状态")
	if err != nil {
		out.ReasonCode = dockerctl.CodeOf(err)
		out.Reason = err.Error()
		return out
	}
	out.Available = true
	out.Version = runtime.Version
	out.APIVersion = runtime.APIVersion
	out.ContainersTotal = runtime.ContainersTotal
	out.ContainersRunning = runtime.ContainersRunning
	out.Images = runtime.Images
	out.ComposeProjects = runtime.ComposeProjects
	// The agent dials the socket; panel.yaml's docker.socket is only this
	// panel's guess for a co-located node. Report the endpoint that actually
	// answered, or the page points an operator at the wrong file.
	if runtime.Socket != "" {
		out.Socket = runtime.Socket
	}
	return out
}

func dockerReasonCode(err error) string {
	if code := dockerctl.CodeOf(err); code != "" {
		return code
	}
	return protocol.CodeDockerUnavailable
}

func (m *Module) listContainers(ctx context.Context, all bool, q, state string, limit, offset int) (protocol.DockerContainerList, error) {
	raw, err := m.callTyped(ctx, protocol.DockerManageRequest{
		Action: protocol.DockerActionPS, All: all, Query: q, State: state, Limit: limit, Offset: offset,
	})
	if err != nil {
		return protocol.DockerContainerList{}, err
	}
	return decodeAgent[protocol.DockerContainerList](raw, "容器列表")
}

func (m *Module) inspectContainer(ctx context.Context, id string) (protocol.DockerContainerDetail, error) {
	raw, err := m.callTyped(ctx, protocol.DockerManageRequest{
		Action: protocol.DockerActionInspect, ID: id,
	})
	if err != nil {
		return protocol.DockerContainerDetail{}, err
	}
	return decodeAgent[protocol.DockerContainerDetail](raw, "容器详情")
}

func (m *Module) containerAction(ctx context.Context, action, id string) (protocol.DockerContainerAction, error) {
	detail, err := m.managedContainer(ctx, id)
	if err != nil {
		return protocol.DockerContainerAction{}, err
	}
	raw, err := m.callTyped(ctx, protocol.DockerManageRequest{
		Action: action, ID: detail.ID,
	})
	if err != nil {
		return protocol.DockerContainerAction{}, err
	}
	out, err := decodeAgent[protocol.DockerContainerAction](raw, "容器操作结果")
	if err == nil {
		out.Name = detail.Name
		dockerAudit(ctx, "docker.container."+action, map[string]any{
			"container": out.Name, "container_id": out.ID,
		})
	}
	return out, err
}

func (m *Module) removeContainer(ctx context.Context, id, confirm string, force,
	removeVolumes bool) (protocol.DockerRemoveResult, error) {
	detail, err := m.managedContainer(ctx, id)
	if err != nil {
		return protocol.DockerRemoveResult{}, err
	}
	if strings.TrimSpace(confirm) != detail.Name {
		return protocol.DockerRemoveResult{}, dockerctl.Coded(protocol.CodeDockerConfirmInvalid,
			"请准确输入容器名称 "+detail.Name+" 确认删除")
	}
	raw, err := m.callTyped(ctx, protocol.DockerManageRequest{
		Action: protocol.DockerActionRemove, ID: detail.ID,
		Confirm: detail.Name, Force: force, RemoveVolumes: removeVolumes,
	})
	if err != nil {
		return protocol.DockerRemoveResult{}, err
	}
	out, err := decodeAgent[protocol.DockerRemoveResult](raw, "删除结果")
	if err == nil {
		dockerAudit(ctx, "docker.container.remove", map[string]any{
			"container": out.Name, "container_id": out.ID, "force": force,
			"remove_volumes": removeVolumes,
		})
	}
	return out, err
}

func (m *Module) managedContainer(ctx context.Context, id string) (protocol.DockerContainerDetail, error) {
	detail, err := m.inspectContainer(ctx, id)
	if err != nil {
		return protocol.DockerContainerDetail{}, err
	}
	if !m.allowedDetail(detail) {
		return protocol.DockerContainerDetail{}, notAllowed(detail.Name)
	}
	return detail, nil
}

func (m *Module) logs(ctx context.Context, id string, tail int, timestamps bool) (protocol.DockerLogs, error) {
	detail, err := m.managedContainer(ctx, id)
	if err != nil {
		return protocol.DockerLogs{}, err
	}
	raw, err := m.callTyped(ctx, protocol.DockerManageRequest{
		Action: protocol.DockerActionLogs, ID: detail.ID, Tail: tail, Timestamps: timestamps,
	})
	if err != nil {
		return protocol.DockerLogs{}, err
	}
	return decodeAgent[protocol.DockerLogs](raw, "容器日志")
}

func (m *Module) stats(ctx context.Context, id string) (protocol.DockerStats, error) {
	detail, err := m.managedContainer(ctx, id)
	if err != nil {
		return protocol.DockerStats{}, err
	}
	raw, err := m.callTyped(ctx, protocol.DockerManageRequest{
		Action: protocol.DockerActionStats, ID: detail.ID,
	})
	if err != nil {
		return protocol.DockerStats{}, err
	}
	return decodeAgent[protocol.DockerStats](raw, "容器统计")
}

func (m *Module) images(ctx context.Context, q string, limit, offset int) (protocol.DockerImageList, error) {
	raw, err := m.callTyped(ctx, protocol.DockerManageRequest{
		Action: protocol.DockerActionImages, Query: q, Limit: limit, Offset: offset,
	})
	if err != nil {
		return protocol.DockerImageList{}, err
	}
	return decodeAgent[protocol.DockerImageList](raw, "镜像列表")
}

func (m *Module) pull(ctx context.Context, reference string) (protocol.DockerPullResult, error) {
	raw, err := m.callTyped(ctx, protocol.DockerManageRequest{
		Action: protocol.DockerActionPull, Reference: reference,
	})
	if err != nil {
		return protocol.DockerPullResult{}, err
	}
	out, err := decodeAgent[protocol.DockerPullResult](raw, "镜像拉取结果")
	if err == nil {
		dockerAudit(ctx, "docker.image.pull", map[string]any{
			"reference": out.Reference, "status": out.Status,
		})
	}
	return out, err
}

func (m *Module) removeImage(ctx context.Context, reference, confirm string, force bool) (protocol.DockerImageRemoveResult, error) {
	raw, err := m.callTyped(ctx, protocol.DockerManageRequest{
		Action: protocol.DockerActionImageRemove, Reference: reference,
		Confirm: confirm, Force: force,
	})
	if err != nil {
		return protocol.DockerImageRemoveResult{}, err
	}
	out, err := decodeAgent[protocol.DockerImageRemoveResult](raw, "镜像删除结果")
	if err == nil {
		dockerAudit(ctx, "docker.image.remove", map[string]any{
			"reference": out.Reference, "force": force,
		})
	}
	return out, err
}

func (m *Module) prune(ctx context.Context, confirm string) (protocol.DockerPruneResult, error) {
	raw, err := m.callTyped(ctx, protocol.DockerManageRequest{
		Action: protocol.DockerActionPrune, Confirm: confirm,
	})
	if err != nil {
		return protocol.DockerPruneResult{}, err
	}
	out, err := decodeAgent[protocol.DockerPruneResult](raw, "镜像清理结果")
	if err == nil {
		dockerAudit(ctx, "docker.image.prune", map[string]any{
			"deleted": len(out.Deleted), "space_reclaimed": out.SpaceReclaimed,
		})
	}
	return out, err
}

func (m *Module) networks(ctx context.Context, q string, limit, offset int) (protocol.DockerNetworkList, error) {
	raw, err := m.callTyped(ctx, protocol.DockerManageRequest{
		Action: protocol.DockerActionNetworks, Query: q, Limit: limit, Offset: offset,
	})
	if err != nil {
		return protocol.DockerNetworkList{}, err
	}
	return decodeAgent[protocol.DockerNetworkList](raw, "网络列表")
}

func (m *Module) composeProjects(ctx context.Context) (protocol.DockerComposeList, error) {
	raw, err := m.callTyped(ctx, protocol.DockerManageRequest{Action: protocol.DockerActionCompose})
	if err != nil {
		return protocol.DockerComposeList{}, err
	}
	return decodeAgent[protocol.DockerComposeList](raw, "Compose 项目")
}

func (m *Module) composeAction(ctx context.Context, action, project, confirm string) (protocol.DockerComposeResult, error) {
	project, err := dockerctl.NormalizeProject(project)
	if err != nil {
		return protocol.DockerComposeResult{}, err
	}
	if strings.TrimSpace(confirm) != project {
		return protocol.DockerComposeResult{}, dockerctl.Coded(protocol.CodeDockerConfirmInvalid,
			"请准确输入 Compose 项目名确认")
	}
	list, err := m.composeProjects(ctx)
	if err != nil {
		return protocol.DockerComposeResult{}, err
	}
	member, ok := findProject(list, project)
	if !ok {
		return protocol.DockerComposeResult{}, dockerctl.Coded(protocol.CodeDockerComposeNotFound,
			"未找到该 Compose 项目")
	}
	for _, ctr := range member.Containers {
		if !ctr.Managed && !m.allowed(ctr.Name) {
			return protocol.DockerComposeResult{}, notAllowed(ctr.Name)
		}
	}
	raw, err := m.callTyped(ctx, protocol.DockerManageRequest{
		Action: action, Project: project, Confirm: project,
	})
	if err != nil {
		return protocol.DockerComposeResult{}, err
	}
	out, err := decodeAgent[protocol.DockerComposeResult](raw, "Compose 操作结果")
	if err == nil {
		dockerAudit(ctx, "docker.compose."+strings.TrimPrefix(action, "compose."), map[string]any{
			"project": out.Project, "started": len(out.Started),
			"stopped": len(out.Stopped), "failed": len(out.Failed),
		})
	}
	return out, err
}

func findProject(list protocol.DockerComposeList, name string) (protocol.DockerComposeProject, bool) {
	for _, item := range list.Projects {
		if item.Name == name {
			return item, true
		}
	}
	return protocol.DockerComposeProject{}, false
}

func (m *Module) callTyped(ctx context.Context, req protocol.DockerManageRequest) (json.RawMessage, error) {
	_, raw, err := m.callAgent(ctx, req)
	return raw, err
}

func dockerAudit(ctx context.Context, event string, extra map[string]any) {
	audit.Emit(ctx, audit.Event{
		Event: event, Module: Name, Tool: protocol.DockerTool,
		Actor: approval.ActorFrom(ctx), Extra: extra,
	})
}

// executeRequest is the one dispatch used by both the HTTP routes and the fixed
// agent tools. Write policy lives in the individual service methods.
func (m *Module) executeRequest(ctx context.Context, req protocol.DockerManageRequest) (any, error) {
	switch req.Action {
	case protocol.DockerActionPS:
		return m.listContainers(ctx, req.All, req.Query, req.State, req.Limit, req.Offset)
	case protocol.DockerActionInspect:
		// Same allowlist gate as the HTTP route: an inspect answers a
		// container's detail, so the tool path resolves through
		// managedContainer too and one caller cannot skip the check.
		return m.managedContainer(ctx, req.ID)
	case protocol.DockerActionCreate:
		return m.createContainer(ctx, req.Spec)
	case protocol.DockerActionRename:
		return m.renameContainer(ctx, req.ID, req.Name)
	case protocol.DockerActionStart, protocol.DockerActionStop, protocol.DockerActionRestart:
		return m.containerAction(ctx, req.Action, req.ID)
	case protocol.DockerActionRemove:
		return m.removeContainer(ctx, req.ID, req.Confirm, req.Force, req.RemoveVolumes)
	case protocol.DockerActionLogs:
		return m.logs(ctx, req.ID, req.Tail, req.Timestamps)
	case protocol.DockerActionStats:
		return m.stats(ctx, req.ID)
	case protocol.DockerActionImages:
		return m.images(ctx, req.Query, req.Limit, req.Offset)
	case protocol.DockerActionPull:
		return m.pull(ctx, req.Reference)
	case protocol.DockerActionImageRemove:
		return m.removeImage(ctx, req.Reference, req.Confirm, req.Force)
	case protocol.DockerActionPrune:
		return m.prune(ctx, req.Confirm)
	case protocol.DockerActionNetworks:
		return m.networks(ctx, req.Query, req.Limit, req.Offset)
	case protocol.DockerActionVolumes:
		return m.volumes(ctx, req.Query, req.Limit, req.Offset)
	case protocol.DockerActionVolumeCreate:
		return m.createVolume(ctx, req.Name)
	case protocol.DockerActionVolumeRemove:
		return m.removeVolume(ctx, req.ID, req.Confirm, req.Force)
	case protocol.DockerActionNetworkCreate:
		return m.createNetwork(ctx, req.Name, req.Driver)
	case protocol.DockerActionNetworkRemove:
		return m.removeNetwork(ctx, req.ID, req.Confirm)
	case protocol.DockerActionCompose:
		return m.composeProjects(ctx)
	case protocol.DockerActionComposeStorage:
		return m.composeStorage(ctx)
	case protocol.DockerActionComposeUp, protocol.DockerActionComposeDown:
		return m.composeAction(ctx, req.Action, req.Project, req.Confirm)
	default:
		return nil, dockerctl.Coded(protocol.CodeDockerUnsupported, "不支持的 Docker 操作")
	}
}
