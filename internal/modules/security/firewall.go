package security

// Firewall detection is file-based on purpose. Rule 13 of the architecture
// lint forbids a module from starting a process, and this milestone is read
// only anyway: no ufw, firewall-cmd, nft or iptables command is executed.
// "Enabled" therefore comes from the persistence configuration and the systemd
// unit links, while "active" is reported as unknown when the kernel state
// cannot be read without a command.

import (
	"context"
	"os"
	"path/filepath"
	"strings"
)

// FirewallStatus reports what is installed and what the host says is enabled.
func (m *Module) FirewallStatus(context.Context) FirewallStatus {
	return detectFirewall(m.config())
}

func detectFirewall(d Deps) FirewallStatus {
	backends := []FirewallBackend{
		detectUFW(d.FirewallRoot),
		detectFirewalld(d.FirewallRoot),
		detectNFTables(d.FirewallRoot),
		detectIPTables(d.FirewallRoot),
	}
	out := FirewallStatus{Available: true, Backends: backends, Protection: "inactive"}
	installed := 0
	var active []string
	for _, b := range backends {
		if b.Installed {
			installed++
		}
		if b.Active == "active" {
			active = append(active, b.Name)
		}
	}
	if len(active) > 0 {
		out.Protection = "active"
		out.ActiveBackend = strings.Join(active, ",")
	}
	if installed > 0 && out.Protection != "active" {
		out.Protection = "unknown"
	}
	if installed == 0 {
		out.Reason = "未检测到 ufw、firewalld、nftables 或 iptables"
	}
	return out
}

func detectUFW(root string) FirewallBackend {
	binary := firstExisting(root, "/usr/sbin/ufw", "/usr/bin/ufw")
	configDir := hostPath(root, "/etc/ufw")
	installed := binary != "" || pathExists(configDir)
	enabled, known := ufwEnabled(hostPath(root, "/etc/ufw/ufw.conf"))
	active := "inactive"
	if installed && !known {
		active = "unknown"
	}
	if known && enabled {
		active = "active"
	}
	return FirewallBackend{
		Name: "ufw", Installed: installed, Enabled: enabled, Active: active,
		Binary: binary, Detail: ufwDetail(installed, enabled, known),
	}
}

func ufwDetail(installed, enabled, known bool) string {
	if !installed {
		return "未安装"
	}
	if !known {
		return "已安装；/etc/ufw/ufw.conf 没有可读的 ENABLED 状态"
	}
	if enabled {
		return "/etc/ufw/ufw.conf 记录 ENABLED=yes"
	}
	return "/etc/ufw/ufw.conf 记录 ENABLED=no"
}

func ufwEnabled(path string) (bool, bool) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return false, false
	}
	for _, line := range strings.Split(string(raw), "\n") {
		key, value, ok := strings.Cut(line, "=")
		if !ok || !strings.EqualFold(strings.TrimSpace(key), "ENABLED") {
			continue
		}
		value = strings.ToLower(strings.Trim(strings.TrimSpace(value), `"'`))
		return value == "yes" || value == "true" || value == "1", true
	}
	return false, false
}

func detectFirewalld(root string) FirewallBackend {
	binary := firstExisting(root, "/usr/sbin/firewall-cmd", "/usr/bin/firewall-cmd")
	config := hostPath(root, "/etc/firewalld/firewalld.conf")
	installed := binary != "" || pathExists(hostPath(root, "/etc/firewalld"))
	enabled := unitEnabled(root, "firewalld.service")
	active := "unknown"
	if pathExists(hostPath(root, "/run/firewalld")) ||
		pathExists(hostPath(root, "/run/firewalld.pid")) {
		active = "active"
	}
	if !installed {
		active = "inactive"
	}
	detail := "未安装"
	if installed {
		detail = "已安装；运行态需要 firewall-cmd/systemctl，本版本不执行外部命令"
	}
	if pathExists(config) {
		detail += "；已发现 /etc/firewalld/firewalld.conf"
	}
	return FirewallBackend{
		Name: "firewalld", Installed: installed, Enabled: enabled, Active: active,
		Binary: binary, Detail: detail,
	}
}

func detectNFTables(root string) FirewallBackend {
	binary := firstExisting(root, "/usr/sbin/nft", "/usr/bin/nft")
	config := hostPath(root, "/etc/nftables.conf")
	installed := binary != "" || pathExists(config)
	enabled := unitEnabled(root, "nftables.service")
	active := "unknown"
	if !installed {
		active = "inactive"
	}
	detail := "未安装"
	if installed {
		detail = "已安装；内核规则集需要 nft list ruleset，本版本不执行外部命令"
	}
	if pathExists(config) {
		detail += "；已发现 /etc/nftables.conf"
	}
	return FirewallBackend{
		Name: "nftables", Installed: installed, Enabled: enabled, Active: active,
		Binary: binary, Detail: detail,
	}
}

func detectIPTables(root string) FirewallBackend {
	binary := firstExisting(root, "/usr/sbin/iptables", "/usr/bin/iptables",
		"/usr/sbin/ip6tables", "/usr/bin/ip6tables")
	rules := firstExisting(root, "/etc/iptables/rules.v4", "/etc/sysconfig/iptables")
	installed := binary != "" || rules != ""
	enabled := rules != "" || unitEnabled(root, "netfilter-persistent.service") ||
		unitEnabled(root, "iptables.service")
	active := "unknown"
	if !installed {
		active = "inactive"
	} else if procTableActive(hostPath(root, "/proc/net/ip_tables_names")) {
		active = "active"
	}
	detail := "未安装"
	if installed {
		detail = "已安装；内核规则集只读取 /proc/net/ip_tables_names 的存在性"
	}
	if rules != "" {
		detail += "；已发现持久化规则文件"
	}
	return FirewallBackend{
		Name: "iptables", Installed: installed, Enabled: enabled, Active: active,
		Binary: binary, Detail: detail,
	}
}

func unitEnabled(root, unit string) bool {
	for _, path := range []string{
		"/etc/systemd/system/" + unit,
		"/etc/systemd/system/multi-user.target.wants/" + unit,
		"/etc/systemd/system/sysinit.target.wants/" + unit,
	} {
		if pathExists(hostPath(root, path)) {
			return true
		}
	}
	return false
}

func procTableActive(path string) bool {
	raw, err := os.ReadFile(path)
	return err == nil && strings.TrimSpace(string(raw)) != ""
}

func firstExisting(root string, paths ...string) string {
	for _, p := range paths {
		if pathExists(hostPath(root, p)) {
			return p
		}
	}
	return ""
}

func hostPath(root, absolute string) string {
	if root == "" {
		return absolute
	}
	return filepath.Join(root, strings.TrimPrefix(filepath.ToSlash(absolute), "/"))
}

func pathExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
