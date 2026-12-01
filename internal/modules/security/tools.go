package security

import (
	"context"
	"encoding/json"
	"time"

	"saopanel/internal/core/approval"
	"saopanel/pkg/tool"
)

// readTools is the AI-facing surface. Every tool is RiskRead and idempotent:
// the security center can observe, not repair.
func (m *Module) readTools() []tool.Tool {
	return []tool.Tool{
		{
			Name:       "sec.ports",
			Title:      "本地监听端口",
			Desc:       "监听端口与进程",
			Risk:       tool.RiskRead,
			Idempotent: true,
			Timeout:    10 * time.Second,
			Call:       m.toolPorts,
		},
		{
			Name:       "sec.ssh.audit",
			Title:      "SSH 配置审计",
			Desc:       "SSH 配置审计",
			Risk:       tool.RiskRead,
			Idempotent: true,
			Timeout:    10 * time.Second,
			Call:       m.toolSSH,
		},
		{
			Name:       "sec.baseline",
			Title:      "安全基线汇总",
			Desc:       "安全基线",
			Risk:       tool.RiskRead,
			Idempotent: true,
			Timeout:    15 * time.Second,
			Call:       m.toolBaseline,
		},
		{
			Name:       "sec.firewall.status",
			Title:      "防火墙状态",
			Desc:       "防火墙启用状态",
			Risk:       tool.RiskRead,
			Idempotent: true,
			Timeout:    10 * time.Second,
			Call:       m.toolFirewall,
		},
	}
}

func (m *Module) toolGate(ctx context.Context) error {
	if m.isDisabled() {
		return coded(CodeModuleOff, "security module is disabled")
	}
	// Browser invokes carry the session role. The AI loop calls tools with an
	// empty role because it is a panel subsystem acting for the signed-in
	// administrator; an explicit non-admin role is still refused.
	switch approval.RoleFrom(ctx) {
	case "", "admin":
		return nil
	default:
		return coded(CodeAdminRequired, "administrator role required")
	}
}

func (m *Module) toolPorts(ctx context.Context, _ json.RawMessage) (any, error) {
	if err := m.toolGate(ctx); err != nil {
		return nil, err
	}
	return m.Ports(ctx), nil
}

func (m *Module) toolSSH(ctx context.Context, _ json.RawMessage) (any, error) {
	if err := m.toolGate(ctx); err != nil {
		return nil, err
	}
	return m.SSHAudit(ctx), nil
}

func (m *Module) toolBaseline(ctx context.Context, _ json.RawMessage) (any, error) {
	if err := m.toolGate(ctx); err != nil {
		return nil, err
	}
	return m.Baseline(ctx), nil
}

func (m *Module) toolFirewall(ctx context.Context, _ json.RawMessage) (any, error) {
	if err := m.toolGate(ctx); err != nil {
		return nil, err
	}
	return m.FirewallStatus(ctx), nil
}
