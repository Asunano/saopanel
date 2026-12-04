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
	DockerActionHost        = "host"
	DockerActionHostInstall = "host_install"
	DockerActionCreate      = "create"
	DockerActionRename      = "rename"
	DockerActionStart       = "start"
	DockerActionStop        = "stop"
	DockerActionRestart     = "restart"
	DockerActionRemove      = "rm"
	DockerActionLogs        = "logs"
	DockerActionStats       = "stats"
	DockerActionImages      = "images"
	DockerActionPull        = "pull"
	// The async pull: start returns at once, status is polled, cancel stops the
	// stream. A 2GB image must not have to fit inside one HTTP request.
	DockerActionPullStart   = "pull.start"
	DockerActionPullStatus  = "pull.status"
	DockerActionPullCancel  = "pull.cancel"
	DockerActionImageRemove = "image_rm"
	DockerActionPrune       = "prune"
	DockerActionNetworks    = "networks"
	DockerActionCompose     = "compose"
	DockerActionComposeUp   = "compose.up"
	DockerActionComposeDown = "compose.down"
)

// Docker error codes cross the panel/agent link and are returned by the HTTP
// layer. They are stable strings, not daemon messages.
const (
	CodeDockerDisabled          = "docker_disabled"
	CodeDockerUnavailable       = "docker_unavailable"
	CodeDockerAdminRequired     = "docker_admin_required"
	CodeDockerRequestInvalid    = "docker_request_invalid"
	CodeDockerContainerInvalid  = "docker_container_invalid"
	CodeDockerContainerNotFound = "docker_container_not_found"
	CodeDockerImageInvalid      = "docker_image_invalid"
	CodeDockerImageNotFound     = "docker_image_not_found"
	CodeDockerComposeInvalid    = "docker_compose_invalid"
	CodeDockerComposeNotFound   = "docker_compose_not_found"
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
	Action    string            `json:"action"`
	ID        string            `json:"id,omitempty"`
	Name      string            `json:"name,omitempty"`
	Project   string            `json:"project,omitempty"`
	Reference string            `json:"reference,omitempty"`
	Tail      int               `json:"tail,omitempty"`
	All       bool              `json:"all,omitempty"`
	Query     string            `json:"q,omitempty"`
	State     string            `json:"state,omitempty"`
	Limit     int               `json:"limit,omitempty"`
	Offset    int               `json:"offset,omitempty"`
	Confirm   string            `json:"confirm,omitempty"`
	Force     bool              `json:"force,omitempty"`
	Driver    string            `json:"driver,omitempty"`
	Spec      *DockerCreateSpec `json:"spec,omitempty"`
}

// DockerCreateSpec is the closed create vocabulary. It can express a published
// port, an environment list, named volumes and binds inside the panel's own
// tree, a restart policy and an argv override. Privileged mode, host
// networking, capabilities and arbitrary HostConfig are not expressible.
type DockerCreateSpec struct {
	Image   string   `json:"image"`
	Name    string   `json:"name,omitempty"`
	Ports   []string `json:"ports,omitempty"`
	Env     []string `json:"env,omitempty"`
	Binds   []string `json:"binds,omitempty"`
	Restart string   `json:"restart,omitempty"`
	Cmd     []string `json:"cmd,omitempty"`
}

// DockerCreateResult reports the container the panel just created and started.
type DockerCreateResult struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Image   string `json:"image"`
	Started bool   `json:"started"`
	Warning string `json:"warning,omitempty"`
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

// DockerPort is one published or exposed container port.
type DockerPort struct {
	IP          string `json:"ip,omitempty"`
	PrivatePort int    `json:"private_port"`
	PublicPort  int    `json:"public_port,omitempty"`
	Type        string `json:"type"`
}

// DockerContainer is the list/detail projection. Environment variables and
// daemon-internal fields are deliberately absent.
type DockerContainer struct {
	ID                 string       `json:"id"`
	Name               string       `json:"name"`
	Names              []string     `json:"names,omitempty"`
	Image              string       `json:"image"`
	ImageID            string       `json:"image_id,omitempty"`
	Command            string       `json:"command,omitempty"`
	Created            int64        `json:"created,omitempty"`
	State              string       `json:"state"`
	Status             string       `json:"status,omitempty"`
	Health             string       `json:"health,omitempty"`
	RestartCount       int          `json:"restart_count,omitempty"`
	Platform           string       `json:"platform,omitempty"`
	Ports              []DockerPort `json:"ports,omitempty"`
	ComposeProject     string       `json:"compose_project,omitempty"`
	ComposeService     string       `json:"compose_service,omitempty"`
	ComposeWorkingDir  string       `json:"compose_working_dir,omitempty"`
	ComposeConfigFiles []string     `json:"compose_config_files,omitempty"`
	Managed            bool         `json:"managed"`
	AppID              string       `json:"app_id,omitempty"`
	AppVersion         string       `json:"app_version,omitempty"`
}

// DockerContainerList is GET /api/docker/containers.
type DockerContainerList struct {
	Containers []DockerContainer `json:"containers"`
	Count      int               `json:"count"`
	Total      int               `json:"total"`
	Limit      int               `json:"limit,omitempty"`
	Offset     int               `json:"offset,omitempty"`
	HasMore    bool              `json:"has_more"`
}

// DockerMount is one host/volume mount from a safe inspect projection.
type DockerMount struct {
	Type        string `json:"type"`
	Name        string `json:"name,omitempty"`
	Source      string `json:"source,omitempty"`
	Destination string `json:"destination"`
	Mode        string `json:"mode,omitempty"`
	RW          bool   `json:"rw"`
}

// DockerContainerDetail is the safe inspect projection.
type DockerContainerDetail struct {
	DockerContainer
	Entrypoint      []string      `json:"entrypoint,omitempty"`
	Cmd             []string      `json:"cmd,omitempty"`
	RestartPolicy   string        `json:"restart_policy,omitempty"`
	RestartMaxRetry int           `json:"restart_max_retry,omitempty"`
	Mounts          []DockerMount `json:"mounts,omitempty"`
	Networks        []string      `json:"networks,omitempty"`
	User            string        `json:"user,omitempty"`
	PID             int           `json:"pid,omitempty"`
	ExitCode        int           `json:"exit_code,omitempty"`
	StartedAt       string        `json:"started_at,omitempty"`
	FinishedAt      string        `json:"finished_at,omitempty"`
}

// DockerContainerAction reports a successful lifecycle action.
type DockerContainerAction struct {
	ID     string `json:"id"`
	Name   string `json:"name,omitempty"`
	Action string `json:"action"`
}

// DockerRemoveResult reports a removed container.
type DockerRemoveResult struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Removed bool   `json:"removed"`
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

// DockerNetwork is one Docker network with attached container names.
type DockerNetwork struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	Driver     string   `json:"driver"`
	Scope      string   `json:"scope,omitempty"`
	Internal   bool     `json:"internal"`
	Attachable bool     `json:"attachable"`
	Containers []string `json:"containers,omitempty"`
}

// DockerNetworkList is GET /api/docker/networks.
type DockerNetworkList struct {
	Networks []DockerNetwork `json:"networks"`
	Count    int             `json:"count"`
	Total    int             `json:"total"`
	Limit    int             `json:"limit,omitempty"`
	Offset   int             `json:"offset,omitempty"`
	HasMore  bool            `json:"has_more"`
}

// DockerComposeContainer is one member of a Compose project.
type DockerComposeContainer struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Service string `json:"service,omitempty"`
	State   string `json:"state"`
	Managed bool   `json:"managed"`
	AppID   string `json:"app_id,omitempty"`
}

// DockerComposeProject is one project recognized from Compose labels.
type DockerComposeProject struct {
	Name              string                   `json:"name"`
	Services          []string                 `json:"services"`
	ContainersTotal   int                      `json:"containers_total"`
	ContainersRunning int                      `json:"containers_running"`
	ContainersStopped int                      `json:"containers_stopped"`
	WorkingDir        string                   `json:"working_dir,omitempty"`
	ConfigFiles       []string                 `json:"config_files,omitempty"`
	Containers        []DockerComposeContainer `json:"containers"`
}

// DockerComposeList is GET /api/docker/compose.
type DockerComposeList struct {
	Projects []DockerComposeProject `json:"projects"`
	Count    int                    `json:"count"`
}

// DockerComposeResult reports which project members were started or stopped.
type DockerComposeResult struct {
	Project string   `json:"project"`
	Action  string   `json:"action"`
	Started []string `json:"started,omitempty"`
	Stopped []string `json:"stopped,omitempty"`
	Failed  []string `json:"failed,omitempty"`
}

// DockerHostStatus is what the page needs to tell "Docker is missing" apart from
// "Docker is installed but the daemon is down". It is answerable while the
// module is disabled: a host without Docker is exactly when the operator needs
// the install button.
type DockerHostStatus struct {
	Installed      bool                `json:"installed"`
	ClientVersion  string              `json:"client_version,omitempty"`
	ServerVersion  string              `json:"server_version,omitempty"`
	DaemonRunning  bool                `json:"daemon_running"`
	Socket         string              `json:"socket,omitempty"`
	SocketPresent  bool                `json:"socket_present"`
	Init           string              `json:"init,omitempty"`
	PackageManager string              `json:"package_manager,omitempty"`
	ComposeVersion string              `json:"compose_version,omitempty"`
	Install        *DockerInstallState `json:"install,omitempty"`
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
