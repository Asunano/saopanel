package security

import (
	"context"
	"encoding/json"

	"saopanel/pkg/protocol"
)

const firewallTool = "sec.firewall"

func (m *Module) firewallCaller() (Caller, error) {
	m.mu.RLock()
	c := m.call
	m.mu.RUnlock()
	if c == nil {
		return nil, coded(CodeAgentUnavailable, "没有可用的 agent，防火墙操作未执行")
	}
	return c, nil
}

func (m *Module) callFirewall(ctx context.Context, req protocol.FirewallRequest) (protocol.FirewallResult, error) {
	c, err := m.firewallCaller()
	if err != nil {
		return protocol.FirewallResult{}, err
	}
	raw, err := json.Marshal(req)
	if err != nil {
		return protocol.FirewallResult{}, coded(CodeAgentUnavailable, "编码防火墙请求失败："+err.Error())
	}
	node, out, err := c.Call(ctx, firewallTool, raw)
	if err != nil {
		return protocol.FirewallResult{}, err
	}
	var res protocol.FirewallResult
	if err := json.Unmarshal(out, &res); err != nil {
		return protocol.FirewallResult{}, coded(CodeAgentUnavailable,
			"agent 返回了无法解析的防火墙结果："+err.Error())
	}
	res.NodeID = node
	return res, nil
}
