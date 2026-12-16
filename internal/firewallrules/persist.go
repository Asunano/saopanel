package firewallrules

import (
	"context"
	"strings"
)

// persist saves the live ruleset. A failure is data, not an error: the rule is
// already in the kernel, so the caller must report "live but not persisted".
// It never installs a package and never pretends a missing tool is success.
func (m *Manager) persist(ctx context.Context, backend string) (PersistResult, []string) {
	switch backend {
	case "ufw":
		return m.persistUFW(ctx)
	case "iptables", "ip6tables":
		return m.persistNetfilter(ctx, backend)
	case "firewalld":
		return m.persistFirewalld(ctx)
	case "nftables":
		return m.persistNFT(ctx)
	}
	return PersistResult{Attempted: false, Saved: false},
		[]string{"未知的持久化后端：" + backend}
}

func (m *Manager) persistUFW(ctx context.Context) (PersistResult, []string) {
	out := PersistResult{Attempted: true, Tool: "ufw"}
	if _, err := m.opts.Host.LookPath("ufw"); err != nil {
		out.Detail = "主机没有安装 ufw"
		return out, []string{"ufw 不存在，无法确认持久化"}
	}
	res, err := m.run(ctx, "ufw", "status")
	if err != nil {
		out.Detail = err.Error()
		return out, []string{"执行 ufw status 失败，无法确认持久化：" + err.Error()}
	}
	if res.ExitCode != 0 {
		out.Detail = commandDetail(res)
		return out, []string{"ufw status 失败，无法确认持久化"}
	}
	if !strings.Contains(strings.ToLower(res.Stdout), "status: active") {
		out.Detail = "ufw 未启用"
		return out, []string{"ufw 未启用；规则不会被持久化或生效"}
	}
	out.Saved = true
	out.Detail = "ufw 自身持久化规则，无需额外保存"
	return out, nil
}

// persistNetfilter prefers netfilter-persistent (it saves both families), then
// falls back to capturing iptables-save into the fixed /etc/iptables file.
func (m *Manager) persistNetfilter(ctx context.Context, backend string) (PersistResult, []string) {
	out := PersistResult{Attempted: true}
	var warnings []string
	if m.hasBinary("netfilter-persistent") {
		res, err := m.run(ctx, "netfilter-persistent", "save")
		if err == nil && res.ExitCode == 0 {
			out.Saved = true
			out.Tool = "netfilter-persistent"
			return out, nil
		}
		detail := "执行 netfilter-persistent save 失败"
		if err != nil {
			detail += "：" + err.Error()
		} else {
			detail += "：" + commandDetail(res)
		}
		warnings = append(warnings, detail+"；尝试 iptables-save")
	}
	save, file := "iptables-save", "rules.v4"
	if backend == "ip6tables" {
		save, file = "ip6tables-save", "rules.v6"
	}
	if !m.hasBinary(save) {
		out.Detail = "没有 netfilter-persistent 或 " + save
		return out, append(warnings,
			"没有可用的持久化工具；规则重启后可能丢失")
	}
	res, err := m.run(ctx, save)
	if err != nil {
		out.Detail = err.Error()
		return out, append(warnings, "执行 "+save+" 失败："+err.Error())
	}
	if res.ExitCode != 0 {
		out.Detail = commandDetail(res)
		return out, append(warnings, save+" 返回非零状态："+out.Detail)
	}
	path, writeErr := m.opts.Host.WritePersistence(file, []byte(res.Stdout))
	if writeErr != nil {
		out.Detail = writeErr.Error()
		return out, append(warnings, "写入持久化文件失败："+writeErr.Error())
	}
	out.Saved = true
	out.Tool = save
	out.Path = path
	return out, warnings
}

// Persist is the explicit POST /v1/firewall/persist call.
func (m *Manager) Persist(ctx context.Context, req PersistRequest) (PersistResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.opts.Host == nil {
		return PersistResponse{}, coded(CodeUnavailable, "防火墙执行层未初始化")
	}
	backend, err := m.effectiveBackend(req.Backend)
	if err != nil {
		return PersistResponse{}, err
	}
	switch backend {
	case "ufw", "iptables", "ip6tables", "firewalld", "nftables":
	default:
		return PersistResponse{}, coded(CodeArgsInvalid,
			"backend 必须是 ufw、iptables、ip6tables、firewalld 或 nftables")
	}
	out, warnings := m.persist(ctx, backend)
	m.recordPersist(backend, out)
	return PersistResponse{
		SchemaVersion: SchemaVersion, Backend: backend,
		Persist: out, Warnings: ensureWarnings(warnings),
	}, nil
}
