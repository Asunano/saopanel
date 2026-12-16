package protocol

import "time"

// DockerTool is the one fixed agent tool for Docker management. The panel
// sends an action from a closed vocabulary plus a few bounded identifiers; it
// never sends a Docker CLI line, an argv, a socket path or an arbitrary API
// path.
const DockerTool = "docker.manage"

// Container labels the panel owns. An app installed with runtime: docker is
// allowed through the container allowlist because these labels prove who
// created it; a user label cannot claim them (the manifest validator rejects
// the saopanel.* prefix).
const (
	DockerLabelManaged = "saopanel.managed"
	DockerLabelApp     = "saopanel.app"
	DockerLabelVersion = "saopanel.version"
)

// Docker management actions.
const (
	DockerActionStatus  = "status"
	DockerActionPS      = "ps"
	DockerActionInspect = "inspect"
	// Host actions provision the machine itself. They are not AI tools: an
	// operator clicks them, because installing a package manager package is a
	// far larger change than starting a container.
	DockerActionHost          = "host"
	DockerActionHostInstall   = "host_install"
	DockerActionHostMirror    = "host_mirror"
	DockerActionHostUninstall = "host_uninstall"
	DockerActionCreate        = "create"
	DockerActionRename        = "rename"
	DockerActionStart         = "start"
	DockerActionStop          = "stop"
	DockerActionRestart       = "restart"
	DockerActionRemove        = "rm"
	DockerActionLogs          = "logs"
	DockerActionStats         = "stats"
	DockerActionImages        = "images"
	DockerActionPull          = "pull"
	// The async pull: start returns at once, status is polled, cancel stops the
	// stream. A 2GB image must not have to fit inside one HTTP request.
	DockerActionPullStart   = "pull.start"
	DockerActionPullStatus  = "pull.status"
	DockerActionPullCancel  = "pull.cancel"
	DockerActionImageRemove = "image_rm"
	// Prune is the dangling-image prune. The four object prunes below are
	// separate actions because each one targets a different daemon endpoint and
	// a different blast radius.
	DockerActionPrune           = "prune"
	DockerActionPruneContainers = "prune.containers"
	DockerActionPruneVolumes    = "prune.volumes"
	DockerActionPruneNetworks   = "prune.networks"
	DockerActionPruneBuildCache = "prune.build_cache"
	DockerActionNetworks        = "networks"
	DockerActionCompose         = "compose"
	DockerActionComposeUp       = "compose.up"
	DockerActionComposeDown     = "compose.down"
)

// Docker error codes cross the panel/agent link and are returned by the HTTP
// layer. They are stable strings, not daemon messages.
const (
	CodeDockerDisabled          = "docker_disabled"
	CodeDockerUnavailable       = "docker_unavailable"
	CodeDockerAdminRequired     = "docker_admin_required"
	CodeDockerRootRequired      = "docker_root_required"
	CodeDockerRequestInvalid    = "docker_request_invalid"
	CodeDockerContainerInvalid  = "docker_container_invalid"
	CodeDockerContainerNotFound = "docker_container_not_found"
	CodeDockerImageInvalid      = "docker_image_invalid"
	CodeDockerImageNotFound     = "docker_image_not_found"
	CodeDockerBackupInvalid     = "docker_backup_invalid"
	CodeDockerBackupNotFound    = "docker_backup_not_found"
	CodeDockerBackupConflict    = "docker_backup_conflict"
	CodeDockerBackupEncrypted   = "docker_backup_encrypted"
	CodeDockerComposeInvalid    = "docker_compose_invalid"
	CodeDockerComposeNotFound   = "docker_compose_not_found"
	CodeDockerNetworkNotFound   = "docker_network_not_found"
	CodeDockerConfirmInvalid    = "docker_confirm_invalid"
	CodeDockerNotAllowed        = "permission_denied"
	CodeDockerConflict          = "docker_conflict"
	CodeDockerUnsupported       = "docker_unsupported"
	CodeDockerTimeout           = "docker_timeout"
	CodeDockerNodeOffline       = "node_offline"
	CodeDockerError             = "docker_error"
)

// DockerManageRequest is the complete wire shape. Dockerctl normalization
// rejects fields that do not belong to the selected action.
type DockerManageRequest struct {
	Action    string `json:"action"`
	ID        string `json:"id,omitempty"`
	Name      string `json:"name,omitempty"`
	Project   string `json:"project,omitempty"`
	Reference string `json:"reference,omitempty"`
	Tail      int    `json:"tail,omitempty"`
	// Timestamps asks Docker to prefix every log line with its RFC3339Nano
	// timestamp. It travels on logs and logs.stream.
	Timestamps bool   `json:"timestamps,omitempty"`
	All        bool   `json:"all,omitempty"`
	Query      string `json:"q,omitempty"`
	State      string `json:"state,omitempty"`
	Limit      int    `json:"limit,omitempty"`
	Offset     int    `json:"offset,omitempty"`
	Confirm    string `json:"confirm,omitempty"`
	Force      bool   `json:"force,omitempty"`
	Driver     string `json:"driver,omitempty"`
	// YAML is a compose file body. It is bounded by the HTTP layer and parsed
	// by the agent before anything is written.
	YAML string `json:"yaml,omitempty"`
	// Path is a file on the node (an uploaded build context or image archive).
	// The agent validates it against its own directories.
	Path string `json:"path,omitempty"`
	// Dockerfile is a file name inside the extracted build context.
	Dockerfile string `json:"dockerfile,omitempty"`
	// Registry credentials. They exist only for one push and are never logged.
	Username      string            `json:"username,omitempty"`
	Password      string            `json:"password,omitempty"`
	RemoveVolumes bool              `json:"remove_volumes,omitempty"`
	Spec          *DockerCreateSpec `json:"spec,omitempty"`
	// Up is the compose save switch: nil keeps the historical "save and start"
	// behaviour, false stores the file only, true is the same as nil. It travels
	// only on compose.save.
	Up *bool `json:"up,omitempty"`
	// ProjectDir is the optional custom Compose project directory. Empty means
	// the default root; a custom value is validated by dockerctl and again by
	// the agent, then persisted in the agent database. It travels only on
	// compose.save.
	ProjectDir string `json:"project_dir,omitempty"`
	// Pull asks compose.save to run `compose pull` before `up`. It is ignored
	// for a save-only request: pull belongs to the start path. It travels only
	// on compose.save.
	Pull bool `json:"pull,omitempty"`
	// Host mirror configuration (host_mirror) and the engine uninstall switch
	// (host_uninstall). They travel only on those two actions.
	RegistryMirrors    []string `json:"registry_mirrors,omitempty"`
	InsecureRegistries []string `json:"insecure_registries,omitempty"`
	HTTPProxy          string   `json:"http_proxy,omitempty"`
	HTTPSProxy         string   `json:"https_proxy,omitempty"`
	NoProxy            string   `json:"no_proxy,omitempty"`
	// Env is the optional .env body saved next to compose.yaml (compose.save).
	// It is bounded by dockerctl (64 KiB) and never audited.
	Env string `json:"env,omitempty"`
	// IDs is the comma separated container list of stats_batch. It is bounded
	// by dockerctl (64 entries) before any daemon call.
	IDs string `json:"ids,omitempty"`
	// RegistryID names a saved panel registry on a push. The panel replaces it
	// with the decrypted username/password before forwarding; the agent never
	// sees the id and never persists the secret.
	RegistryID string `json:"registry_id,omitempty"`
	// ServiceAction is the host service verb (start/stop/restart). It travels
	// only on host.service.
	ServiceAction string `json:"service_action,omitempty"`
	// KeepData is a pointer so an omitted field is distinguishable from an
	// explicit false: the uninstall deletes /var/lib/docker only when the caller
	// asked for it. Nil means keep.
	KeepData *bool `json:"keep_data,omitempty"`
}

// DockerCreateResult reports the container the panel just created and started.
// P11 adds the effective bind root, the binds actually handed to the daemon and
// the directories the agent created for relative sources. All three are
// additive and omitted by older paths.
type DockerCreateResult struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Image   string `json:"image"`
	Started bool   `json:"started"`
	Warning string `json:"warning,omitempty"`
	// BindRoot is the effective root relative sources resolved against, even
	// when the request carried no binds.
	BindRoot string `json:"bind_root,omitempty"`
	// ResolvedBinds is the daemon-ready mount list after relative sources were
	// turned into absolute paths.
	ResolvedBinds []string `json:"resolved_binds,omitempty"`
	// CreatedDirs lists only the directories this call created (0755, never
	// chowned). It stays empty when no relative bind needed a directory.
	CreatedDirs []string `json:"created_dirs,omitempty"`
}

// DockerRenameResult reports a renamed container.
type DockerRenameResult struct {
	ID   string `json:"id"`
	From string `json:"from"`
	To   string `json:"to"`
}

// DockerStatus is GET /api/docker/status. The panel fills Enabled, Socket,
// NodeID and the reason fields; the agent supplies the runtime half.
type DockerStatus struct {
	Enabled           bool   `json:"enabled"`
	Available         bool   `json:"available"`
	Version           string `json:"version,omitempty"`
	APIVersion        string `json:"api_version,omitempty"`
	ContainersTotal   int    `json:"containers_total"`
	ContainersRunning int    `json:"containers_running"`
	Images            int    `json:"images"`
	ComposeProjects   int    `json:"compose_projects"`
	Socket            string `json:"socket,omitempty"`
	NodeID            string `json:"node_id,omitempty"`
	ReasonCode        string `json:"reason_code,omitempty"`
	Reason            string `json:"reason,omitempty"`
}

// DockerRuntimeStatus is the agent's status answer. Socket is the endpoint the
// agent actually dials, which is the one the page must report: docker.socket in
// panel.yaml is only a hint for the same value on a co-located node.
type DockerRuntimeStatus struct {
	Version           string `json:"version"`
	APIVersion        string `json:"api_version"`
	ContainersTotal   int    `json:"containers_total"`
	ContainersRunning int    `json:"containers_running"`
	Images            int    `json:"images"`
	ComposeProjects   int    `json:"compose_projects"`
	Socket            string `json:"socket,omitempty"`
}

// DockerContainerAction reports a successful lifecycle action.
type DockerContainerAction struct {
	ID     string `json:"id"`
	Name   string `json:"name,omitempty"`
	Action string `json:"action"`
}

// DockerRemoveResult reports a removed container.
type DockerRemoveResult struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	Removed        bool   `json:"removed"`
	RemovedVolumes bool   `json:"removed_volumes,omitempty"`
}

// DockerLogs is the bounded combined stdout/stderr log view.
type DockerLogs struct {
	Container string `json:"container"`
	Logs      string `json:"logs"`
	Bytes     int    `json:"bytes"`
	Truncated bool   `json:"truncated"`
}

// DockerStats is one point-in-time stats sample.
type DockerStats struct {
	ContainerID   string    `json:"container_id"`
	Name          string    `json:"name,omitempty"`
	CPUPercent    float64   `json:"cpu_percent"`
	MemoryUsage   int64     `json:"memory_usage"`
	MemoryLimit   int64     `json:"memory_limit"`
	MemoryPercent float64   `json:"memory_percent"`
	PIDs          int       `json:"pids"`
	NetworkRX     int64     `json:"network_rx"`
	NetworkTX     int64     `json:"network_tx"`
	BlockRead     int64     `json:"block_read"`
	BlockWrite    int64     `json:"block_write"`
	ReadAt        time.Time `json:"read_at"`
}

// DockerImage is one image row.
type DockerImage struct {
	ID          string   `json:"id"`
	RepoTags    []string `json:"repo_tags,omitempty"`
	RepoDigests []string `json:"repo_digests,omitempty"`
	Created     int64    `json:"created,omitempty"`
	Size        int64    `json:"size"`
	SharedSize  int64    `json:"shared_size,omitempty"`
	Containers  int      `json:"containers"`
	// UsedBy is the bounded, sorted list of container names using this image.
	// Containers stays the count for older clients.
	UsedBy []string `json:"used_by,omitempty"`
}

// DockerImageList is GET /api/docker/images.
type DockerImageList struct {
	Images  []DockerImage `json:"images"`
	Count   int           `json:"count"`
	Total   int           `json:"total"`
	Limit   int           `json:"limit,omitempty"`
	Offset  int           `json:"offset,omitempty"`
	HasMore bool          `json:"has_more"`
}

// DockerImageRemoveResult reports removed image tags/IDs.
type DockerImageRemoveResult struct {
	Reference string   `json:"reference"`
	Deleted   []string `json:"deleted"`
}

// DockerPruneResult reports reclaimed image layers. Confirm is checked before
// the daemon is called and is never echoed.
type DockerPruneResult struct {
	Deleted        []string `json:"deleted"`
	SpaceReclaimed int64    `json:"space_reclaimed"`
}

// DockerHostStatus is what the page needs to tell "Docker is missing" apart from
// "Docker is installed but the daemon is down". It is answerable while the
// module is disabled: a host without Docker is exactly when the operator needs
// the install button.
type DockerHostStatus struct {
	Installed     bool   `json:"installed"`
	ClientVersion string `json:"client_version,omitempty"`
	ServerVersion string `json:"server_version,omitempty"`
	DaemonRunning bool   `json:"daemon_running"`
	// The init-system service is separate from the CLI/daemon: a host may have
	// the unit but a stopped daemon. ServiceManaged is false when no supported
	// init system answered; ServiceState is running/stopped for the UI.
	ServiceName    string              `json:"service_name,omitempty"`
	ServiceManaged bool                `json:"service_managed,omitempty"`
	CanControl     bool                `json:"can_control,omitempty"`
	ServiceState   string              `json:"service_state,omitempty"`
	Socket         string              `json:"socket,omitempty"`
	SocketPresent  bool                `json:"socket_present"`
	Init           string              `json:"init,omitempty"`
	PackageManager string              `json:"package_manager,omitempty"`
	ComposeVersion string              `json:"compose_version,omitempty"`
	Install        *DockerInstallState `json:"install,omitempty"`
	// Engine is the daemon's own `docker info` projection, present only while
	// the daemon answers. Mirrors and the proxy mirror /etc/docker/daemon.json;
	// they are readable before Docker exists, which is what makes the settings
	// page useful on a fresh host.
	Engine      *DockerEngineInfo `json:"engine,omitempty"`
	EngineError string            `json:"engine_error,omitempty"`
	// Flat copies of the engine sample. The nested Engine is what a page reads;
	// the flat fields keep the older "host status has the version" shape usable
	// by a client that only knows DockerHostStatus.
	APIVersion         string             `json:"api_version,omitempty"`
	StorageDriver      string             `json:"storage_driver,omitempty"`
	RootDir            string             `json:"root_dir,omitempty"`
	Containers         int                `json:"containers,omitempty"`
	ContainersRunning  int                `json:"containers_running,omitempty"`
	Images             int                `json:"images,omitempty"`
	Volumes            int                `json:"volumes,omitempty"`
	Networks           int                `json:"networks,omitempty"`
	SystemDF           *DockerSystemDF    `json:"system_df,omitempty"`
	SystemDFError      string             `json:"system_df_error,omitempty"`
	DaemonConfig       string             `json:"daemon_config,omitempty"`
	DaemonConfigError  string             `json:"daemon_config_error,omitempty"`
	Mirrors            []string           `json:"mirrors,omitempty"`
	InsecureRegistries []string           `json:"insecure_registries,omitempty"`
	Proxy              *DockerProxyConfig `json:"proxy,omitempty"`
}

// DockerInstallState is the progress of one host install. Steps carry the tail
// of their own output so a failure explains itself without a journalctl trip.
type DockerInstallState struct {
	Running    bool                `json:"running"`
	StartedAt  int64               `json:"started_at,omitempty"`
	FinishedAt int64               `json:"finished_at,omitempty"`
	Failed     bool                `json:"failed"`
	Error      string              `json:"error,omitempty"`
	Steps      []DockerInstallStep `json:"steps,omitempty"`
}

// DockerInstallStep states.
const (
	DockerStepPending = "pending"
	DockerStepRunning = "running"
	DockerStepDone    = "done"
	DockerStepFailed  = "failed"
	DockerStepSkipped = "skipped"
)

// DockerInstallStep is one fixed command in the install plan.
type DockerInstallStep struct {
	Title  string `json:"title"`
	State  string `json:"state"`
	Output string `json:"output,omitempty"`
}
