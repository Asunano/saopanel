package protocol

import "time"

// Compose projects as files. The panel owns a small tree of compose files; the
// agent writes them and runs the compose CLI with a project name it validated.
// No caller supplies a path, a command line or an environment.

const (
	DockerActionComposeSave   = "compose.save"
	DockerActionComposeFile   = "compose.file"
	DockerActionComposeLogs   = "compose.logs"
	DockerActionComposeApply  = "compose.apply"
	DockerActionComposeRemove = "compose.remove"
	// P10 T2: the update path for a running stack. Pull updates the tags the
	// file names and then recreates; rebuild recreates without pulling; restart
	// keeps containers and data; backup copies the files the panel owns.
	DockerActionComposePull    = "compose.pull"
	DockerActionComposeRebuild = "compose.rebuild"
	DockerActionComposeRestart = "compose.restart"
	DockerActionComposeBackup  = "compose.backup"
	// P11: the read-only storage roots and the custom project directory on
	// save. Neither is a new engine; they tell the UI where the panel writes.
	DockerActionComposeStorage = "compose.storage"
)

// DockerComposeFile is one stored compose file.
type DockerComposeFile struct {
	Project   string   `json:"project"`
	Path      string   `json:"path"`
	Content   string   `json:"content"`
	Size      int      `json:"size"`
	UpdatedAt int64    `json:"updated_at"`
	Services  []string `json:"services,omitempty"`
	// Env is the .env body next to compose.yaml. EnvPath is its absolute path
	// when it exists; EnvBytes is its size.
	Env      string `json:"env,omitempty"`
	EnvPath  string `json:"env_path,omitempty"`
	EnvBytes int    `json:"env_bytes,omitempty"`
}

// DockerComposeSaveResult reports a stored (and optionally started) project.
type DockerComposeSaveResult struct {
	Project string `json:"project"`
	// ProjectDir is the resolved project directory (default or custom). It is
	// what the UI shows and what file/up/down/logs/backup use after a restart.
	ProjectDir string   `json:"project_dir"`
	Path       string   `json:"path"`
	Bytes      int      `json:"bytes"`
	Services   []string `json:"services"`
	// Warnings lists the accepted-but-dangerous settings of the stored file:
	// privileged mode, host namespaces, capabilities, devices, the Docker
	// socket, a host bind outside www/data or a build context outside the
	// project. They are advisory — the save is not refused — and they never
	// change the bytes written. Empty means the file has none.
	Warnings []string `json:"warnings,omitempty"`
	// Started reports whether the CLI ran `up -d`; a save-only request leaves
	// the stored file untouched but does not start anything.
	Started bool   `json:"started"`
	Output  string `json:"output,omitempty"`
	// Pulled reports that compose pull succeeded before up. Recreated lists the
	// services a rebuild recreated (the file's service names).
	Pulled    bool     `json:"pulled,omitempty"`
	Recreated []string `json:"recreated,omitempty"`
}

// DockerComposeBackup reports one file backup. The directory is the agent's own
// docker/backups/compose/<project>/<RFC3339>; no caller supplies a path.
type DockerComposeBackup struct {
	Project string    `json:"project"`
	Path    string    `json:"path"`
	Bytes   int64     `json:"bytes"`
	Files   []string  `json:"files"`
	At      time.Time `json:"at"`
}

// DockerComposeLogs is the bounded `compose logs` output.
type DockerComposeLogs struct {
	Project   string `json:"project"`
	Logs      string `json:"logs"`
	Bytes     int    `json:"bytes"`
	Truncated bool   `json:"truncated"`
}

// DockerComposeRemoveResult reports a removed project. DirPreserved is true
// when the project directory itself had to stay: Remove deletes only the files
// the panel wrote and then rmdir, so a directory that still holds anything else
// is reported here instead of being deleted recursively.
type DockerComposeRemoveResult struct {
	Project             string `json:"project"`
	Removed             bool   `json:"removed"`
	RemovedVolumes      bool   `json:"removed_volumes"`
	DirPreserved        bool   `json:"dir_preserved,omitempty"`
	DirPreservedEntries int    `json:"dir_preserved_entries,omitempty"`
	Output              string `json:"output,omitempty"`
}

// DockerComposeStorage is the read-only answer of GET /compose/storage: the
// canonical roots under which the panel keeps Docker-owned files. The UI shows
// these instead of spelling a path, and a test can prove no legacy
// <root>/compose root is still advertised.
type DockerComposeStorage struct {
	DockerRoot  string `json:"docker_root"`
	DataRoot    string `json:"data_root"`
	ComposeRoot string `json:"compose_root"`
	BindsRoot   string `json:"bind_root"`
	BackupsRoot string `json:"backup_root"`
}

// DockerComposeContainer is one member of a Compose project.
type DockerComposeContainer struct {
	ID      string       `json:"id"`
	Name    string       `json:"name"`
	Service string       `json:"service,omitempty"`
	State   string       `json:"state"`
	Health  string       `json:"health,omitempty"`
	Ports   []DockerPort `json:"ports,omitempty"`
	Managed bool         `json:"managed"`
	AppID   string       `json:"app_id,omitempty"`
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
	// PanelManaged marks a project whose compose file lives under the panel's
	// own tree. Such a project is listed even when every container is stopped.
	PanelManaged bool `json:"panel_managed"`
	// StorageSource is default (the panel's compose root), custom (a user
	// directory persisted in the agent database) or discovered (labels only).
	StorageSource string `json:"storage_source,omitempty"`
	// DefaultDir is the directory the project would use without a custom
	// choice; the UI can offer "reset to default" without knowing the layout.
	DefaultDir string `json:"default_dir,omitempty"`
	Source     string `json:"source,omitempty"`
	// Created is the earliest member creation time (unix seconds), 0 when the
	// project has no containers.
	Created int64 `json:"created,omitempty"`
	// Warnings repeats the risk notes of the stored compose file (see
	// DockerComposeSaveResult.Warnings). A project discovered only from
	// container labels has no panel file, so it has no warnings either.
	Warnings []string `json:"warnings,omitempty"`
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
