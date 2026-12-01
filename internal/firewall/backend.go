package firewall

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"saopanel/pkg/protocol"
)

type backendInfo struct {
	Name   string
	Active bool
}

var ufwVersionPattern = regexp.MustCompile(`(?m)^ufw\s+(\d+)\.(\d+)`)

func (m *Manager) backendLocked(ctx context.Context) (backendInfo, error) {
	if m.opts.Host == nil {
		return backendInfo{}, coded(protocol.CodeFirewallUnavailable, "防火墙执行层未初始化")
	}
	if _, err := m.opts.Host.LookPath("ufw"); err != nil {
		return backendInfo{Name: "ufw"}, coded(protocol.CodeFirewallUFWMissing,
			"主机没有安装 ufw，本版本不支持其他防火墙后端")
	}
	if err := m.checkUFWVersionLocked(ctx); err != nil {
		return backendInfo{Name: "ufw"}, err
	}
	res, err := m.runLocked(ctx, "ufw", "status")
	if err != nil {
		return backendInfo{Name: "ufw"}, coded(protocol.CodeFirewallUnavailable,
			"执行 ufw status 失败："+err.Error())
	}
	status := parseUFWStatus(res.Stdout)
	if status == "active" {
		return backendInfo{Name: "ufw", Active: true}, nil
	}
	if other := m.otherBackendLocked(ctx); other != "" {
		return backendInfo{Name: other}, coded(protocol.CodeFirewallBackendUnsupported,
			"活动防火墙后端是 "+other+"，本版本只能写 ufw")
	}
	return backendInfo{Name: "ufw"}, coded(protocol.CodeFirewallInactive,
		"ufw 已安装但未启用；不会代为 enable")
}

// checkUFWVersionLocked requires ufw >= 0.35. That is the first release with
// the comment option; older builds cannot render "# saopanel:<id>" in status
// numbered, so deleting by marker would be unsafe. Unknown output fails closed.
func (m *Manager) checkUFWVersionLocked(ctx context.Context) error {
	res, err := m.runLocked(ctx, "ufw", "--version")
	if err != nil {
		return coded(protocol.CodeFirewallUnavailable, "执行 ufw --version 失败："+err.Error())
	}
	match := ufwVersionPattern.FindStringSubmatch(res.Stdout)
	if res.ExitCode != 0 || len(match) < 3 {
		return coded(protocol.CodeFirewallBackendUnsupported,
			"无法确认 ufw 版本；需要 ufw >= 0.35 才能在 status numbered 中显示规则注释")
	}
	major, _ := strconv.Atoi(match[1])
	minor, _ := strconv.Atoi(match[2])
	if major == 0 && minor < 35 {
		return coded(protocol.CodeFirewallBackendUnsupported,
			fmt.Sprintf("ufw %d.%d 过旧；需要 >= 0.35 才能按 saopanel 注释安全管理规则",
				major, minor))
	}
	return nil
}

func (m *Manager) otherBackendLocked(ctx context.Context) string {
	if _, err := m.opts.Host.LookPath("systemctl"); err != nil {
		return ""
	}
	for _, unit := range []string{"firewalld", "nftables", "netfilter-persistent", "iptables"} {
		res, err := m.runLocked(ctx, "systemctl", "is-active", unit)
		if err != nil {
			continue
		}
		if res.ExitCode == 0 && strings.TrimSpace(res.Stdout) == "active" {
			return unit
		}
	}
	return ""
}

func (m *Manager) runLocked(ctx context.Context, argv ...string) (ExecResult, error) {
	if m.opts.Host == nil {
		return ExecResult{}, coded(protocol.CodeFirewallUnavailable, "防火墙执行层未初始化")
	}
	runCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	return m.opts.Host.Run(runCtx, argv)
}

func (m *Manager) listNumberedLocked(ctx context.Context) ([]protocol.FirewallManagedRule, []string, error) {
	res, err := m.runLocked(ctx, "ufw", "status", "numbered")
	if err != nil {
		return nil, nil, coded(protocol.CodeFirewallInspectFailed,
			"执行 ufw status numbered 失败："+err.Error())
	}
	if res.ExitCode != 0 {
		return nil, nil, coded(protocol.CodeFirewallInspectFailed,
			"ufw status numbered 返回非零状态："+commandDetail(res))
	}
	rules, warnings := parseUFWStatusNumbered(res.Stdout)
	return rules, warnings, nil
}

func commandDetail(res ExecResult) string {
	text := strings.TrimSpace(res.Stderr)
	if text == "" {
		text = strings.TrimSpace(res.Stdout)
	}
	if len(text) > 300 {
		text = text[:300]
	}
	if text == "" {
		return "exit " + strconv.Itoa(res.ExitCode)
	}
	return text
}

func (m *Manager) newResultLocked() protocol.FirewallResult {
	return protocol.FirewallResult{
		Hostname: m.opts.Hostname,
		Rules:    []protocol.FirewallManagedRule{},
		Warnings: m.warningsLocked(),
	}
}
