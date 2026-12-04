package protocol

// Compose projects as files. The panel owns a small tree of compose files; the
// agent writes them and runs the compose CLI with a project name it validated.
// No caller supplies a path, a command line or an environment.

const (
	DockerActionComposeSave   = "compose.save"
	DockerActionComposeFile   = "compose.file"
	DockerActionComposeLogs   = "compose.logs"
	DockerActionComposeApply  = "compose.apply"
	DockerActionComposeRemove = "compose.remove"
)

// DockerComposeFile is one stored compose file.
type DockerComposeFile struct {
	Project   string   `json:"project"`
	Path      string   `json:"path"`
	Content   string   `json:"content"`
	Size      int      `json:"size"`
	UpdatedAt int64    `json:"updated_at"`
	Services  []string `json:"services,omitempty"`
}

// DockerComposeSaveResult reports a stored (and optionally started) project.
type DockerComposeSaveResult struct {
	Project  string   `json:"project"`
	Path     string   `json:"path"`
	Bytes    int      `json:"bytes"`
	Services []string `json:"services"`
	Output   string   `json:"output,omitempty"`
}

// DockerComposeLogs is the bounded `compose logs` output.
type DockerComposeLogs struct {
	Project   string `json:"project"`
	Logs      string `json:"logs"`
	Bytes     int    `json:"bytes"`
	Truncated bool   `json:"truncated"`
}

// DockerComposeRemoveResult reports a removed project.
type DockerComposeRemoveResult struct {
	Project        string `json:"project"`
	Removed        bool   `json:"removed"`
	RemovedVolumes bool   `json:"removed_volumes"`
	Output         string `json:"output,omitempty"`
}
