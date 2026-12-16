package dockerctl

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"saopanel/pkg/protocol"
)

const (
	labelComposeProject = "com.docker.compose.project"
	labelComposeService = "com.docker.compose.service"
	labelComposeFiles   = "com.docker.compose.project.config_files"
	labelComposeWorkDir = "com.docker.compose.project.working_dir"
)

type dockerListContainer struct {
	ID      string            `json:"Id"`
	Names   []string          `json:"Names"`
	Image   string            `json:"Image"`
	ImageID string            `json:"ImageID"`
	Command string            `json:"Command"`
	Created int64             `json:"Created"`
	State   string            `json:"State"`
	Status  string            `json:"Status"`
	Ports   []dockerListPort  `json:"Ports"`
	Labels  map[string]string `json:"Labels"`
}

type dockerListPort struct {
	IP          string `json:"IP"`
	PrivatePort int    `json:"PrivatePort"`
	PublicPort  int    `json:"PublicPort"`
	Type        string `json:"Type"`
}

type dockerInspect struct {
	ID           string `json:"Id"`
	Name         string `json:"Name"`
	Created      string `json:"Created"`
	Image        string `json:"Image"`
	Platform     string `json:"Platform"`
	RestartCount int    `json:"RestartCount"`
	State        struct {
		Status     string `json:"Status"`
		Running    bool   `json:"Running"`
		Pid        int    `json:"Pid"`
		ExitCode   int    `json:"ExitCode"`
		StartedAt  string `json:"StartedAt"`
		FinishedAt string `json:"FinishedAt"`
		Health     *struct {
			Status string `json:"Status"`
		} `json:"Health"`
	} `json:"State"`
	Config struct {
		User       string            `json:"User"`
		Image      string            `json:"Image"`
		Cmd        []string          `json:"Cmd"`
		Entrypoint []string          `json:"Entrypoint"`
		Env        []string          `json:"Env"`
		Labels     map[string]string `json:"Labels"`
	} `json:"Config"`
	HostConfig struct {
		RestartPolicy struct {
			Name              string `json:"Name"`
			MaximumRetryCount int    `json:"MaximumRetryCount"`
		} `json:"RestartPolicy"`
		Memory   int64 `json:"Memory"`
		NanoCpus int64 `json:"NanoCpus"`
	} `json:"HostConfig"`
	NetworkSettings struct {
		Networks map[string]jsonNetwork `json:"Networks"`
		Ports    map[string][]struct {
			HostIP   string `json:"HostIp"`
			HostPort string `json:"HostPort"`
		} `json:"Ports"`
	} `json:"NetworkSettings"`
	Mounts []struct {
		Type        string `json:"Type"`
		Name        string `json:"Name"`
		Source      string `json:"Source"`
		Destination string `json:"Destination"`
		Mode        string `json:"Mode"`
		RW          bool   `json:"RW"`
	} `json:"Mounts"`
}

type jsonNetwork struct {
	NetworkID string `json:"NetworkID"`
}

// ListContainers returns the unpaginated list. It is kept for callers such as
// status and Compose; the HTTP/tool path uses ListContainersPage.
func (c *Client) ListContainers(ctx context.Context, all bool) (protocol.DockerContainerList, error) {
	return c.ListContainersPage(ctx, all, "", 0, 0)
}

func (c *Client) fetchContainers(ctx context.Context, all bool) ([]protocol.DockerContainer, error) {
	q := url.Values{}
	if all {
		q.Set("all", "1")
	}
	resp, err := c.do(ctx, http.MethodGet, "/containers/json", q, nil, protocol.CodeDockerContainerNotFound)
	if err != nil {
		return nil, err
	}
	var rows []dockerListContainer
	if err := decodeResponse(resp, &rows); err != nil {
		return nil, err
	}
	out := make([]protocol.DockerContainer, 0, len(rows))
	for _, row := range rows {
		out = append(out, projectListContainer(row))
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Name == out[j].Name {
			return out[i].ID < out[j].ID
		}
		return out[i].Name < out[j].Name
	})
	return out, nil
}

func projectListContainer(row dockerListContainer) protocol.DockerContainer {
	names := cleanNames(row.Names)
	name := ""
	if len(names) > 0 {
		name = names[0]
	}
	project, service, workDir, files := composeLabels(row.Labels)
	managed, appID, appVersion := managedLabels(row.Labels)
	ports := make([]protocol.DockerPort, 0, len(row.Ports))
	for _, p := range row.Ports {
		ports = append(ports, protocol.DockerPort{
			IP: p.IP, PrivatePort: p.PrivatePort, PublicPort: p.PublicPort, Type: p.Type,
		})
	}
	return protocol.DockerContainer{
		ID: row.ID, Name: name, Names: names, Image: row.Image, ImageID: row.ImageID,
		Command: row.Command, Created: row.Created, State: row.State, Status: row.Status,
		Ports: ports, ComposeProject: project, ComposeService: service,
		ComposeWorkingDir: workDir, ComposeConfigFiles: files,
		Managed: managed, AppID: appID, AppVersion: appVersion,
	}
}

// InspectContainer returns a deliberately small projection: no daemon-only
// fields, no response body passthrough, and an environment whose values are
// masked whenever they look like a credential.
func (c *Client) InspectContainer(ctx context.Context, id string) (protocol.DockerContainerDetail, error) {
	ref, err := NormalizeContainerRef(id)
	if err != nil {
		return protocol.DockerContainerDetail{}, err
	}
	resp, err := c.do(ctx, http.MethodGet, "/containers/"+url.PathEscape(ref)+"/json",
		nil, nil, protocol.CodeDockerContainerNotFound)
	if err != nil {
		return protocol.DockerContainerDetail{}, err
	}
	var raw dockerInspect
	if err := decodeResponse(resp, &raw); err != nil {
		return protocol.DockerContainerDetail{}, err
	}
	return projectInspect(raw), nil
}

func projectInspect(raw dockerInspect) protocol.DockerContainerDetail {
	name := cleanName(raw.Name)
	project, service, workDir, files := composeLabels(raw.Config.Labels)
	managed, appID, appVersion := managedLabels(raw.Config.Labels)
	created := parseDockerTime(raw.Created)
	detail := protocol.DockerContainerDetail{
		DockerContainer: protocol.DockerContainer{
			ID: raw.ID, Name: name, Names: []string{name}, Image: raw.Config.Image,
			Created: created, State: raw.State.Status, Status: raw.State.Status,
			RestartCount: raw.RestartCount, Platform: raw.Platform,
			ComposeProject: project, ComposeService: service,
			ComposeWorkingDir: workDir, ComposeConfigFiles: files,
			Managed: managed, AppID: appID, AppVersion: appVersion,
		},
		Entrypoint: raw.Config.Entrypoint, Cmd: raw.Config.Cmd,
		Env:             projectEnv(raw.Config.Env),
		RestartPolicy:   raw.HostConfig.RestartPolicy.Name,
		RestartMaxRetry: raw.HostConfig.RestartPolicy.MaximumRetryCount,
		PID:             raw.State.Pid, ExitCode: raw.State.ExitCode,
		StartedAt: raw.State.StartedAt, FinishedAt: raw.State.FinishedAt,
		User:        raw.Config.User,
		MemoryLimit: raw.HostConfig.Memory, NanoCPUs: raw.HostConfig.NanoCpus,
	}
	if raw.State.Health != nil {
		detail.Health = raw.State.Health.Status
	}
	if len(raw.Image) > 0 {
		detail.ImageID = raw.Image
	}
	for _, m := range raw.Mounts {
		detail.Mounts = append(detail.Mounts, protocol.DockerMount{
			Type: m.Type, Name: m.Name, Source: m.Source,
			Destination: m.Destination, Mode: m.Mode, RW: m.RW,
		})
	}
	for network := range raw.NetworkSettings.Networks {
		detail.Networks = append(detail.Networks, network)
	}
	sort.Strings(detail.Networks)
	detail.Ports = projectInspectPorts(raw.NetworkSettings.Ports)
	return detail
}

// projectInspectPorts flattens the daemon's "80/tcp" -> [{HostIp,HostPort}] map
// into the same rows the list projection returns, so a detail answer carries its
// own published ports. A key with no binding is an exposed port that is not
// published, which the list row reports with a zero public port too.
func projectInspectPorts(raw map[string][]struct {
	HostIP   string `json:"HostIp"`
	HostPort string `json:"HostPort"`
}) []protocol.DockerPort {
	out := make([]protocol.DockerPort, 0, len(raw))
	for key, bindings := range raw {
		privatePort, kind := splitPortKey(key)
		if len(bindings) == 0 {
			out = append(out, protocol.DockerPort{PrivatePort: privatePort, Type: kind})
			continue
		}
		for _, binding := range bindings {
			publicPort, _ := strconv.Atoi(binding.HostPort)
			out = append(out, protocol.DockerPort{
				IP: binding.HostIP, PrivatePort: privatePort,
				PublicPort: publicPort, Type: kind,
			})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].PrivatePort != out[j].PrivatePort {
			return out[i].PrivatePort < out[j].PrivatePort
		}
		if out[i].Type != out[j].Type {
			return out[i].Type < out[j].Type
		}
		if out[i].IP != out[j].IP {
			return out[i].IP < out[j].IP
		}
		return out[i].PublicPort < out[j].PublicPort
	})
	return out
}

// splitPortKey reads the daemon's "<port>/<proto>" key. A key the daemon did not
// write in that shape is reported as a zero port with the whole key as its type,
// which no caller can mistake for a published binding.
func splitPortKey(key string) (int, string) {
	number, kind, ok := strings.Cut(key, "/")
	if !ok {
		return 0, key
	}
	port, err := strconv.Atoi(number)
	if err != nil {
		return 0, key
	}
	return port, kind
}

// ContainerName resolves an id or name for the allowlist check.
func (c *Client) ContainerName(ctx context.Context, id string) (string, error) {
	detail, err := c.InspectContainer(ctx, id)
	if err != nil {
		return "", err
	}
	return detail.Name, nil
}

// Lifecycle starts, stops or restarts one container.
func (c *Client) Lifecycle(ctx context.Context, action, id string) (protocol.DockerContainerAction, error) {
	if action != protocol.DockerActionStart && action != protocol.DockerActionStop &&
		action != protocol.DockerActionRestart {
		return protocol.DockerContainerAction{}, Coded(protocol.CodeDockerUnsupported, "不支持的容器操作")
	}
	ref, err := NormalizeContainerRef(id)
	if err != nil {
		return protocol.DockerContainerAction{}, err
	}
	path := "/containers/" + url.PathEscape(ref) + "/" + strings.TrimPrefix(action, "docker.")
	resp, err := c.do(ctx, http.MethodPost, path, nil, nil, protocol.CodeDockerContainerNotFound)
	if err != nil {
		return protocol.DockerContainerAction{}, err
	}
	defer resp.Body.Close()
	if _, err := readAndDiscard(resp); err != nil {
		return protocol.DockerContainerAction{}, err
	}
	c.invalidateContainerCache()
	return protocol.DockerContainerAction{ID: ref, Action: action}, nil
}

// RemoveContainer requires the resolved container name as typed confirmation.
// The agent verifies it again, so a panel bug cannot delete the wrong container.
// removeVolumes maps onto the Engine's DELETE ?v=1, which removes the anonymous
// volumes Docker created for that container; named volumes always survive.
func (c *Client) RemoveContainer(ctx context.Context, id, confirm string, force, removeVolumes bool) (protocol.DockerRemoveResult, error) {
	ref, err := NormalizeContainerRef(id)
	if err != nil {
		return protocol.DockerRemoveResult{}, err
	}
	confirm, err = NormalizeConfirm(confirm)
	if err != nil {
		return protocol.DockerRemoveResult{}, err
	}
	name, err := c.ContainerName(ctx, ref)
	if err != nil {
		return protocol.DockerRemoveResult{}, err
	}
	if name == "" || confirm != name {
		return protocol.DockerRemoveResult{}, Coded(protocol.CodeDockerConfirmInvalid, "请准确输入容器名称确认删除")
	}
	q := url.Values{}
	if force {
		q.Set("force", "1")
	}
	if removeVolumes {
		q.Set("v", "1")
	}
	resp, err := c.do(ctx, http.MethodDelete, "/containers/"+url.PathEscape(ref),
		q, nil, protocol.CodeDockerContainerNotFound)
	if err != nil {
		return protocol.DockerRemoveResult{}, err
	}
	defer resp.Body.Close()
	if _, err := readAndDiscard(resp); err != nil {
		return protocol.DockerRemoveResult{}, err
	}
	c.invalidateContainerCache()
	c.invalidateImageCache()
	return protocol.DockerRemoveResult{
		ID: ref, Name: name, Removed: true, RemovedVolumes: removeVolumes,
	}, nil
}

func composeLabels(labels map[string]string) (project, service, workDir string, files []string) {
	if labels == nil {
		return "", "", "", nil
	}
	project = strings.TrimSpace(labels[labelComposeProject])
	service = strings.TrimSpace(labels[labelComposeService])
	workDir = strings.TrimSpace(labels[labelComposeWorkDir])
	raw := strings.TrimSpace(labels[labelComposeFiles])
	if raw == "" {
		return project, service, workDir, nil
	}
	for _, item := range strings.Split(raw, ",") {
		if item = strings.TrimSpace(item); item != "" {
			files = append(files, item)
		}
	}
	return project, service, workDir, files
}

func cleanNames(names []string) []string {
	out := make([]string, 0, len(names))
	for _, name := range names {
		if name = cleanName(name); name != "" {
			out = append(out, name)
		}
	}
	return out
}

func cleanName(name string) string {
	return strings.TrimPrefix(strings.TrimSpace(name), "/")
}

func parseDockerTime(raw string) int64 {
	t, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil {
		return 0
	}
	return t.Unix()
}

func managedLabels(labels map[string]string) (bool, string, string) {
	if labels == nil || labels[protocol.DockerLabelManaged] != "true" {
		return false, "", ""
	}
	return true, strings.TrimSpace(labels[protocol.DockerLabelApp]),
		strings.TrimSpace(labels[protocol.DockerLabelVersion])
}

func readAndDiscard(resp *http.Response) (int64, error) {
	n, err := io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return 0, responseReadError(resp, err, "读取 Docker 响应失败")
	}
	return n, nil
}
