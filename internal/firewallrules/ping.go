package firewallrules

// P13-3 ping toggle. The switch is the two Linux ICMP sysctls, never a UFW rule:
// an allow/deny for proto icmp would not control the kernel's echo reply.
//
// Live change: `sysctl -w <fixed key>=0|1`. Persistence: replace the fixed
// /etc/sysctl.d/99-saopanel.conf drop-in. The package never installs procps and
// never writes any other sysctl file.

import (
	"context"
	"strings"
)

const (
	pingIPv4Path = "/proc/sys/net/ipv4/icmp_echo_ignore_all"
	pingIPv6Path = "/proc/sys/net/ipv6/icmp_echo_ignore_all"
	pingIPv4Key  = "net.ipv4.icmp_echo_ignore_all"
	pingIPv6Key  = "net.ipv6.icmp_echo_ignore_all"
)

// Ping answers POST /v1/firewall/ping.
func (m *Manager) Ping(ctx context.Context, req PingRequest) (PingResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.opts.Host == nil {
		return PingResult{}, coded(CodeUnavailable, "防火墙执行层未初始化")
	}
	if req.Enabled == nil {
		return PingResult{}, coded(CodeArgsInvalid, "enabled 必须是 true 或 false")
	}
	desired := pingValue(*req.Enabled)
	result := PingResult{
		SchemaVersion: SchemaVersion, Enabled: *req.Enabled,
		Warnings: []string{},
	}
	before4, err := m.readPingValue(pingIPv4Path)
	if err != nil {
		return PingResult{}, err
	}
	result.IPv4 = PingFamily{Path: pingIPv4Path, Before: before4, After: before4}
	if before4 != desired {
		if err := m.setPingValue(ctx, pingIPv4Key, desired, &result.IPv4); err != nil {
			return PingResult{}, err
		}
	}
	ipv6, warnings := m.togglePingIPv6(ctx, desired)
	result.IPv6 = ipv6
	result.Warnings = append(result.Warnings, warnings...)
	if ipv6 != nil && ipv6.After != desired && result.IPv4.Changed {
		rollback := m.rollbackPingIPv4(ctx, before4)
		if !rollback.OK {
			return PingResult{}, coded(CodeApplyFailed,
				"IPv6 ping 设置失败且 IPv4 回滚失败："+rollback.Detail)
		}
		return PingResult{}, coded(CodeApplyFailed,
			"IPv6 ping 设置失败；已回滚 IPv4 设置")
	}
	includeIPv6 := result.IPv6 != nil && result.IPv6.After == desired
	result.Persist = m.persistPing(*req.Enabled, includeIPv6)
	if !result.Persist.Saved && result.Persist.Attempted {
		result.Warnings = append(result.Warnings,
			"ping 已在线生效但未写入 /etc/sysctl.d/99-saopanel.conf；重启后可能恢复")
	}
	return result, nil
}

func pingValue(enabled bool) string {
	if enabled {
		return "0"
	}
	return "1"
}

func (m *Manager) readPingValue(path string) (string, error) {
	raw, err := m.opts.Host.ReadFile(path)
	if err != nil {
		return "", coded(CodeInspectFailed, "无法读取 "+path+"："+err.Error())
	}
	value := strings.TrimSpace(string(raw))
	if value != "0" && value != "1" {
		return "", coded(CodeInspectFailed, path+" 的值不是 0 或 1")
	}
	return value, nil
}

func (m *Manager) setPingValue(ctx context.Context, key, value string, family *PingFamily) error {
	res, err := m.run(ctx, "sysctl", "-w", key+"="+value)
	if err != nil {
		return coded(CodeApplyFailed, "执行 sysctl -w "+key+" 失败："+err.Error())
	}
	if res.ExitCode != 0 {
		return coded(CodeApplyFailed,
			"sysctl -w "+key+" 返回非零状态："+commandDetail(res))
	}
	after, err := m.readPingValue(family.Path)
	if err != nil {
		return err
	}
	if after != value {
		return coded(CodeApplyFailed, key+" 写入后仍为 "+after)
	}
	family.After = after
	family.Changed = after != family.Before
	return nil
}

// togglePingIPv6 skips a host without the IPv6 key. A present key that cannot
// be set is a warning here; the caller then rolls IPv4 back.
func (m *Manager) togglePingIPv6(ctx context.Context, desired string) (*PingFamily, []string) {
	before, err := m.readPingValue(pingIPv6Path)
	if err != nil {
		return nil, []string{"主机没有可读的 IPv6 ping 设置；只切换 IPv4"}
	}
	family := &PingFamily{Path: pingIPv6Path, Before: before, After: before}
	if before == desired {
		return family, nil
	}
	if err := m.setPingValue(ctx, pingIPv6Key, desired, family); err != nil {
		family.After = before
		return family, []string{"IPv6 ping 设置失败：" + err.Error()}
	}
	return family, nil
}

func (m *Manager) rollbackPingIPv4(ctx context.Context, before string) Rollback {
	out := Rollback{Attempted: true}
	res, err := m.run(ctx, "sysctl", "-w", pingIPv4Key+"="+before)
	if err != nil {
		out.Detail = err.Error()
		return out
	}
	if res.ExitCode != 0 {
		out.Detail = commandDetail(res)
		return out
	}
	out.OK = true
	out.Detail = "已恢复 IPv4 ping=" + before
	return out
}

// persistPing replaces the panel-owned drop-in. The file is fixed: the host
// adapter refuses any other path. An absent IPv6 key is left out so a host
// without IPv6 does not boot with an unreadable setting.
func (m *Manager) persistPing(enabled, includeIPv6 bool) SysctlPersist {
	out := SysctlPersist{Attempted: true}
	var b strings.Builder
	b.WriteString("# Managed by saopanel: ICMP echo toggle. Do not edit; rewrite from the panel.\n")
	value := pingValue(enabled)
	b.WriteString(pingIPv4Key + "=" + value + "\n")
	if includeIPv6 {
		b.WriteString(pingIPv6Key + "=" + value + "\n")
	}
	path, err := m.opts.Host.WriteSysctlFile([]byte(b.String()))
	if err != nil {
		out.Detail = err.Error()
		return out
	}
	out.Saved = true
	out.Path = path
	return out
}
