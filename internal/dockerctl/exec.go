package dockerctl

// Container exec. The panel sends a container reference and a shell name from a
// closed set; the agent turns that into one exec instance and attaches to it.
// Nothing here accepts an argv from the caller, and no docker CLI is involved:
// the stream is the Engine API's hijacked connection.

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"saopanel/pkg/protocol"
)

// execShells is the closed set. "sh" is first because it is the one shell that
// exists in nearly every image; a distroless image has none and reports it.
var execShells = map[string]string{
	"":     "/bin/sh",
	"sh":   "/bin/sh",
	"bash": "/bin/bash",
	"ash":  "/bin/ash",
}

// NormalizeExecShell maps a requested shell name onto a fixed path.
func NormalizeExecShell(name string) (string, error) {
	path, ok := execShells[strings.TrimSpace(name)]
	if !ok {
		return "", requestInvalid("容器终端只支持 sh、bash 或 ash")
	}
	return path, nil
}

// CreateExec registers one interactive exec with a TTY.
func (c *Client) CreateExec(ctx context.Context, container, shell string) (string, error) {
	ref, err := NormalizeContainerRef(container)
	if err != nil {
		return "", err
	}
	shellPath, err := NormalizeExecShell(shell)
	if err != nil {
		return "", err
	}
	body, err := json.Marshal(map[string]any{
		"AttachStdin": true, "AttachStdout": true, "AttachStderr": true,
		"Tty": true, "Cmd": []string{shellPath},
	})
	if err != nil {
		return "", Coded(protocol.CodeDockerRequestInvalid, "无法编码容器终端请求")
	}
	resp, err := c.do(ctx, http.MethodPost, "/containers/"+url.PathEscape(ref)+"/exec",
		nil, body, protocol.CodeDockerContainerNotFound)
	if err != nil {
		return "", err
	}
	var out struct {
		ID string `json:"Id"`
	}
	if err := decodeResponse(resp, &out); err != nil {
		return "", err
	}
	if strings.TrimSpace(out.ID) == "" {
		return "", Coded(protocol.CodeDockerError, "Docker 未返回 exec id")
	}
	return out.ID, nil
}

// StartExec attaches to the exec and returns the raw stream. The caller owns the
// connection; closing it ends the process the same way closing a terminal does.
func (c *Client) StartExec(ctx context.Context, execID string) (io.ReadWriteCloser, error) {
	if err := c.ensureVersion(ctx); err != nil {
		return nil, err
	}
	c.mu.Lock()
	apiVersion := c.apiVersionLocked()
	c.mu.Unlock()
	target := c.baseURL + "/v" + apiVersion + "/exec/" + url.PathEscape(execID) + "/start"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target,
		strings.NewReader(`{"Detach":false,"Tty":true}`))
	if err != nil {
		return nil, Coded(protocol.CodeDockerRequestInvalid, "无法构造 exec 请求")
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Connection", "Upgrade")
	req.Header.Set("Upgrade", "tcp")
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, transportError(ctx, err)
	}
	if resp.StatusCode != http.StatusSwitchingProtocols {
		defer resp.Body.Close()
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
		return nil, httpErrorFor(resp.StatusCode, protocol.CodeDockerContainerNotFound,
			daemonMessage(raw), true)
	}
	stream, ok := resp.Body.(io.ReadWriteCloser)
	if !ok {
		_ = resp.Body.Close()
		return nil, Coded(protocol.CodeDockerError, "无法建立容器终端流")
	}
	return stream, nil
}

// ContainerUser is the user the image configures. An empty value means the
// daemon default, which is root.
func (c *Client) ContainerUser(ctx context.Context, container string) (string, error) {
	detail, err := c.InspectContainer(ctx, container)
	if err != nil {
		return "", err
	}
	return detail.User, nil
}

// ResizeExec changes the TTY size of a running exec.
func (c *Client) ResizeExec(ctx context.Context, execID string, cols, rows uint16) error {
	q := url.Values{"w": {strconv.Itoa(int(cols))}, "h": {strconv.Itoa(int(rows))}}
	resp, err := c.do(ctx, http.MethodPost, "/exec/"+url.PathEscape(execID)+"/resize",
		q, nil, "")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, err = readAndDiscard(resp)
	return err
}

// ExecExit reports whether the exec is still running and, once it is not, its
// exit code.
func (c *Client) ExecExit(ctx context.Context, execID string) (bool, int, error) {
	resp, err := c.do(ctx, http.MethodGet, "/exec/"+url.PathEscape(execID)+"/json", nil, nil, "")
	if err != nil {
		return false, 0, err
	}
	var out struct {
		Running  bool `json:"Running"`
		ExitCode int  `json:"ExitCode"`
	}
	if err := decodeResponse(resp, &out); err != nil {
		return false, 0, err
	}
	return out.Running, out.ExitCode, nil
}
