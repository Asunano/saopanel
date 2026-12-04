package docker

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"saopanel/internal/dockerctl"
	"saopanel/pkg/protocol"
)

// Caller is the panel-to-agent door. *nodehub.Hub implements it; tests supply
// a fake so no Docker daemon is required.
type Caller interface {
	Call(ctx context.Context, name string, args json.RawMessage) (string, json.RawMessage, error)
}

// SetAgent attaches the node link after the hub exists.
func (m *Module) SetAgent(c Caller) {
	m.mu.Lock()
	m.call = c
	m.mu.Unlock()
}

func (m *Module) caller() (Caller, error) {
	m.mu.RLock()
	c := m.call
	m.mu.RUnlock()
	if c == nil {
		return nil, dockerctl.Coded(protocol.CodeDockerUnavailable, "没有可用的 agent")
	}
	return c, nil
}

// callAgent sends one normalized request and returns the answering node id.
func (m *Module) callAgent(ctx context.Context, req protocol.DockerManageRequest) (string, json.RawMessage, error) {
	// Host provisioning is the one exception: it must work on a machine whose
	// Docker is missing, which is usually also a machine where the module has
	// not been switched on yet.
	if !m.enabled() && !dockerHostAction(req.Action) {
		return "", nil, dockerctl.Coded(protocol.CodeDockerDisabled,
			"Docker 模块默认关闭；在 panel.yaml 设置 docker.enabled: true 并配置白名单")
	}
	if err := dockerctl.NormalizeManageRequest(&req); err != nil {
		return "", nil, err
	}
	c, err := m.caller()
	if err != nil {
		return "", nil, err
	}
	raw, err := json.Marshal(req)
	if err != nil {
		return "", nil, dockerctl.Coded(protocol.CodeDockerError, "无法编码 Docker 请求")
	}
	runCtx, cancel := context.WithTimeout(ctx, dockerctl.Timeout(req.Action)+5*time.Second)
	defer cancel()
	nodeID, out, err := c.Call(runCtx, protocol.DockerTool, raw)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return nodeID, nil, dockerctl.Coded(protocol.CodeDockerTimeout, "Docker 操作超时")
		}
		return nodeID, nil, err
	}
	return nodeID, out, nil
}

func decodeAgent[T any](raw json.RawMessage, what string) (T, error) {
	var out T
	if err := json.Unmarshal(raw, &out); err != nil {
		return out, dockerctl.Coded(protocol.CodeDockerError, "agent 返回了无法解析的"+what)
	}
	return out, nil
}
