package protocol

// Storage and network objects. They live in their own file because docker.go is
// already at the file budget, not because they are a different feature: the
// container page owns volumes and networks too.

// Actions for volumes and networks.
const (
	DockerActionVolumes       = "volumes"
	DockerActionVolumeCreate  = "volume.create"
	DockerActionVolumeRemove  = "volume.rm"
	DockerActionNetworkCreate = "network.create"
	DockerActionNetworkRemove = "network.rm"
)

// DockerVolume is one named volume. Mountpoint is included because it is the
// only way an operator can tell where the data actually lives.
type DockerVolume struct {
	Name       string            `json:"name"`
	Driver     string            `json:"driver"`
	Mountpoint string            `json:"mountpoint,omitempty"`
	CreatedAt  string            `json:"created_at,omitempty"`
	Scope      string            `json:"scope,omitempty"`
	Labels     map[string]string `json:"labels,omitempty"`
	// UsedBy names the containers that mount this volume (bounded, sorted).
	// Anonymous marks a volume Docker created for a container, identified by its
	// label or its 64-hex name.
	UsedBy    []string `json:"used_by,omitempty"`
	Anonymous bool     `json:"anonymous,omitempty"`
}

// DockerVolumeList is GET /api/docker/volumes.
type DockerVolumeList struct {
	Volumes []DockerVolume `json:"volumes"`
	Count   int            `json:"count"`
	Total   int            `json:"total"`
	Limit   int            `json:"limit,omitempty"`
	Offset  int            `json:"offset,omitempty"`
	HasMore bool           `json:"has_more"`
}

// DockerVolumeRemoveResult reports a removed volume.
type DockerVolumeRemoveResult struct {
	Name    string `json:"name"`
	Removed bool   `json:"removed"`
}

// DockerNetworkCreateResult reports a created network.
type DockerNetworkCreateResult struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Driver  string `json:"driver"`
	Warning string `json:"warning,omitempty"`
}

// DockerNetworkRemoveResult reports a removed network.
type DockerNetworkRemoveResult struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Removed bool   `json:"removed"`
}
