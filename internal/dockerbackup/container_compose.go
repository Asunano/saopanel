package dockerbackup

// A standalone container has no compose file, so the bundle synthesizes one
// from the raw inspect. The generated project is the migration unit the
// existing importer already knows: it restores files, volumes, binds and
// images, and Compose recreates the container with container_name. Only fields
// that Compose can express are written; everything else is named in the
// manifest's unsupported list rather than silently dropped.

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"saopanel/internal/dockerctl"
)

type containerComposeDoc struct {
	Services map[string]containerComposeService `yaml:"services"`
	Volumes  map[string]containerComposeVolume  `yaml:"volumes,omitempty"`
	Networks map[string]containerComposeNetwork `yaml:"networks,omitempty"`
}

type containerComposeService struct {
	ContainerName string                       `yaml:"container_name"`
	Image         string                       `yaml:"image"`
	Command       *[]string                    `yaml:"command,omitempty"`
	Entrypoint    *[]string                    `yaml:"entrypoint,omitempty"`
	Environment   []string                     `yaml:"environment,omitempty"`
	User          string                       `yaml:"user,omitempty"`
	WorkingDir    string                       `yaml:"working_dir,omitempty"`
	Hostname      string                       `yaml:"hostname,omitempty"`
	Ports         []string                     `yaml:"ports,omitempty"`
	Expose        []string                     `yaml:"expose,omitempty"`
	Restart       string                       `yaml:"restart,omitempty"`
	MemLimit      int64                        `yaml:"mem_limit,omitempty"`
	CPUs          float64                      `yaml:"cpus,omitempty"`
	CPUShares     int64                        `yaml:"cpu_shares,omitempty"`
	PidsLimit     int64                        `yaml:"pids_limit,omitempty"`
	CapAdd        []string                     `yaml:"cap_add,omitempty"`
	CapDrop       []string                     `yaml:"cap_drop,omitempty"`
	Devices       []string                     `yaml:"devices,omitempty"`
	Privileged    bool                         `yaml:"privileged,omitempty"`
	SecurityOpt   []string                     `yaml:"security_opt,omitempty"`
	Tmpfs         []string                     `yaml:"tmpfs,omitempty"`
	ReadOnly      bool                         `yaml:"read_only,omitempty"`
	Volumes       []string                     `yaml:"volumes,omitempty"`
	Labels        map[string]string            `yaml:"labels,omitempty"`
	StopSignal    string                       `yaml:"stop_signal,omitempty"`
	StopGrace     string                       `yaml:"stop_grace_period,omitempty"`
	NetworkMode   string                       `yaml:"network_mode,omitempty"`
	Networks      []string                     `yaml:"networks,omitempty"`
	Healthcheck   *containerComposeHealthcheck `yaml:"healthcheck,omitempty"`
}

type containerComposeVolume struct {
	Name     string `yaml:"name"`
	External bool   `yaml:"external,omitempty"`
}

type containerComposeNetwork struct {
	Name     string `yaml:"name"`
	External bool   `yaml:"external,omitempty"`
}

type containerComposeHealthcheck struct {
	Test        []string `yaml:"test,omitempty"`
	Interval    string   `yaml:"interval,omitempty"`
	Timeout     string   `yaml:"timeout,omitempty"`
	StartPeriod string   `yaml:"start_period,omitempty"`
	Retries     int      `yaml:"retries,omitempty"`
	Disable     bool     `yaml:"disable,omitempty"`
}

// containerMountEntry is one service volume entry prepared by the project
// writer: a named volume key, or a relative bind under binds/<n>.
type containerMountEntry struct {
	Service    string
	VolumeName string
}

// buildContainerComposeDoc maps the inspect document onto a compose document.
func buildContainerComposeDoc(spec dockerctl.ContainerBackupSpec,
	mounts []containerMountEntry, unsupported *[]string) containerComposeDoc {
	service := containerComposeService{
		ContainerName: spec.Name, Image: spec.Image,
		Command: slicePointer(spec.Config.Cmd), Entrypoint: slicePointer(spec.Config.Entrypoint),
		Environment: nonEmptyStrings(spec.Config.Env), User: spec.Config.User,
		WorkingDir: spec.Config.WorkingDir, Hostname: explicitHostname(spec),
		Restart: containerRestart(spec.HostConfig.RestartPolicy),
		Volumes: mountServiceEntries(mounts), Labels: containerLabels(spec.Config.Labels),
		StopSignal: spec.Config.StopSignal, StopGrace: gracePeriod(spec.Config.StopTimeout),
		ReadOnly: spec.HostConfig.ReadonlyRoot,
	}
	service.Ports, service.Expose = containerPorts(spec, unsupported)
	applyContainerResources(&service, spec.HostConfig)
	applyContainerHardening(&service, spec.HostConfig, unsupported)
	service.Tmpfs = containerTmpfs(spec)
	service.Healthcheck = containerHealthcheck(spec.Config.Healthcheck)
	service.NetworkMode, service.Networks = containerNetworkPlan(spec, unsupported)
	doc := containerComposeDoc{
		Services: map[string]containerComposeService{containerServiceName(spec.Name): service},
		Volumes:  containerVolumeDefs(mounts),
	}
	if len(service.Networks) > 0 {
		doc.Networks = containerNetworkDefs(service.Networks)
	}
	return doc
}

func containerVolumeDefs(mounts []containerMountEntry) map[string]containerComposeVolume {
	out := map[string]containerComposeVolume{}
	for _, mount := range mounts {
		if mount.VolumeName != "" {
			out[mount.VolumeName] = containerComposeVolume{Name: mount.VolumeName}
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func containerNetworkDefs(names []string) map[string]containerComposeNetwork {
	out := make(map[string]containerComposeNetwork, len(names))
	for _, name := range names {
		out[name] = containerComposeNetwork{Name: name, External: true}
	}
	return out
}

func mountServiceEntries(mounts []containerMountEntry) []string {
	out := make([]string, 0, len(mounts))
	for _, mount := range mounts {
		out = append(out, mount.Service)
	}
	return out
}

// containerServiceName keeps the service key inside Compose's grammar. The
// container itself keeps the original name through container_name.
func containerServiceName(name string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(name) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '_', r == '.', r == '-':
			b.WriteRune(r)
		default:
			b.WriteByte('-')
		}
	}
	value := strings.Trim(b.String(), "._-")
	if value == "" {
		return "container"
	}
	if value[0] == '-' {
		value = "c" + value
	}
	if len(value) > 63 {
		value = value[:63]
	}
	return value
}

func slicePointer(values []string) *[]string {
	if values == nil {
		return nil
	}
	copied := append([]string{}, values...)
	return &copied
}

func nonEmptyStrings(values []string) []string {
	if len(values) == 0 {
		return nil
	}
	return append([]string{}, values...)
}

func explicitHostname(spec dockerctl.ContainerBackupSpec) string {
	hostname := strings.TrimSpace(spec.Config.Hostname)
	if hostname == "" {
		return ""
	}
	short := strings.TrimPrefix(strings.TrimSpace(spec.ID), "sha256:")
	if len(short) > 12 {
		short = short[:12]
	}
	if short != "" && hostname == short {
		return ""
	}
	return hostname
}

func gracePeriod(seconds *int) string {
	if seconds == nil || *seconds <= 0 {
		return ""
	}
	return strconv.Itoa(*seconds) + "s"
}

func containerRestart(policy dockerctl.ContainerBackupRestartPolicy) string {
	name := strings.TrimSpace(policy.Name)
	if name == "" || name == "no" {
		return ""
	}
	if name == "on-failure" && policy.MaximumRetryCount > 0 {
		return fmt.Sprintf("on-failure:%d", policy.MaximumRetryCount)
	}
	return name
}

func containerLabels(labels map[string]string) map[string]string {
	out := map[string]string{}
	for key, value := range labels {
		if strings.HasPrefix(key, "com.docker.compose.") ||
			strings.HasPrefix(key, "com.docker.swarm.") ||
			strings.HasPrefix(key, "com.docker.stack.") {
			continue
		}
		out[key] = value
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func applyContainerResources(service *containerComposeService,
	host dockerctl.ContainerBackupHostConfig) {
	if host.Memory > 0 {
		service.MemLimit = host.Memory
	}
	if host.NanoCPUs > 0 {
		service.CPUs = float64(host.NanoCPUs) / 1e9
	}
	if host.CPUShares > 0 {
		service.CPUShares = host.CPUShares
	}
	if host.PidsLimit != nil && *host.PidsLimit > 0 {
		service.PidsLimit = *host.PidsLimit
	}
}

func applyContainerHardening(service *containerComposeService,
	host dockerctl.ContainerBackupHostConfig, unsupported *[]string) {
	service.CapAdd = nonEmptyStrings(host.CapAdd)
	service.CapDrop = nonEmptyStrings(host.CapDrop)
	service.Privileged = host.Privileged
	service.SecurityOpt = nonEmptyStrings(host.SecurityOpt)
	service.Devices = containerDevices(host.Devices, unsupported)
}

func containerDevices(devices []dockerctl.ContainerBackupDevice,
	unsupported *[]string) []string {
	out := make([]string, 0, len(devices))
	for _, device := range devices {
		hostPath := strings.TrimSpace(device.PathOnHost)
		if hostPath == "" || !strings.HasPrefix(hostPath, "/") {
			*unsupported = append(*unsupported, "设备映射缺少有效的宿主路径，未重建")
			continue
		}
		containerPath := strings.TrimSpace(device.PathInContainer)
		if containerPath == "" {
			containerPath = hostPath
		}
		permissions := strings.TrimSpace(device.CgroupPermissions)
		if permissions == "" {
			permissions = "rwm"
		}
		out = append(out, hostPath+":"+containerPath+":"+permissions)
	}
	sort.Strings(out)
	return out
}

func containerTmpfs(spec dockerctl.ContainerBackupSpec) []string {
	entries := map[string]string{}
	for path, options := range spec.HostConfig.Tmpfs {
		entries[path] = options
	}
	for _, mount := range spec.Mounts {
		if mount.Type == "tmpfs" && mount.Destination != "" {
			if _, ok := entries[mount.Destination]; !ok {
				entries[mount.Destination] = ""
			}
		}
	}
	out := make([]string, 0, len(entries))
	for _, path := range sortedKeys(entries) {
		value := path
		if options := strings.TrimSpace(entries[path]); options != "" {
			value += ":" + options
		}
		out = append(out, value)
	}
	return out
}

func containerHealthcheck(raw *dockerctl.ContainerBackupHealthcheck) *containerComposeHealthcheck {
	if raw == nil {
		return nil
	}
	out := &containerComposeHealthcheck{
		Interval: composeDuration(raw.Interval), Timeout: composeDuration(raw.Timeout),
		StartPeriod: composeDuration(raw.StartPeriod), Retries: raw.Retries,
	}
	if len(raw.Test) == 1 && strings.EqualFold(strings.TrimSpace(raw.Test[0]), "NONE") {
		out.Disable = true
		return out
	}
	out.Test = nonEmptyStrings(raw.Test)
	return out
}

func composeDuration(nanos int64) string {
	if nanos <= 0 {
		return ""
	}
	return time.Duration(nanos).String()
}

func sortedKeys[V any](values map[string]V) []string {
	out := make([]string, 0, len(values))
	for key := range values {
		out = append(out, key)
	}
	sort.Strings(out)
	return out
}
