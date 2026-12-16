package dockerctl

// Raw container inspect for the P12 container backup exporter.
//
// InspectContainer is the page projection: it masks credential-shaped
// environment values, truncates long values and keeps only the fields the UI
// renders. A migration bundle needs the opposite: enough of Config/HostConfig
// to rebuild the container, with the environment exactly as the daemon holds
// it. This projection therefore has no masking. It is never written to a log
// or an error message: callers may put it in an archive, but not in a
// diagnostic. Errors here name only the container reference.

import (
	"context"
	"net/http"
	"net/url"
	"sort"
	"strings"

	"saopanel/pkg/protocol"
)

// ContainerBackupSpec is the raw reconstruction input of one container.
type ContainerBackupSpec struct {
	ID         string
	Name       string
	ImageID    string
	Image      string
	Platform   string
	Created    string
	State      string
	Running    bool
	Config     ContainerBackupConfig
	HostConfig ContainerBackupHostConfig
	Mounts     []ContainerBackupMount
	Networks   []ContainerBackupNetwork
}

// ContainerBackupConfig is Config with raw Env (no masking).
type ContainerBackupConfig struct {
	Env          []string
	Cmd          []string
	Entrypoint   []string
	User         string
	WorkingDir   string
	Hostname     string
	ExposedPorts []string
	Labels       map[string]string
	StopSignal   string
	StopTimeout  *int
	Healthcheck  *ContainerBackupHealthcheck
	OpenStdin    bool
	Tty          bool
}

// ContainerBackupHealthcheck keeps the daemon's nanosecond durations.
type ContainerBackupHealthcheck struct {
	Test        []string
	Interval    int64
	Timeout     int64
	StartPeriod int64
	Retries     int
}

// ContainerBackupHostConfig is the rebuild-relevant half of HostConfig.
type ContainerBackupHostConfig struct {
	PortBindings  map[string][]ContainerBackupPortBinding
	RestartPolicy ContainerBackupRestartPolicy
	Memory        int64
	NanoCPUs      int64
	CPUShares     int64
	PidsLimit     *int64
	CapAdd        []string
	CapDrop       []string
	Devices       []ContainerBackupDevice
	Privileged    bool
	SecurityOpt   []string
	Tmpfs         map[string]string
	ReadonlyRoot  bool
	NetworkMode   string
	VolumesFrom   []string
	Links         []string
	PidMode       string
	IpcMode       string
	UTSMode       string
	UsernsMode    string
	ExtraHosts    []string
	DNS           []string
	DNSSearch     []string
	DNSOptions    []string
	LogDriver     string
	CgroupParent  string
	AutoRemove    bool
	Runtime       string
}

// ContainerBackupRestartPolicy keeps on-failure:N.
type ContainerBackupRestartPolicy struct {
	Name              string
	MaximumRetryCount int
}

// ContainerBackupPortBinding is one published address.
type ContainerBackupPortBinding struct {
	HostIP   string
	HostPort string
}

// ContainerBackupDevice is one host device mapping.
type ContainerBackupDevice struct {
	PathOnHost        string
	PathInContainer   string
	CgroupPermissions string
}

// ContainerBackupMount is one Mounts entry, including anonymous volumes.
type ContainerBackupMount struct {
	Type        string
	Name        string
	Source      string
	Destination string
	Mode        string
	RW          bool
	Propagation string
}

// ContainerBackupNetwork is one attached network endpoint.
type ContainerBackupNetwork struct {
	Name       string
	NetworkID  string
	IPAddress  string
	MACAddress string
	Aliases    []string
}

// InspectContainerBackup reads the raw container document. The returned Env
// values are real secrets when the container has them; the caller must not log
// or return this struct to a browser. A missing container keeps
// docker_container_not_found.
func (c *Client) InspectContainerBackup(ctx context.Context, id string) (ContainerBackupSpec, error) {
	ref, err := NormalizeContainerRef(id)
	if err != nil {
		return ContainerBackupSpec{}, err
	}
	resp, err := c.do(ctx, http.MethodGet, "/containers/"+url.PathEscape(ref)+"/json",
		nil, nil, protocol.CodeDockerContainerNotFound)
	if err != nil {
		return ContainerBackupSpec{}, err
	}
	var raw dockerBackupInspectRaw
	if err := decodeResponse(resp, &raw); err != nil {
		return ContainerBackupSpec{}, err
	}
	return projectContainerBackup(raw), nil
}

type dockerBackupInspectRaw struct {
	ID       string              `json:"Id"`
	Name     string              `json:"Name"`
	Image    string              `json:"Image"`
	Platform string              `json:"Platform"`
	Created  string              `json:"Created"`
	State    dockerBackupState   `json:"State"`
	Config   dockerBackupConfig  `json:"Config"`
	Host     dockerBackupHostRaw `json:"HostConfig"`
	Nets     dockerBackupNets    `json:"NetworkSettings"`
	Mounts   []dockerBackupMount `json:"Mounts"`
}

type dockerBackupState struct {
	Status  string `json:"Status"`
	Running bool   `json:"Running"`
}

type dockerBackupConfig struct {
	Image        string              `json:"Image"`
	Cmd          []string            `json:"Cmd"`
	Entrypoint   []string            `json:"Entrypoint"`
	Env          []string            `json:"Env"`
	User         string              `json:"User"`
	WorkingDir   string              `json:"WorkingDir"`
	Hostname     string              `json:"Hostname"`
	ExposedPorts map[string]struct{} `json:"ExposedPorts"`
	Labels       map[string]string   `json:"Labels"`
	StopSignal   string              `json:"StopSignal"`
	StopTimeout  *int                `json:"StopTimeout"`
	OpenStdin    bool                `json:"OpenStdin"`
	Tty          bool                `json:"Tty"`
	Healthcheck  *dockerBackupHealth `json:"Healthcheck"`
}

type dockerBackupHealth struct {
	Test        []string `json:"Test"`
	Interval    int64    `json:"Interval"`
	Timeout     int64    `json:"Timeout"`
	StartPeriod int64    `json:"StartPeriod"`
	Retries     int      `json:"Retries"`
}

type dockerBackupHostRaw struct {
	PortBindings map[string][]dockerBackupBinding `json:"PortBindings"`
	Restart      struct {
		Name              string `json:"Name"`
		MaximumRetryCount int    `json:"MaximumRetryCount"`
	} `json:"RestartPolicy"`
	Memory     int64                `json:"Memory"`
	NanoCpus   int64                `json:"NanoCpus"`
	CpuShares  int64                `json:"CpuShares"`
	PidsLimit  *int64               `json:"PidsLimit"`
	CapAdd     []string             `json:"CapAdd"`
	CapDrop    []string             `json:"CapDrop"`
	Devices    []dockerBackupDevice `json:"Devices"`
	Privileged bool                 `json:"Privileged"`
	Security   []string             `json:"SecurityOpt"`
	Tmpfs      map[string]string    `json:"Tmpfs"`
	Readonly   bool                 `json:"ReadonlyRootfs"`
	Network    string               `json:"NetworkMode"`
	Volumes    []string             `json:"VolumesFrom"`
	Links      []string             `json:"Links"`
	PidMode    string               `json:"PidMode"`
	IpcMode    string               `json:"IpcMode"`
	UTSMode    string               `json:"UTSMode"`
	UsernsMode string               `json:"UsernsMode"`
	ExtraHosts []string             `json:"ExtraHosts"`
	DNS        []string             `json:"Dns"`
	DNSSearch  []string             `json:"DnsSearch"`
	DNSOptions []string             `json:"DnsOptions"`
	Log        struct {
		Type string `json:"Type"`
	} `json:"LogConfig"`
	Cgroup     string `json:"CgroupParent"`
	AutoRemove bool   `json:"AutoRemove"`
	Runtime    string `json:"Runtime"`
}

type dockerBackupBinding struct {
	HostIP   string `json:"HostIp"`
	HostPort string `json:"HostPort"`
}

type dockerBackupDevice struct {
	PathOnHost        string `json:"PathOnHost"`
	PathInContainer   string `json:"PathInContainer"`
	CgroupPermissions string `json:"CgroupPermissions"`
}

type dockerBackupMount struct {
	Type        string `json:"Type"`
	Name        string `json:"Name"`
	Source      string `json:"Source"`
	Destination string `json:"Destination"`
	Mode        string `json:"Mode"`
	RW          bool   `json:"RW"`
	Propagation string `json:"Propagation"`
}

type dockerBackupNets struct {
	Networks map[string]dockerBackupNet `json:"Networks"`
}

type dockerBackupNet struct {
	NetworkID  string   `json:"NetworkID"`
	IPAddress  string   `json:"IPAddress"`
	MacAddress string   `json:"MacAddress"`
	Aliases    []string `json:"Aliases"`
}

func projectContainerBackup(raw dockerBackupInspectRaw) ContainerBackupSpec {
	return ContainerBackupSpec{
		ID: raw.ID, Name: cleanName(raw.Name), ImageID: raw.Image,
		Image: strings.TrimSpace(raw.Config.Image), Platform: raw.Platform,
		Created: raw.Created, State: raw.State.Status, Running: raw.State.Running,
		Config:     projectContainerConfig(raw.Config),
		HostConfig: projectContainerHost(raw.Host),
		Mounts:     projectContainerMounts(raw.Mounts),
		Networks:   projectContainerNetworks(raw.Nets.Networks),
	}
}

func projectContainerConfig(raw dockerBackupConfig) ContainerBackupConfig {
	ports := make([]string, 0, len(raw.ExposedPorts))
	for port := range raw.ExposedPorts {
		ports = append(ports, port)
	}
	sort.Strings(ports)
	out := ContainerBackupConfig{
		Env: copyStringSlice(raw.Env), Cmd: copyStringSlice(raw.Cmd),
		Entrypoint: copyStringSlice(raw.Entrypoint), User: raw.User,
		WorkingDir: raw.WorkingDir, Hostname: raw.Hostname, ExposedPorts: ports,
		Labels: copyStringMap(raw.Labels), StopSignal: raw.StopSignal,
		StopTimeout: raw.StopTimeout, OpenStdin: raw.OpenStdin, Tty: raw.Tty,
	}
	if raw.Healthcheck != nil {
		out.Healthcheck = &ContainerBackupHealthcheck{
			Test:     append([]string{}, raw.Healthcheck.Test...),
			Interval: raw.Healthcheck.Interval, Timeout: raw.Healthcheck.Timeout,
			StartPeriod: raw.Healthcheck.StartPeriod, Retries: raw.Healthcheck.Retries,
		}
	}
	return out
}

func projectContainerHost(raw dockerBackupHostRaw) ContainerBackupHostConfig {
	out := ContainerBackupHostConfig{
		PortBindings: projectContainerBindings(raw.PortBindings),
		RestartPolicy: ContainerBackupRestartPolicy{
			Name: raw.Restart.Name, MaximumRetryCount: raw.Restart.MaximumRetryCount,
		},
		Memory: raw.Memory, NanoCPUs: raw.NanoCpus, CPUShares: raw.CpuShares,
		PidsLimit: raw.PidsLimit, CapAdd: append([]string{}, raw.CapAdd...),
		CapDrop: append([]string{}, raw.CapDrop...), Privileged: raw.Privileged,
		SecurityOpt: append([]string{}, raw.Security...), Tmpfs: copyStringMap(raw.Tmpfs),
		ReadonlyRoot: raw.Readonly, NetworkMode: raw.Network, VolumesFrom: raw.Volumes,
		Links: raw.Links, PidMode: raw.PidMode, IpcMode: raw.IpcMode,
		UTSMode: raw.UTSMode, UsernsMode: raw.UsernsMode, ExtraHosts: raw.ExtraHosts,
		DNS: raw.DNS, DNSSearch: raw.DNSSearch, DNSOptions: raw.DNSOptions,
		CgroupParent: raw.Cgroup, AutoRemove: raw.AutoRemove, Runtime: raw.Runtime,
		LogDriver: raw.Log.Type,
	}
	for _, device := range raw.Devices {
		out.Devices = append(out.Devices, ContainerBackupDevice{
			PathOnHost: device.PathOnHost, PathInContainer: device.PathInContainer,
			CgroupPermissions: device.CgroupPermissions,
		})
	}
	return out
}

func projectContainerBindings(raw map[string][]dockerBackupBinding) map[string][]ContainerBackupPortBinding {
	out := make(map[string][]ContainerBackupPortBinding, len(raw))
	for port, bindings := range raw {
		items := make([]ContainerBackupPortBinding, 0, len(bindings))
		for _, binding := range bindings {
			items = append(items, ContainerBackupPortBinding{
				HostIP: binding.HostIP, HostPort: binding.HostPort,
			})
		}
		out[port] = items
	}
	return out
}

func projectContainerMounts(raw []dockerBackupMount) []ContainerBackupMount {
	out := make([]ContainerBackupMount, 0, len(raw))
	for _, mount := range raw {
		out = append(out, ContainerBackupMount{
			Type: mount.Type, Name: mount.Name, Source: mount.Source,
			Destination: mount.Destination, Mode: mount.Mode, RW: mount.RW,
			Propagation: mount.Propagation,
		})
	}
	return out
}

func projectContainerNetworks(raw map[string]dockerBackupNet) []ContainerBackupNetwork {
	names := make([]string, 0, len(raw))
	for name := range raw {
		names = append(names, name)
	}
	sort.Strings(names)
	out := make([]ContainerBackupNetwork, 0, len(names))
	for _, name := range names {
		net := raw[name]
		out = append(out, ContainerBackupNetwork{
			Name: name, NetworkID: net.NetworkID, IPAddress: net.IPAddress,
			MACAddress: net.MacAddress, Aliases: append([]string{}, net.Aliases...),
		})
	}
	return out
}

// copyStringSlice preserves nil: Docker uses null for "keep the image's
// command/entrypoint" and [] for "explicitly empty". A migration bundle must
// not turn the first into the second.
func copyStringSlice(values []string) []string {
	if values == nil {
		return nil
	}
	return append([]string{}, values...)
}

func copyStringMap(raw map[string]string) map[string]string {
	if len(raw) == 0 {
		return nil
	}
	out := make(map[string]string, len(raw))
	for key, value := range raw {
		out[key] = value
	}
	return out
}
