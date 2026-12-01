package security

import (
	"context"
	"encoding/json"

	"saopanel/pkg/protocol"
)

// Caller is the panel → agent door. *nodehub.Hub implements it; the interface
// exists so the module's confirmation flow is testable without a socket.
type Caller interface {
	Call(ctx context.Context, name string, args json.RawMessage) (string, json.RawMessage, error)
}

// SetAgent attaches the node link. The hub is built after the modules, so this
// is the second-half wiring, like site's SetAgent.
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
		return nil, coded(CodeAgentUnavailable, "没有可用的 agent，SSH 加固未执行")
	}
	return c, nil
}

const sshHardenTool = "sec.ssh.harden"

func (m *Module) callSSH(ctx context.Context, req protocol.SSHHardenRequest) (protocol.SSHHardenResult, error) {
	c, err := m.caller()
	if err != nil {
		return protocol.SSHHardenResult{}, err
	}
	raw, err := json.Marshal(req)
	if err != nil {
		return protocol.SSHHardenResult{}, coded(CodeAgentUnavailable, "编码 SSH 请求失败："+err.Error())
	}
	node, out, err := c.Call(ctx, sshHardenTool, raw)
	if err != nil {
		return protocol.SSHHardenResult{}, err
	}
	var res protocol.SSHHardenResult
	if err := json.Unmarshal(out, &res); err != nil {
		return protocol.SSHHardenResult{}, coded(CodeAgentUnavailable, "agent 返回了无法解析的 SSH 结果："+err.Error())
	}
	res.NodeID = node
	return res, nil
}
