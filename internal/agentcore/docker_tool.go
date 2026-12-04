package agentcore

// Docker management is one fixed tool. The panel sends a closed action and
// bounded values; dockerctl talks the Engine API over the Unix socket, never a
// shell or a user-supplied Docker command.

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"time"

	"saopanel/internal/dockerctl"
	"saopanel/internal/paths"
	"saopanel/pkg/protocol"
)

const dockerStatsCacheTTL = 60 * time.Second

type dockerManager interface {
	Do(context.Context, protocol.DockerManageRequest) (any, error)
}

type agentDocker struct {
	client  *dockerctl.Client
	host    *dockerInstaller
	pulls   *pullManager
	pushes  *pushManager
	images  *imageManager
	builds  *buildManager
	compose *composeManager
	now     func() time.Time

	mu    sync.Mutex
	stats map[string]dockerStatsCache
}

type dockerStatsCache struct {
	at    time.Time
	value protocol.DockerStats
}

func newAgentDocker(socket string) *agentDocker {
	client := dockerctl.NewClient(dockerctl.Options{Socket: socket})
	images := newImageManager(paths.Default().Root(), client)
	return &agentDocker{
		client:  client,
		host:    newDockerInstaller(socket),
		pulls:   newPullManager(client),
		pushes:  newPushManager(client),
		images:  images,
		builds:  newBuildManager(images),
		compose: newComposeManager(paths.Default().Root(), client),
		now:     time.Now,
		stats:   make(map[string]dockerStatsCache),
	}
}

func (a *Agent) execDockerTool(ctx context.Context, id string, call *protocol.ToolCall) (protocol.Frame, bool) {
	if call == nil || call.Tool != protocol.DockerTool {
		return protocol.Frame{}, false
	}
	return execDockerToolWith(ctx, id, call, a.dockerManager())
}

func (a *Agent) dockerManager() dockerManager {
	if a.docker != nil {
		return a.docker
	}
	return newAgentDocker(a.opts.DockerSocket)
}

func execDockerToolWith(ctx context.Context, id string, call *protocol.ToolCall, mgr dockerManager) (protocol.Frame, bool) {
	if call == nil || call.Tool != protocol.DockerTool {
		return protocol.Frame{}, false
	}
	var req protocol.DockerManageRequest
	if err := decodeStrict(call.Args, &req); err != nil {
		return dockerFrame(id, false, "args_invalid", err.Error(), nil), true
	}
	if err := dockerctl.NormalizeManageRequest(&req); err != nil {
		return dockerErrorFrame(id, err), true
	}
	if mgr == nil {
		return dockerErrorFrame(id, dockerctl.Coded(protocol.CodeDockerUnavailable, "Docker 管理器未初始化")), true
	}
	actionCtx, cancel := dockerActionContext(ctx, req.Action)
	defer cancel()
	data, err := mgr.Do(actionCtx, req)
	if err != nil {
		return dockerErrorFrame(id, err), true
	}
	return dockerFrame(id, true, "", "", data), true
}

func dockerActionContext(ctx context.Context, action string) (context.Context, context.CancelFunc) {
	return context.WithTimeout(ctx, dockerctl.Timeout(action))
}

func dockerErrorFrame(id string, err error) protocol.Frame {
	code := dockerctl.CodeOf(err)
	if code == "" {
		if errors.Is(err, context.DeadlineExceeded) {
			code = protocol.CodeDockerTimeout
		} else {
			code = protocol.CodeDockerError
		}
	}
	return dockerFrame(id, false, code, err.Error(), nil)
}

func dockerFrame(id string, ok bool, code, msg string, data any) protocol.Frame {
	var raw []byte
	if data != nil {
		encoded, err := json.Marshal(data)
		if err != nil {
			ok, code, msg = false, "internal", err.Error()
		} else {
			raw = encoded
		}
	}
	return protocol.Frame{Type: protocol.TypeToolResult, ID: id, ToolResult: &protocol.ToolResult{
		OK: ok, Code: code, Msg: msg, Data: raw,
	}}
}

func (d *agentDocker) Do(ctx context.Context, req protocol.DockerManageRequest) (any, error) {
	switch req.Action {
	case protocol.DockerActionStatus, protocol.DockerActionHost, protocol.DockerActionHostInstall:
		return d.coreDo(ctx, req)
	case protocol.DockerActionPS, protocol.DockerActionInspect, protocol.DockerActionCreate,
		protocol.DockerActionRename, protocol.DockerActionStart, protocol.DockerActionStop,
		protocol.DockerActionRestart, protocol.DockerActionRemove, protocol.DockerActionLogs,
		protocol.DockerActionStats:
		return d.containerDo(ctx, req)
	case protocol.DockerActionImages, protocol.DockerActionPull, protocol.DockerActionPullStart,
		protocol.DockerActionPullStatus, protocol.DockerActionPullCancel,
		protocol.DockerActionImageRemove, protocol.DockerActionPrune,
		protocol.DockerActionImageTag, protocol.DockerActionImagePush,
		protocol.DockerActionPushStatus, protocol.DockerActionPushCancel,
		protocol.DockerActionImageSave, protocol.DockerActionImageLoad,
		protocol.DockerActionImageBuild, protocol.DockerActionBuildStatus,
		protocol.DockerActionBuildCancel:
		return d.imageDo(ctx, req)
	case protocol.DockerActionNetworks, protocol.DockerActionVolumes,
		protocol.DockerActionVolumeCreate, protocol.DockerActionVolumeRemove,
		protocol.DockerActionNetworkCreate, protocol.DockerActionNetworkRemove:
		return d.storageDo(ctx, req)
	case protocol.DockerActionCompose, protocol.DockerActionComposeSave,
		protocol.DockerActionComposeFile, protocol.DockerActionComposeApply,
		protocol.DockerActionComposeLogs, protocol.DockerActionComposeRemove,
		protocol.DockerActionComposeUp, protocol.DockerActionComposeDown:
		return d.composeDo(ctx, req)
	default:
		return nil, dockerctl.Coded(protocol.CodeDockerUnsupported, "不支持的 Docker 操作")
	}
}

// coreDo is status and host provisioning.
func (d *agentDocker) coreDo(ctx context.Context, req protocol.DockerManageRequest) (any, error) {
	switch req.Action {
	case protocol.DockerActionStatus:
		return d.client.Status(ctx)
	case protocol.DockerActionHost:
		return d.host.Status(ctx), nil
	default:
		return d.host.Start(ctx, req.Confirm)
	}
}

func (d *agentDocker) containerDo(ctx context.Context, req protocol.DockerManageRequest) (any, error) {
	switch req.Action {
	case protocol.DockerActionPS:
		return d.client.ListContainersPageState(ctx, req.All, req.Query, req.State, req.Limit, req.Offset)
	case protocol.DockerActionInspect:
		return d.client.InspectContainer(ctx, req.ID)
	case protocol.DockerActionStart, protocol.DockerActionStop, protocol.DockerActionRestart:
		return d.client.Lifecycle(ctx, req.Action, req.ID)
	case protocol.DockerActionRemove:
		return d.client.RemoveContainer(ctx, req.ID, req.Confirm, req.Force)
	case protocol.DockerActionLogs:
		return d.client.Logs(ctx, req.ID, req.Tail)
	case protocol.DockerActionStats:
		return d.cachedStats(ctx, req.ID)
	case protocol.DockerActionCreate:
		return d.create(ctx, req)
	default:
		return d.client.RenameUserContainer(ctx, req.ID, req.Name)
	}
}

func (d *agentDocker) storageDo(ctx context.Context, req protocol.DockerManageRequest) (any, error) {
	switch req.Action {
	case protocol.DockerActionNetworks:
		return d.client.ListNetworksPage(ctx, req.Query, req.Limit, req.Offset)
	case protocol.DockerActionVolumes:
		return d.client.ListVolumesPage(ctx, req.Query, req.Limit, req.Offset)
	case protocol.DockerActionVolumeCreate:
		return d.client.CreateVolume(ctx, req.Name)
	case protocol.DockerActionVolumeRemove:
		return d.client.RemoveVolume(ctx, req.ID, req.Confirm, req.Force)
	case protocol.DockerActionNetworkCreate:
		return d.client.CreateNetwork(ctx, req.Name, req.Driver)
	default:
		return d.client.RemoveNetwork(ctx, req.ID, req.Confirm)
	}
}

// imageDo is the image lifecycle half: tag/push/export/import/build.
func (d *agentDocker) imageDo(ctx context.Context, req protocol.DockerManageRequest) (any, error) {
	switch req.Action {
	case protocol.DockerActionImages:
		return d.client.ListImagesPage(ctx, req.Query, req.Limit, req.Offset)
	case protocol.DockerActionPull:
		return d.client.Pull(ctx, req.Reference)
	case protocol.DockerActionPullStart:
		return d.pulls.Start(ctx, req.Reference)
	case protocol.DockerActionPullStatus:
		return d.pulls.Status(), nil
	case protocol.DockerActionPullCancel:
		return d.pulls.Cancel()
	case protocol.DockerActionImageRemove:
		return d.client.RemoveImage(ctx, req.Reference, req.Confirm, req.Force)
	case protocol.DockerActionPrune:
		return d.client.Prune(ctx, req.Confirm)
	case protocol.DockerActionImageTag:
		return d.images.Tag(ctx, req.ID, req.Reference)
	case protocol.DockerActionImagePush:
		return d.pushes.Start(ctx, req.Reference, pushAuth(req))
	case protocol.DockerActionPushStatus:
		return d.pushes.Status(), nil
	case protocol.DockerActionPushCancel:
		return d.pushes.Cancel()
	case protocol.DockerActionImageSave:
		return d.images.Export(ctx, req.Reference)
	case protocol.DockerActionImageLoad:
		return d.images.Load(ctx, req.Path)
	case protocol.DockerActionImageBuild:
		return d.builds.Start(req.Path, req.Reference, req.Dockerfile)
	case protocol.DockerActionBuildStatus:
		return d.builds.Status(), nil
	default:
		return d.builds.Cancel()
	}
}

// pushAuth builds the credential for one push and drops it afterwards.
func pushAuth(req protocol.DockerManageRequest) *dockerctl.RegistryAuth {
	if req.Username == "" && req.Password == "" {
		return nil
	}
	return &dockerctl.RegistryAuth{Username: req.Username, Password: req.Password}
}

// composeDo is the file half of the compose surface; splitting it keeps Do
// inside the line budget.
func (d *agentDocker) composeDo(ctx context.Context, req protocol.DockerManageRequest) (any, error) {
	// The label-level verbs only need the engine client; the file verbs need the
	// manager, which a partially wired agent may not have.
	if req.Action == protocol.DockerActionComposeUp || req.Action == protocol.DockerActionComposeDown {
		return d.client.ComposeAction(ctx, req.Action, req.Project, req.Confirm)
	}
	if d.compose == nil {
		return nil, dockerctl.Coded(protocol.CodeDockerUnavailable, "Compose 文件管理未初始化")
	}
	switch req.Action {
	case protocol.DockerActionCompose:
		return d.compose.Projects(ctx)
	case protocol.DockerActionComposeSave:
		return d.compose.Save(ctx, req.Project, req.YAML, true)
	case protocol.DockerActionComposeFile:
		return d.compose.File(ctx, req.Project)
	case protocol.DockerActionComposeApply:
		return d.compose.Apply(ctx, req.Project)
	case protocol.DockerActionComposeLogs:
		return d.compose.Logs(ctx, req.Project, req.Tail)
	default:
		return d.compose.Remove(ctx, req.Project, req.Confirm, req.RemoveVolumes)
	}
}

func (d *agentDocker) create(ctx context.Context, req protocol.DockerManageRequest) (any, error) {
	if req.Spec == nil {
		return nil, dockerctl.Coded(protocol.CodeDockerRequestInvalid, "缺少容器创建参数")
	}
	return d.client.CreateUserContainer(ctx, *req.Spec, d.bindRoots())
}

// bindRoots are the only host trees a created container may mount from. The
// admin chose the image and the name, but one bind field must not turn into
// write access to /etc.
func (d *agentDocker) bindRoots() []string {
	layout := paths.Default()
	return []string{layout.WWW(), layout.Data()}
}

func (d *agentDocker) cachedStats(ctx context.Context, id string) (protocol.DockerStats, error) {
	now := d.now().UTC()
	d.mu.Lock()
	if cached, ok := d.stats[id]; ok && now.Sub(cached.at) < dockerStatsCacheTTL {
		d.mu.Unlock()
		return cached.value, nil
	}
	d.mu.Unlock()

	value, err := d.client.Stats(ctx, id)
	if err != nil {
		return protocol.DockerStats{}, err
	}
	d.mu.Lock()
	if d.stats == nil {
		d.stats = make(map[string]dockerStatsCache)
	}
	d.stats[id] = dockerStatsCache{at: now, value: value}
	d.mu.Unlock()
	return value, nil
}

// socketOrDefault keeps agent construction readable and makes the default
// explicit in tests.
func socketOrDefault(socket string) string {
	if strings.TrimSpace(socket) == "" {
		return dockerctl.DefaultSocket
	}
	return strings.TrimSpace(socket)
}
