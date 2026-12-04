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
	client *dockerctl.Client
	host   *dockerInstaller
	pulls  *pullManager
	now    func() time.Time

	mu    sync.Mutex
	stats map[string]dockerStatsCache
}

type dockerStatsCache struct {
	at    time.Time
	value protocol.DockerStats
}

func newAgentDocker(socket string) *agentDocker {
	client := dockerctl.NewClient(dockerctl.Options{Socket: socket})
	return &agentDocker{
		client: client,
		host:   newDockerInstaller(socket),
		pulls:  newPullManager(client),
		now:    time.Now,
		stats:  make(map[string]dockerStatsCache),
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
	case protocol.DockerActionStatus:
		return d.client.Status(ctx)
	case protocol.DockerActionHost:
		return d.host.Status(ctx), nil
	case protocol.DockerActionHostInstall:
		return d.host.Start(ctx, req.Confirm)
	case protocol.DockerActionPS:
		return d.client.ListContainersPageState(ctx, req.All, req.Query, req.State, req.Limit, req.Offset)
	case protocol.DockerActionInspect:
		return d.client.InspectContainer(ctx, req.ID)
	case protocol.DockerActionCreate:
		return d.create(ctx, req)
	case protocol.DockerActionRename:
		return d.client.RenameUserContainer(ctx, req.ID, req.Name)
	case protocol.DockerActionStart, protocol.DockerActionStop, protocol.DockerActionRestart:
		return d.client.Lifecycle(ctx, req.Action, req.ID)
	case protocol.DockerActionRemove:
		return d.client.RemoveContainer(ctx, req.ID, req.Confirm, req.Force)
	case protocol.DockerActionLogs:
		return d.client.Logs(ctx, req.ID, req.Tail)
	case protocol.DockerActionStats:
		return d.cachedStats(ctx, req.ID)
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
	case protocol.DockerActionNetworkRemove:
		return d.client.RemoveNetwork(ctx, req.ID, req.Confirm)
	case protocol.DockerActionCompose:
		return d.client.ComposeProjects(ctx)
	case protocol.DockerActionComposeUp, protocol.DockerActionComposeDown:
		return d.client.ComposeAction(ctx, req.Action, req.Project, req.Confirm)
	default:
		return nil, dockerctl.Coded(protocol.CodeDockerUnsupported, "不支持的 Docker 操作")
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
