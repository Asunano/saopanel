package dockerctl

// Container creation is kept in dockerctl so the app installer never composes
// raw Engine JSON. The accepted fields are a small allow-list; privileged,
// host-network, capabilities and arbitrary HostConfig are not expressible.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"saopanel/pkg/protocol"
)

// ContainerSpec is the create request the installer may express.
type ContainerSpec struct {
	Name        string
	Image       string
	Cmd         []string
	Env         []string
	Labels      map[string]string
	Binds       []string
	Ports       []PortBinding
	Restart     string
	Healthcheck *Healthcheck
}

// PortBinding is one published port.
type PortBinding struct {
	HostIP        string
	HostPort      int
	ContainerPort int
	Protocol      string
}

// Healthcheck is a daemon-side health command.
type Healthcheck struct {
	Test        []string
	Interval    time.Duration
	Timeout     time.Duration
	Retries     int
	StartPeriod time.Duration
}

// CreateContainer creates, but does not start, one container.
func (c *Client) CreateContainer(ctx context.Context, spec ContainerSpec) (string, error) {
	name, err := NormalizeContainerRef(spec.Name)
	if err != nil {
		return "", err
	}
	image, err := NormalizeImageRef(spec.Image)
	if err != nil {
		return "", err
	}
	body, err := containerCreateBody(spec, image)
	if err != nil {
		return "", err
	}
	q := url.Values{"name": {name}}
	resp, err := c.do(ctx, http.MethodPost, "/containers/create", q, body, protocol.CodeDockerContainerNotFound)
	if err != nil {
		return "", err
	}
	var out struct {
		ID       string   `json:"Id"`
		Warnings []string `json:"Warnings"`
	}
	if err := decodeResponse(resp, &out); err != nil {
		return "", err
	}
	if strings.TrimSpace(out.ID) == "" {
		return "", Coded(protocol.CodeDockerError, "Docker 未返回新容器 ID")
	}
	c.invalidateContainerCache()
	return out.ID, nil
}

func containerCreateBody(spec ContainerSpec, image string) ([]byte, error) {
	exposed := map[string]struct{}{}
	bindings := map[string][]map[string]string{}
	for _, port := range spec.Ports {
		proto := port.Protocol
		if proto == "" {
			proto = "tcp"
		}
		key := strconv.Itoa(port.ContainerPort) + "/" + proto
		exposed[key] = struct{}{}
		if port.HostPort > 0 {
			bindings[key] = append(bindings[key], map[string]string{
				"HostIp": port.HostIP, "HostPort": strconv.Itoa(port.HostPort),
			})
		}
	}
	health := map[string]any(nil)
	if spec.Healthcheck != nil {
		h := spec.Healthcheck
		health = map[string]any{
			"Test": h.Test, "Interval": int64(h.Interval), "Timeout": int64(h.Timeout),
			"Retries": h.Retries, "StartPeriod": int64(h.StartPeriod),
		}
	}
	req := map[string]any{
		"Image":        image,
		"Cmd":          spec.Cmd,
		"Env":          spec.Env,
		"Labels":       spec.Labels,
		"ExposedPorts": exposed,
		"HostConfig": map[string]any{
			"Binds":        spec.Binds,
			"PortBindings": bindings,
			"RestartPolicy": map[string]any{
				"Name": spec.Restart,
			},
		},
	}
	if health != nil {
		req["Healthcheck"] = health
	}
	var buf bytes.Buffer
	if err := json.NewEncoder(&buf).Encode(req); err != nil {
		return nil, Coded(protocol.CodeDockerRequestInvalid, "无法编码容器创建请求")
	}
	return buf.Bytes(), nil
}

// StartContainer starts one container.
func (c *Client) StartContainer(ctx context.Context, id string) error {
	_, err := c.Lifecycle(ctx, protocol.DockerActionStart, id)
	return err
}

// StopContainer stops one container.
func (c *Client) StopContainer(ctx context.Context, id string) error {
	_, err := c.Lifecycle(ctx, protocol.DockerActionStop, id)
	return err
}

// RemoveContainerByID is the installer's uninstall path: the panel already
// resolved the container by name and label, so no second typed confirmation is
// asked for here.
func (c *Client) RemoveContainerByID(ctx context.Context, id string, force bool) error {
	ref, err := NormalizeContainerRef(id)
	if err != nil {
		return err
	}
	q := url.Values{}
	if force {
		q.Set("force", "1")
	}
	resp, err := c.do(ctx, http.MethodDelete, "/containers/"+url.PathEscape(ref),
		q, nil, protocol.CodeDockerContainerNotFound)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if _, err := readAndDiscard(resp); err != nil {
		return err
	}
	c.invalidateContainerCache()
	c.invalidateImageCache()
	return nil
}

// RenameContainer renames one container.
func (c *Client) RenameContainer(ctx context.Context, id, name string) error {
	ref, err := NormalizeContainerRef(id)
	if err != nil {
		return err
	}
	name, err = NormalizeContainerRef(name)
	if err != nil {
		return err
	}
	q := url.Values{"name": {name}}
	resp, err := c.do(ctx, http.MethodPost, "/containers/"+url.PathEscape(ref)+"/rename",
		q, nil, protocol.CodeDockerContainerNotFound)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if _, err := readAndDiscard(resp); err != nil {
		return err
	}
	c.invalidateContainerCache()
	return nil
}

// WaitHealthy waits until a container is running and, when a health check is
// configured, healthy. Without one it observes a one-second settle window so an
// immediate crash is not mistaken for a successful start.
func (c *Client) WaitHealthy(ctx context.Context, id string, timeout time.Duration) error {
	waitCtx := ctx
	cancel := func() {}
	if timeout > 0 {
		waitCtx, cancel = context.WithTimeout(ctx, timeout)
	}
	defer cancel()
	var runningSince time.Time
	for {
		detail, err := c.InspectContainer(waitCtx, id)
		if err != nil {
			return err
		}
		switch detail.State {
		case "exited", "dead":
			return Coded(protocol.CodeDockerConflict,
				fmt.Sprintf("容器启动后退出：%s（exit %d）", detail.State, detail.ExitCode))
		}
		if detail.Health == "healthy" {
			return nil
		}
		if detail.Health == "unhealthy" {
			return Coded(protocol.CodeDockerConflict, "容器健康检查未通过")
		}
		if detail.Health == "" && detail.State == "running" {
			if runningSince.IsZero() {
				runningSince = c.now()
			} else if c.now().Sub(runningSince) >= time.Second {
				return nil
			}
		} else {
			runningSince = time.Time{}
		}
		if err := c.sleep(waitCtx, 250*time.Millisecond); err != nil {
			return Coded(protocol.CodeDockerTimeout, "等待容器健康检查超时")
		}
	}
}

// FindManagedContainers lists containers carrying this app's managed label.
func (c *Client) FindManagedContainers(ctx context.Context, appID string) ([]protocol.DockerContainer, error) {
	rows, err := c.cachedContainers(ctx, true)
	if err != nil {
		return nil, err
	}
	var out []protocol.DockerContainer
	for _, row := range rows {
		if row.Managed && row.AppID == appID {
			out = append(out, row)
		}
	}
	return out, nil
}
