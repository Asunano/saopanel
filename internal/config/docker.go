package config

import "strings"

const defaultDockerSocket = "/var/run/docker.sock"

// Docker configures the local Docker Engine endpoint and container allowlist.
// AllowedContainers entries are exact names or prefix patterns ending in "*".
type Docker struct {
	Enabled            bool     `yaml:"enabled"`
	Socket             string   `yaml:"socket"`
	AllowedContainers  []string `yaml:"allowed_containers"`
	AllowAllContainers bool     `yaml:"allow_all_containers"`
}

// DockerEnabled reports the explicit switch. Unlike AI, Docker has no
// "present means on" mode: only `docker.enabled: true` enables it.
func (c Config) DockerEnabled() bool { return c.Docker.Enabled }

// DockerSocket returns the configured Unix socket or the documented default.
func (c Config) DockerSocket() string {
	if s := strings.TrimSpace(c.Docker.Socket); s != "" {
		return s
	}
	return defaultDockerSocket
}
