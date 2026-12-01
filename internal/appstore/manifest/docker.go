package manifest

// DockerSpec is the manifest contract for an app whose process is a container.
//
// The image is the only required field. Everything else is an allow-listed
// projection of the Docker Engine create request; arbitrary HostConfig JSON,
// privileged mode, host networking and host-path binds are deliberately not
// expressible. Data that must survive an uninstall lives below {data} or in a
// named volume.

import (
	"errors"
	"fmt"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// DataPlaceholder is the app's persistent data directory. A bind source may be
// {data} or a path below it, never an arbitrary host path.
const DataPlaceholder = "{data}"

// DockerSpec describes one managed container.
type DockerSpec struct {
	Image         string            `yaml:"image"`
	ContainerName string            `yaml:"container_name,omitempty"`
	Ports         []string          `yaml:"ports,omitempty"`
	Volumes       []string          `yaml:"volumes,omitempty"`
	Env           map[string]string `yaml:"env,omitempty"`
	Restart       string            `yaml:"restart,omitempty"`
	Command       []string          `yaml:"command,omitempty"`
	Healthcheck   *DockerHealth     `yaml:"healthcheck,omitempty"`
	Labels        map[string]string `yaml:"labels,omitempty"`
}

// DockerHealth is the daemon-side health check, in seconds.
type DockerHealth struct {
	Cmd            []string `yaml:"cmd"`
	IntervalSec    int      `yaml:"interval_sec,omitempty"`
	TimeoutSec     int      `yaml:"timeout_sec,omitempty"`
	Retries        int      `yaml:"retries,omitempty"`
	StartPeriodSec int      `yaml:"start_period_sec,omitempty"`
}

// DockerPortBinding is one parsed ports entry.
type DockerPortBinding struct {
	HostIP        string
	HostPort      int
	ContainerPort int
	Protocol      string
}

// DockerVolumeBinding is one parsed volumes entry.
type DockerVolumeBinding struct {
	Source   string
	Target   string
	ReadOnly bool
	Bind     bool
}

var (
	dockerNameRe   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,62}$`)
	dockerLabelRe  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$`)
	dockerEnvRe    = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,127}$`)
	dockerImageRe  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/@-]{0,254}$`)
	dockerRestarts = map[string]bool{
		"": true, "no": true, "always": true, "unless-stopped": true, "on-failure": true,
	}
)

// EffectiveContainerName resolves the optional name and checks its shape.
func (d DockerSpec) EffectiveContainerName(id string) string {
	name := strings.TrimSpace(d.ContainerName)
	if name == "" {
		name = "saopanel-" + id
	}
	return name
}

// Validate checks the manifest before any daemon call.
func (d DockerSpec) Validate(id string) error {
	if err := validateDockerImage(d.Image); err != nil {
		return err
	}
	if name := d.EffectiveContainerName(id); !dockerNameRe.MatchString(name) {
		return fmt.Errorf("docker.container_name %q is not a valid container name", name)
	}
	if !dockerRestarts[d.Restart] {
		return fmt.Errorf("docker.restart %q: want no, always, unless-stopped or on-failure", d.Restart)
	}
	if err := validateDockerPorts(d.Ports); err != nil {
		return err
	}
	if err := validateDockerVolumes(d.Volumes); err != nil {
		return err
	}
	if err := validateDockerEnv(d.Env); err != nil {
		return err
	}
	if err := validateDockerCommand(d.Command); err != nil {
		return err
	}
	if err := validateDockerLabels(d.Labels); err != nil {
		return err
	}
	if d.Healthcheck != nil {
		if err := d.Healthcheck.validate(); err != nil {
			return err
		}
	}
	return nil
}

// ParsedPorts returns the validated bindings in manifest order.
func (d DockerSpec) ParsedPorts() ([]DockerPortBinding, error) {
	out := make([]DockerPortBinding, 0, len(d.Ports))
	for _, raw := range d.Ports {
		item, err := parseDockerPort(raw)
		if err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, nil
}

// PublishedPorts is the deduplicated host ports, for the app card.
func (d DockerSpec) PublishedPorts() []int {
	seen := map[int]bool{}
	var out []int
	for _, raw := range d.Ports {
		item, err := parseDockerPort(raw)
		if err != nil || item.HostPort == 0 || seen[item.HostPort] {
			continue
		}
		seen[item.HostPort] = true
		out = append(out, item.HostPort)
	}
	sort.Ints(out)
	return out
}

// ParsedVolumes returns validated volume bindings.
func (d DockerSpec) ParsedVolumes() ([]DockerVolumeBinding, error) {
	out := make([]DockerVolumeBinding, 0, len(d.Volumes))
	targets := map[string]bool{}
	for _, raw := range d.Volumes {
		item, err := parseDockerVolume(raw)
		if err != nil {
			return nil, err
		}
		if targets[item.Target] {
			return nil, fmt.Errorf("docker.volumes: %s is mounted twice", item.Target)
		}
		targets[item.Target] = true
		out = append(out, item)
	}
	return out, nil
}

// NormalizedTest is the Docker healthcheck test array. A plain argv gets CMD
// prepended; CMD, CMD-SHELL and NONE are passed through.
func (h DockerHealth) NormalizedTest() []string {
	if len(h.Cmd) == 0 {
		return nil
	}
	switch strings.ToUpper(strings.TrimSpace(h.Cmd[0])) {
	case "CMD", "CMD-SHELL", "NONE":
		return append([]string{}, h.Cmd...)
	default:
		return append([]string{"CMD"}, h.Cmd...)
	}
}

func (h DockerHealth) validate() error {
	if len(h.Cmd) == 0 || len(h.Cmd) > 64 {
		return errors.New("docker.healthcheck.cmd must have 1-64 arguments")
	}
	for _, arg := range h.Cmd {
		if strings.ContainsAny(arg, "\x00\r\n") || len(arg) > 4096 {
			return errors.New("docker.healthcheck.cmd contains an invalid argument")
		}
	}
	if h.IntervalSec < 0 || h.IntervalSec > 3600 ||
		h.TimeoutSec < 0 || h.TimeoutSec > 300 ||
		h.Retries < 0 || h.Retries > 100 ||
		h.StartPeriodSec < 0 || h.StartPeriodSec > 3600 {
		return errors.New("docker.healthcheck intervals/retries are out of range")
	}
	return nil
}

func validateDockerImage(raw string) error {
	image := strings.TrimSpace(raw)
	if image == "" {
		return errors.New("docker.image is required")
	}
	if !dockerImageRe.MatchString(image) || strings.Contains(image, "..") ||
		strings.Contains(image, "//") || strings.HasPrefix(image, "/") ||
		strings.HasSuffix(image, "/") {
		return fmt.Errorf("docker.image %q is not a valid image reference", raw)
	}
	return nil
}

func validateDockerPorts(ports []string) error {
	if len(ports) > 32 {
		return errors.New("docker.ports may have at most 32 entries")
	}
	for _, raw := range ports {
		if _, err := parseDockerPort(raw); err != nil {
			return err
		}
	}
	return nil
}

func parseDockerPort(raw string) (DockerPortBinding, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return DockerPortBinding{}, errors.New("docker.ports contains an empty entry")
	}
	proto := "tcp"
	if i := strings.LastIndexByte(value, '/'); i >= 0 {
		proto = strings.ToLower(strings.TrimSpace(value[i+1:]))
		value = value[:i]
		if proto != "tcp" && proto != "udp" && proto != "sctp" {
			return DockerPortBinding{}, fmt.Errorf("docker.ports %q has an unsupported protocol", raw)
		}
	}
	parts := strings.Split(value, ":")
	item := DockerPortBinding{Protocol: proto}
	switch len(parts) {
	case 1:
		item.ContainerPort, _ = parseDockerPortNumber(parts[0], true)
		if item.ContainerPort == 0 {
			return DockerPortBinding{}, fmt.Errorf("docker.ports %q has an invalid container port", raw)
		}
	case 2:
		item.HostPort, _ = parseDockerPortNumber(parts[0], false)
		item.ContainerPort, _ = parseDockerPortNumber(parts[1], true)
		if item.ContainerPort == 0 || (parts[0] != "" && item.HostPort == 0) {
			return DockerPortBinding{}, fmt.Errorf("docker.ports %q is invalid", raw)
		}
	case 3:
		item.HostIP = strings.TrimSpace(parts[0])
		item.HostPort, _ = parseDockerPortNumber(parts[1], false)
		item.ContainerPort, _ = parseDockerPortNumber(parts[2], true)
		if item.ContainerPort == 0 || (parts[1] != "" && item.HostPort == 0) {
			return DockerPortBinding{}, fmt.Errorf("docker.ports %q is invalid", raw)
		}
		if netIP := strings.Trim(item.HostIP, "[]"); netIP == "" ||
			strings.ContainsAny(netIP, " \t\r\n") {
			return DockerPortBinding{}, fmt.Errorf("docker.ports %q has an invalid host IP", raw)
		}
	default:
		return DockerPortBinding{}, fmt.Errorf("docker.ports %q is invalid", raw)
	}
	return item, nil
}

func parseDockerPortNumber(raw string, required bool) (int, error) {
	if raw == "" && !required {
		return 0, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 || n > 65535 {
		return 0, errors.New("port is not in 1-65535")
	}
	return n, nil
}

func validateDockerVolumes(volumes []string) error {
	if len(volumes) > 32 {
		return errors.New("docker.volumes may have at most 32 entries")
	}
	for _, raw := range volumes {
		if _, err := parseDockerVolume(raw); err != nil {
			return err
		}
	}
	return nil
}

func parseDockerVolume(raw string) (DockerVolumeBinding, error) {
	parts := strings.Split(strings.TrimSpace(raw), ":")
	if len(parts) < 2 || len(parts) > 3 {
		return DockerVolumeBinding{}, fmt.Errorf("docker.volumes %q must be source:target[:ro]", raw)
	}
	source := strings.TrimSpace(parts[0])
	target := path.Clean(strings.TrimSpace(parts[1]))
	if target == "/" || target == "." || !strings.HasPrefix(target, "/") || strings.Contains(target, "..") {
		return DockerVolumeBinding{}, fmt.Errorf("docker.volumes %q has an invalid container path", raw)
	}
	item := DockerVolumeBinding{Source: source, Target: target}
	if len(parts) == 3 {
		switch strings.ToLower(strings.TrimSpace(parts[2])) {
		case "ro":
			item.ReadOnly = true
		case "rw":
		default:
			return DockerVolumeBinding{}, fmt.Errorf("docker.volumes %q has an invalid mode", raw)
		}
	}
	switch {
	case source == DataPlaceholder:
		item.Bind = true
	case strings.HasPrefix(source, DataPlaceholder+"/"):
		item.Bind = true
		rel := strings.TrimPrefix(source, DataPlaceholder+"/")
		if rel == "" || path.Clean(rel) != rel || strings.HasPrefix(rel, "../") ||
			strings.Contains(rel, "..") {
			return DockerVolumeBinding{}, fmt.Errorf("docker.volumes %q escapes {data}", raw)
		}
	case dockerNameRe.MatchString(source):
	default:
		return DockerVolumeBinding{}, fmt.Errorf(
			"docker.volumes %q: source must be a named volume or below %s", raw, DataPlaceholder)
	}
	return item, nil
}

func validateDockerEnv(env map[string]string) error {
	if len(env) > 64 {
		return errors.New("docker.env may have at most 64 entries")
	}
	for key, value := range env {
		if !dockerEnvRe.MatchString(key) {
			return fmt.Errorf("docker.env key %q is invalid", key)
		}
		if len(value) > 8192 || strings.ContainsRune(value, '\x00') {
			return fmt.Errorf("docker.env %s value is invalid", key)
		}
	}
	return nil
}

func validateDockerCommand(cmd []string) error {
	if len(cmd) > 64 {
		return errors.New("docker.command may have at most 64 arguments")
	}
	for _, arg := range cmd {
		if len(arg) > 4096 || strings.ContainsRune(arg, '\x00') {
			return errors.New("docker.command contains an invalid argument")
		}
	}
	return nil
}

func validateDockerLabels(labels map[string]string) error {
	if len(labels) > 32 {
		return errors.New("docker.labels may have at most 32 entries")
	}
	for key, value := range labels {
		if !dockerLabelRe.MatchString(key) {
			return fmt.Errorf("docker.labels key %q is invalid", key)
		}
		if strings.HasPrefix(strings.ToLower(key), "saopanel.") {
			return fmt.Errorf("docker.labels key %q is reserved by the panel", key)
		}
		if len(value) > 1024 || strings.ContainsAny(value, "\x00\r\n") {
			return fmt.Errorf("docker.labels %s value is invalid", key)
		}
	}
	return nil
}
