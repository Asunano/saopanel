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

	"saopanel/internal/core/store"
	"saopanel/internal/dockerctl"
	"saopanel/internal/paths"
	"saopanel/pkg/protocol"
)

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
	imports *backupImportManager // P12-3 staging (docker/imports)
	now     func() time.Time
	// statsBatchFn is the batch sampler seam: production points at the client,
	// a test replaces it to prove the cache without a daemon.
	statsBatchFn func(context.Context, []string) (protocol.DockerStatsBatch, error)
	// backupVersion is the build string written into a bundle's manifest.
	backupVersion string

	mu      sync.Mutex
	stats   map[string]dockerStatsCache
	batches map[string]dockerStatsBatchCache
}

type dockerStatsCache struct {
	at    time.Time
	value protocol.DockerStats
}

type dockerStatsBatchCache struct {
	at    time.Time
	value protocol.DockerStatsBatch
}

// newAgentDocker keeps the historical constructor for callers that have no
// node database; the agent uses newAgentDockerWithDB so Compose project
// directories can be persisted.
func newAgentDocker(root, socket string) *agentDocker {
	return newAgentDockerWithDB(root, socket, nil)
}

func newAgentDockerWithDB(root, socket string, db *store.DB) *agentDocker {
	client := dockerctl.NewClient(dockerctl.Options{Socket: socket})
	images := newImageManager(root, client)
	compose := newComposeManager(root, client)
	compose.dirs = newComposeProjectDirs(db)
	host := newDockerInstaller(socket)
	// The host card reports the daemon's own info; the installer only owns the
	// package-manager half, so the client is handed in once.
	host.info = client
	return &agentDocker{
		client:       client,
		host:         host,
		pulls:        newPullManager(client),
		pushes:       newPushManager(client),
		images:       images,
		builds:       newBuildManager(images),
		compose:      compose,
		imports:      newNodeBackupImportManager(root),
		now:          time.Now,
		stats:        make(map[string]dockerStatsCache),
		batches:      make(map[string]dockerStatsBatchCache),
		statsBatchFn: client.StatsBatch,
	}
}

func (a *Agent) execDockerTool(ctx context.Context, id string, call *protocol.ToolCall) (protocol.Frame, bool) {
	if call == nil || call.Tool != protocol.DockerTool {
		return protocol.Frame{}, false
	}
	return execDockerToolWith(ctx, id, call, a.dockerManager())
}

func (a *Agent) dockerManager() dockerManager {
	mgr := a.docker
	if mgr == nil {
		mgr = newAgentDockerWithDB(agentRoot(a.opts), a.opts.DockerSocket, a.opts.DB)
	}
	if mgr.backupVersion == "" {
		mgr.backupVersion = a.opts.Version
	}
	return mgr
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
	actionCtx, cancel := dockerActionContext(ctx, dockerBudgetAction(req), req.ServiceAction)
	defer cancel()
	data, err := mgr.Do(actionCtx, req)
	if err != nil {
		return dockerErrorFrame(id, err), true
	}
	return dockerFrame(id, true, "", "", data), true
}

func dockerActionContext(ctx context.Context, action string,
	verb ...string) (context.Context, context.CancelFunc) {
	return context.WithTimeout(ctx, dockerctl.Timeout(action, verb...))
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
	case protocol.DockerActionStatus, protocol.DockerActionHost, protocol.DockerActionHostInstall,
		protocol.DockerActionHostMirror, protocol.DockerActionHostUninstall,
		protocol.DockerActionHostService:
		return d.coreDo(ctx, req)
	case protocol.DockerActionPS, protocol.DockerActionInspect, protocol.DockerActionCreate,
		protocol.DockerActionRename, protocol.DockerActionStart, protocol.DockerActionStop,
		protocol.DockerActionRestart, protocol.DockerActionRemove, protocol.DockerActionLogs,
		protocol.DockerActionStats, protocol.DockerActionStatsBatch, protocol.DockerActionPruneContainers:
		return d.containerDo(ctx, req)
	case protocol.DockerActionImages, protocol.DockerActionPull, protocol.DockerActionPullStart,
		protocol.DockerActionPullStatus, protocol.DockerActionPullCancel,
		protocol.DockerActionImageRemove, protocol.DockerActionPrune,
		protocol.DockerActionImageTag, protocol.DockerActionImagePush,
		protocol.DockerActionPushStatus, protocol.DockerActionPushCancel,
		protocol.DockerActionImageSave, protocol.DockerActionImageLoad,
		protocol.DockerActionImageBuild, protocol.DockerActionBuildStatus,
		protocol.DockerActionBuildCancel, protocol.DockerActionPruneBuildCache:
		return d.imageDo(ctx, req)
	case protocol.DockerActionNetworks, protocol.DockerActionVolumes,
		protocol.DockerActionVolumeCreate, protocol.DockerActionVolumeRemove,
		protocol.DockerActionNetworkCreate, protocol.DockerActionNetworkRemove,
		protocol.DockerActionPruneVolumes, protocol.DockerActionPruneNetworks:
		return d.storageDo(ctx, req)
	case protocol.DockerActionCompose, protocol.DockerActionComposeSave,
		protocol.DockerActionComposeFile, protocol.DockerActionComposeApply,
		protocol.DockerActionComposeLogs, protocol.DockerActionComposeRemove,
		protocol.DockerActionComposeUp, protocol.DockerActionComposeDown,
		protocol.DockerActionComposePull, protocol.DockerActionComposeRebuild,
		protocol.DockerActionComposeRestart, protocol.DockerActionComposeBackup,
		protocol.DockerActionComposeStorage:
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
	case protocol.DockerActionHostMirror:
		return d.host.ApplyMirror(ctx, mirrorConfigOf(req))
	case protocol.DockerActionHostUninstall:
		return d.host.Uninstall(ctx, req.Confirm, dockerUninstallKeepData(req.KeepData))
	case protocol.DockerActionHostService:
		return d.host.Service(ctx, req.ServiceAction, req.Confirm)
	default:
		return d.host.StartWithMirror(ctx, req.Confirm, installMirrorOf(req))
	}
}

// LogsStream is the follow half of the logs read. It is not a Do action: a
// long-lived response cannot be a JSON frame, so the HTTP handler owns it.
// since is the optional resume cursor (daemon RFC3339Nano or Unix seconds).
func (d *agentDocker) LogsStream(ctx context.Context, id string, tail int,
	timestamps, follow bool, since string) (dockerLogStream, error) {
	return d.client.LogsStream(ctx, id, tail, timestamps, follow, since)
}

func (d *agentDocker) containerDo(ctx context.Context, req protocol.DockerManageRequest) (any, error) {
	switch req.Action {
	case protocol.DockerActionPS:
		return d.client.ListContainersPageState(ctx, req.All, req.Query, req.State, req.Limit, req.Offset)
	case protocol.DockerActionInspect:
		return d.client.InspectContainer(ctx, req.ID)
	case protocol.DockerActionStart, protocol.DockerActionStop, protocol.DockerActionRestart:
		data, err := d.client.Lifecycle(ctx, req.Action, req.ID)
		d.invalidateAfter(err)
		return data, err
	case protocol.DockerActionRemove:
		data, err := d.client.RemoveContainer(ctx, req.ID, req.Confirm, req.Force, req.RemoveVolumes)
		d.invalidateAfter(err)
		return data, err
	case protocol.DockerActionLogs:
		return d.client.Logs(ctx, req.ID, req.Tail, req.Timestamps)
	case protocol.DockerActionStats:
		return d.cachedStats(ctx, req.ID)
	case protocol.DockerActionStatsBatch:
		return d.cachedStatsBatch(ctx, req)
	case protocol.DockerActionCreate:
		data, err := d.create(ctx, req)
		d.invalidateAfter(err)
		return data, err
	case protocol.DockerActionPruneContainers:
		return d.client.PruneContainers(ctx, req.Confirm)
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
	case protocol.DockerActionPruneVolumes:
		return d.client.PruneVolumes(ctx, req.Confirm, req.All)
	case protocol.DockerActionPruneNetworks:
		return d.client.PruneNetworks(ctx, req.Confirm)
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
		return d.client.PullWithAuth(ctx, req.Reference, registryAuthOf(req), nil)
	case protocol.DockerActionPullStart:
		return d.pulls.StartWithAuth(ctx, req.Reference, registryAuthOf(req))
	case protocol.DockerActionPullStatus:
		return d.pulls.Status(), nil
	case protocol.DockerActionPullCancel:
		return d.pulls.Cancel()
	case protocol.DockerActionImageRemove:
		return d.client.RemoveImage(ctx, req.Reference, req.Confirm, req.Force)
	case protocol.DockerActionPrune:
		return d.client.Prune(ctx, req.Confirm)
	case protocol.DockerActionPruneBuildCache:
		return d.client.PruneBuildCache(ctx, req.Confirm)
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

// composeDo is the file half of the compose surface; the member verbs, their
// stored-project fallback and the budget helper live in docker_tool_helpers.go.
func (d *agentDocker) composeDo(ctx context.Context, req protocol.DockerManageRequest) (any, error) {
	// The label-level verbs only need the engine client; the file verbs need the
	// manager, which a partially wired agent may not have.
	if req.Action == protocol.DockerActionComposeUp || req.Action == protocol.DockerActionComposeDown {
		return d.composeMemberAction(ctx, req)
	}
	if d.compose == nil {
		return nil, dockerctl.Coded(protocol.CodeDockerUnavailable, "Compose 文件管理未初始化")
	}
	switch req.Action {
	case protocol.DockerActionCompose:
		return d.compose.Projects(ctx)
	case protocol.DockerActionComposeSave:
		// up is optional: absent keeps the historical save-and-start, false is
		// the save-only button. Apply is the separate "start the stored file".
		// pull only runs as part of a start request.
		return d.compose.SaveProject(ctx, composeSaveOptions{
			Project: req.Project, ProjectDir: req.ProjectDir, Body: req.YAML,
			Env: req.Env, Start: req.Up == nil || *req.Up, Pull: req.Pull,
		})
	case protocol.DockerActionComposeStorage:
		return d.compose.Storage(), nil
	case protocol.DockerActionComposeFile:
		return d.compose.File(ctx, req.Project)
	case protocol.DockerActionComposeApply:
		return d.compose.Apply(ctx, req.Project)
	case protocol.DockerActionComposeLogs:
		return d.compose.Logs(ctx, req.Project, req.Tail)
	case protocol.DockerActionComposePull:
		return d.compose.Pull(ctx, req.Project)
	case protocol.DockerActionComposeRebuild:
		return d.compose.Rebuild(ctx, req.Project, req.Confirm)
	case protocol.DockerActionComposeRestart:
		return d.compose.Restart(ctx, req.Project)
	case protocol.DockerActionComposeBackup:
		return d.compose.Backup(ctx, req.Project)
	default:
		return d.compose.Remove(ctx, req.Project, req.Confirm, req.RemoveVolumes)
	}
}

func (d *agentDocker) create(ctx context.Context, req protocol.DockerManageRequest) (any, error) {
	if req.Spec == nil {
		return nil, dockerctl.Coded(protocol.CodeDockerRequestInvalid, "缺少容器创建参数")
	}
	// Normalize here rather than only inside the client: the default bind root
	// is derived from the resolved name, which may have been generated above.
	spec := *req.Spec
	if err := dockerctl.NormalizeCreateSpec(&spec); err != nil {
		return nil, err
	}
	root, err := createBindRoot(spec)
	if err != nil {
		return nil, err
	}
	return d.client.CreateUserContainer(ctx, spec, d.bindRoots(), root)
}

// bindRoots are the only host trees a created container may mount from. The
// admin chose the image and the name, but one bind field must not turn into
// write access to /etc.
func (d *agentDocker) bindRoots() []string {
	layout := paths.Default()
	return []string{layout.WWW(), layout.Data()}
}

// socketOrDefault keeps agent construction readable and makes the default
// explicit in tests.
func socketOrDefault(socket string) string {
	if strings.TrimSpace(socket) == "" {
		return dockerctl.DefaultSocket
	}
	return strings.TrimSpace(socket)
}
