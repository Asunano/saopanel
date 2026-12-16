package firewallrules

// The read-only persistence status: what the last save attempt did, and which
// save path each installed backend would use. No package is installed here.

import (
	"context"
	"strings"
)

// PersistStatus answers GET /v1/firewall/persist. It reads only binary
// availability and the recorded history; it runs no save.
func (m *Manager) PersistStatus(ctx context.Context) (PersistStatusResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.opts.Host == nil {
		return PersistStatusResponse{}, coded(CodeUnavailable, "防火墙执行层未初始化")
	}
	out := PersistStatusResponse{
		SchemaVersion: SchemaVersion,
		Backends:      []PersistBackend{},
		Warnings:      []string{},
	}
	if last := m.lastSave(); last != nil {
		out.LastSave = &PersistStatus{
			Backend: last.Backend, Attempted: last.Attempted, Saved: last.Saved,
			Tool: last.Tool, Path: last.Path, Detail: last.Detail, At: last.At,
		}
	}
	out.Backends = append(out.Backends, m.persistBackendStatus("ufw"))
	if m.hasBinary("netfilter-persistent") {
		out.Backends = append(out.Backends, PersistBackend{
			Backend: "iptables", Installed: true, Available: true,
			Tool:   "netfilter-persistent",
			Detail: "netfilter-persistent save 同时保存 v4/v6",
		})
	} else {
		out.Backends = append(out.Backends, m.persistBackendStatus("iptables"))
		out.Backends = append(out.Backends, m.persistBackendStatus("ip6tables"))
	}
	out.Backends = append(out.Backends, m.persistBackendStatus("firewalld"))
	out.Backends = append(out.Backends, m.persistBackendStatus("nftables"))
	return out, nil
}

func (m *Manager) persistBackendStatus(backend string) PersistBackend {
	out := PersistBackend{Backend: backend}
	switch backend {
	case "ufw":
		if !m.hasBinary("ufw") {
			out.Detail = "主机没有安装 ufw"
			return out
		}
		return PersistBackend{
			Backend: "ufw", Installed: true, Available: true, Tool: "ufw",
			Detail: "ufw 自身持久化规则，无需 netfilter 保存",
		}
	case "firewalld":
		if !m.hasBinary("firewall-cmd") {
			out.Detail = "主机没有安装 firewalld"
			return out
		}
		return PersistBackend{
			Backend: "firewalld", Installed: true, Available: true,
			Tool:   "firewall-cmd",
			Detail: "firewalld 自身持久化：--permanent 配置 + reload",
		}
	case "nftables":
		if !m.hasBinary("nft") {
			out.Detail = "主机没有安装 nftables（nft）"
			return out
		}
		return PersistBackend{
			Backend: "nftables", Installed: true, Available: true, Tool: "nft",
			Path:   NFTPersistencePath,
			Detail: "只导出 table inet saopanel 到固定片段；不覆盖 /etc/nftables.conf",
		}
	}
	save, file := "iptables-save", "rules.v4"
	if backend == "ip6tables" {
		save, file = "ip6tables-save", "rules.v6"
	}
	out.Installed = m.hasBinary(save)
	out.Available = out.Installed
	out.Tool = save
	out.Path = persistenceDisplayPath(file)
	if !out.Installed {
		out.Detail = "没有 " + save + "，规则重启后可能丢失；本版本不会自动安装"
	}
	return out
}

// persistenceDisplayPath mirrors the host adapter's fixed distro choice. It is
// display-only: the actual write path is chosen and allowlisted by the host.
func persistenceDisplayPath(name string) string {
	if strings.TrimSpace(name) == "rules.v6" {
		return "/etc/iptables/rules.v6"
	}
	return "/etc/iptables/rules.v4"
}
