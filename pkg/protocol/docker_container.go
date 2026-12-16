package protocol

// Container projections: what the page may see of a container. Daemon internals
// are deliberately absent; the environment is projected by name, with values
// masked when they look like a credential (see DockerEnvVar).

// DockerPort is one published or exposed container port.
type DockerPort struct {
	IP          string `json:"ip,omitempty"`
	PrivatePort int    `json:"private_port"`
	PublicPort  int    `json:"public_port,omitempty"`
	Type        string `json:"type"`
}

// DockerContainer is the list/detail projection. Environment variables are
// absent here; DockerContainerDetail carries the masked projection.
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

// DockerEnvVar is one environment variable from the safe inspect projection.
// The name is always shown. Value holds the real value only when neither the
// name nor the shape looks like a credential; Redacted marks the masked case
// (the mask carries no length information) and Truncated marks a long value cut
// at the projection bound. The raw inspect environment never leaves the agent.
type DockerEnvVar struct {
	Name      string `json:"name"`
	Value     string `json:"value"`
	Redacted  bool   `json:"redacted,omitempty"`
	Truncated bool   `json:"truncated,omitempty"`
}

// DockerContainerDetail is the safe inspect projection.
type DockerContainerDetail struct {
	DockerContainer
	Entrypoint      []string       `json:"entrypoint,omitempty"`
	Cmd             []string       `json:"cmd,omitempty"`
	Env             []DockerEnvVar `json:"env,omitempty"`
	RestartPolicy   string         `json:"restart_policy,omitempty"`
	RestartMaxRetry int            `json:"restart_max_retry,omitempty"`
	Mounts          []DockerMount  `json:"mounts,omitempty"`
	Networks        []string       `json:"networks,omitempty"`
	User            string         `json:"user,omitempty"`
	PID             int            `json:"pid,omitempty"`
	ExitCode        int            `json:"exit_code,omitempty"`
	StartedAt       string         `json:"started_at,omitempty"`
	FinishedAt      string         `json:"finished_at,omitempty"`
	// P10 T9: the ceilings the daemon actually applied, from HostConfig. Zero
	// means unlimited.
	MemoryLimit int64 `json:"memory_limit,omitempty"`
	NanoCPUs    int64 `json:"nano_cpus,omitempty"`
}
