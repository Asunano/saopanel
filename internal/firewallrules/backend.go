package firewallrules

// The management-backend selection. Switching this value changes only which
// backend the panel writes to. It runs no host command: no firewall is enabled,
// disabled, reloaded, flushed or taken over. A system takeover is a separate
// high-risk workflow and is not implemented in this build.

import (
	"context"
	"strings"

	"saopanel/internal/firewallstate"
)

// binaryForMode maps a management mode to the binary it needs.
func binaryForMode(mode string) string {
	switch mode {
	case firewallstate.ModeFirewalld:
		return "firewall-cmd"
	case firewallstate.ModeNFTables:
		return "nft"
	}
	return mode
}

// SwitchBackend answers POST /v1/firewall/backend/switch.
func (m *Manager) SwitchBackend(_ context.Context, req BackendSwitchRequest) (BackendSwitchResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	mode := strings.ToLower(strings.TrimSpace(req.Mode))
	if !firewallstate.ValidMode(mode) {
		return BackendSwitchResult{}, codedf(CodeArgsInvalid,
			"mode 必须是 auto、ufw、iptables、ip6tables、firewalld 或 nftables，收到 %q", req.Mode)
	}
	if m.opts.SetMode == nil {
		return BackendSwitchResult{}, coded(CodeUnavailable,
			"管理后端状态存储未初始化")
	}
	previous, err := m.opts.SetMode(mode)
	if err != nil {
		return BackendSwitchResult{}, coded(CodeStateFailed,
			"保存管理后端失败："+err.Error())
	}
	warnings := []string{"仅改变面板写入目标；未停用、启用或接管任何系统防火墙"}
	if mode != firewallstate.ModeAuto && !m.hasBinary(binaryForMode(mode)) {
		warnings = append(warnings,
			"所选管理后端 "+mode+" 未安装；写入规则会返回不支持，直到安装该工具")
	}
	return BackendSwitchResult{
		SchemaVersion: SchemaVersion, Previous: previous, Mode: mode,
		HostChanged: false, Warnings: warnings,
	}, nil
}
