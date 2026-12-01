package appinstall

// Translating a runtime: docker manifest into the one create request the
// installer is allowed to send. Host-path binds are confined to the app's data
// directory; arbitrary mounts and privileged options are not expressible.

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"saopanel/internal/appstore/manifest"
	"saopanel/internal/dockerctl"
	"saopanel/pkg/protocol"
)

const dockerNameSuffix = "-sao"

func (i *Installer) dockerClient() *dockerctl.Client {
	i.dockerMu.Lock()
	defer i.dockerMu.Unlock()
	if i.docker != nil {
		return i.docker
	}
	socket := strings.TrimSpace(i.dockerSocket)
	if socket == "" {
		socket = strings.TrimSpace(os.Getenv("SAOPANEL_DOCKER_SOCKET"))
	}
	i.docker = dockerctl.NewClient(dockerctl.Options{Socket: socket})
	return i.docker
}

func (i *Installer) dockerSpec(app manifest.Manifest, name string) (dockerctl.ContainerSpec, error) {
	if app.Docker == nil {
		return dockerctl.ContainerSpec{}, coded(CodeManifest, "runtime docker has no docker block", nil)
	}
	if err := app.Docker.Validate(app.ID); err != nil {
		return dockerctl.ContainerSpec{}, coded(CodeManifest, err.Error(), nil)
	}
	ports, err := app.Docker.ParsedPorts()
	if err != nil {
		return dockerctl.ContainerSpec{}, coded(CodeManifest, err.Error(), nil)
	}
	binds, err := i.dockerBinds(app)
	if err != nil {
		return dockerctl.ContainerSpec{}, err
	}
	spec := dockerctl.ContainerSpec{
		Name: name, Image: app.Docker.Image, Cmd: append([]string{}, app.Docker.Command...),
		Env: dockerEnv(app), Binds: binds, Restart: app.Docker.Restart,
		Labels: dockerLabels(app), Healthcheck: dockerHealth(app.Docker.Healthcheck),
	}
	if spec.Restart == "" {
		spec.Restart = "unless-stopped"
	}
	for _, port := range ports {
		spec.Ports = append(spec.Ports, dockerctl.PortBinding{
			HostIP: port.HostIP, HostPort: port.HostPort,
			ContainerPort: port.ContainerPort, Protocol: port.Protocol,
		})
	}
	return spec, nil
}

func dockerEnv(app manifest.Manifest) []string {
	if app.Docker == nil || len(app.Docker.Env) == 0 {
		return nil
	}
	keys := make([]string, 0, len(app.Docker.Env))
	for key := range app.Docker.Env {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	out := make([]string, 0, len(keys))
	for _, key := range keys {
		out = append(out, key+"="+app.Docker.Env[key])
	}
	return out
}

func dockerLabels(app manifest.Manifest) map[string]string {
	out := map[string]string{}
	if app.Docker != nil {
		for key, value := range app.Docker.Labels {
			out[key] = value
		}
	}
	out[protocol.DockerLabelManaged] = "true"
	out[protocol.DockerLabelApp] = app.ID
	out[protocol.DockerLabelVersion] = app.Version + "-" + app.Build
	return out
}

func dockerHealth(h *manifest.DockerHealth) *dockerctl.Healthcheck {
	if h == nil {
		return nil
	}
	interval := secondsOrDefault(h.IntervalSec, 30)
	timeout := secondsOrDefault(h.TimeoutSec, 5)
	retries := h.Retries
	if retries <= 0 {
		retries = 3
	}
	return &dockerctl.Healthcheck{
		Test: h.NormalizedTest(), Interval: interval, Timeout: timeout,
		Retries: retries, StartPeriod: secondsOrDefault(h.StartPeriodSec, 5),
	}
}

func secondsOrDefault(value, fallback int) time.Duration {
	if value <= 0 {
		value = fallback
	}
	return time.Duration(value) * time.Second
}

func (i *Installer) dockerBinds(app manifest.Manifest) ([]string, error) {
	volumes, err := app.Docker.ParsedVolumes()
	if err != nil {
		return nil, coded(CodeManifest, err.Error(), nil)
	}
	dataDir := filepath.Join(filepath.Dir(i.root), "data", app.ID)
	out := make([]string, 0, len(volumes))
	for _, volume := range volumes {
		source := volume.Source
		if volume.Bind {
			rel := strings.TrimSpace(strings.TrimPrefix(source, manifest.DataPlaceholder))
			rel = strings.TrimPrefix(rel, "/")
			path := filepath.Join(dataDir, filepath.FromSlash(rel))
			if !within(dataDir, path) {
				return nil, coded(CodeManifest, "docker.volumes escapes the app data directory", nil)
			}
			if err := os.MkdirAll(path, 0o750); err != nil {
				return nil, coded(CodeUnpack, "create data directory "+path, err)
			}
			source = path
		}
		bind := source + ":" + volume.Target
		if volume.ReadOnly {
			bind += ":ro"
		}
		out = append(out, bind)
	}
	return out, nil
}

func dockerWaitTimeout(h *manifest.DockerHealth) time.Duration {
	if h == nil {
		return 45 * time.Second
	}
	interval := secondsOrDefault(h.IntervalSec, 30)
	timeout := secondsOrDefault(h.TimeoutSec, 5)
	start := secondsOrDefault(h.StartPeriodSec, 5)
	retries := h.Retries
	if retries <= 0 {
		retries = 3
	}
	total := start + time.Duration(retries)*(interval+timeout) + 15*time.Second
	if total < 45*time.Second {
		total = 45 * time.Second
	}
	if total > 5*time.Minute {
		total = 5 * time.Minute
	}
	return total
}

func dockerAuxName(base, suffix string) string {
	const maxDockerName = 63
	if len(base)+len(suffix) <= maxDockerName {
		return base + suffix
	}
	return base[:maxDockerName-len(suffix)] + suffix
}

func containerID(detail protocol.DockerContainerDetail) string {
	if detail.ID != "" {
		return detail.ID
	}
	return detail.Name
}
