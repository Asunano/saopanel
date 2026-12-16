package protocol

import "time"

// Docker Host/Engine types (P9-3): engine information, registry mirror
// configuration, the service lifecycle and the engine uninstall report. They are shared by the agent's
// docker.manage backend, the agent v1 HTTP surface and the panel's BFF, so the
// JSON names are a wire contract.

// DockerActionHostService starts, stops or restarts the Docker service through
// the init system the agent detected. It is a host action, not an AI tool: the
// panel can only ask for one of three fixed verbs.
const DockerActionHostService = "host.service"

// DockerEngineInfo is what GET /v1/docker/host adds once the daemon answers:
// the `docker info` half plus the resource counters and one system-df sample.
type DockerEngineInfo struct {
	Version           string          `json:"version"`
	APIVersion        string          `json:"api_version"`
	StorageDriver     string          `json:"storage_driver,omitempty"`
	RootDir           string          `json:"root_dir,omitempty"`
	Containers        int             `json:"containers"`
	ContainersRunning int             `json:"containers_running"`
	ContainersPaused  int             `json:"containers_paused"`
	ContainersStopped int             `json:"containers_stopped"`
	Images            int             `json:"images"`
	Volumes           int             `json:"volumes"`
	Networks          int             `json:"networks"`
	SystemDF          *DockerSystemDF `json:"system_df,omitempty"`
	SystemDFError     string          `json:"system_df_error,omitempty"`
	ReadAt            time.Time       `json:"read_at"`
}

// DockerSystemDF is the projected /system/df answer. Sizes are bytes; the
// reclaimable fields only count objects Docker would prune as unused.
type DockerSystemDF struct {
	Images             int   `json:"images"`
	ImagesSize         int64 `json:"images_size"`
	ImagesReclaimable  int64 `json:"images_reclaimable"`
	Containers         int   `json:"containers"`
	ContainersSize     int64 `json:"containers_size"`
	Volumes            int   `json:"volumes"`
	VolumesSize        int64 `json:"volumes_size"`
	VolumesReclaimable int64 `json:"volumes_reclaimable"`
	BuildCache         int   `json:"build_cache"`
	BuildCacheSize     int64 `json:"build_cache_size"`
	BuildCacheReclaim  int64 `json:"build_cache_reclaimable"`
	TotalSize          int64 `json:"total_size"`
	Reclaimable        int64 `json:"reclaimable"`
}

// DockerProxyConfig is daemon.json's "proxies" block. Empty fields mean "leave
// the key alone"; an entirely empty Proxy removes the block.
type DockerProxyConfig struct {
	HTTPProxy  string `json:"http_proxy,omitempty"`
	HTTPSProxy string `json:"https_proxy,omitempty"`
	NoProxy    string `json:"no_proxy,omitempty"`
}

// Empty reports whether every proxy field is blank.
func (p DockerProxyConfig) Empty() bool {
	return p.HTTPProxy == "" && p.HTTPSProxy == "" && p.NoProxy == ""
}

// DockerMirrorConfig is the editable part of /etc/docker/daemon.json. An empty
// list removes the key, which is how the page clears a mirror.
type DockerMirrorConfig struct {
	RegistryMirrors    []string           `json:"registry_mirrors,omitempty"`
	InsecureRegistries []string           `json:"insecure_registries,omitempty"`
	Proxy              *DockerProxyConfig `json:"proxy,omitempty"`
}

// DockerMirrorResult reports one mirror write: where it went, what was backed
// up, whether Docker was restarted and whether `docker info` confirmed the
// mirrors. RestartSkipped is true when Docker is not installed yet: the file is
// written now and the install plan applies it before starting the service.
type DockerMirrorResult struct {
	DaemonConfig       string             `json:"daemon_config"`
	Backup             string             `json:"backup,omitempty"`
	Mirrors            []string           `json:"mirrors,omitempty"`
	InsecureRegistries []string           `json:"insecure_registries,omitempty"`
	Proxy              *DockerProxyConfig `json:"proxy,omitempty"`
	Restarted          bool               `json:"restarted"`
	RestartSkipped     bool               `json:"restart_skipped"`
	Verified           bool               `json:"verified"`
	VerifiedMirrors    []string           `json:"verified_mirrors,omitempty"`
	WrittenAt          time.Time          `json:"written_at"`
}

// DockerServiceResult reports one service lifecycle call. PreviousRunning and
// Running are the daemon probe before and after the verb; Verified compares the
// post-state with what the verb promised. Output keeps the init system's own
// message so a failure explains itself.
type DockerServiceResult struct {
	Action          string    `json:"action"`
	Service         string    `json:"service"`
	Init            string    `json:"init,omitempty"`
	PreviousRunning bool      `json:"previous_running"`
	Running         bool      `json:"running"`
	Verified        bool      `json:"verified"`
	Output          string    `json:"output,omitempty"`
	At              time.Time `json:"at"`
}

// DockerUninstallResult reports one engine uninstall. Failed and Error describe
// a package step that stopped the plan; RolledBack is true when the agent could
// start the service again. Installed is the post-run probe.
type DockerUninstallResult struct {
	KeepData          bool                `json:"keep_data"`
	DataRemoved       bool                `json:"data_removed"`
	CLIRemoved        []string            `json:"cli_removed,omitempty"`
	Packages          []string            `json:"packages,omitempty"`
	StoppedContainers int                 `json:"stopped_containers"`
	Failed            bool                `json:"failed"`
	Error             string              `json:"error,omitempty"`
	RolledBack        bool                `json:"rolled_back"`
	Installed         bool                `json:"installed"`
	Steps             []DockerInstallStep `json:"steps,omitempty"`
}
