package firewallinventory

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"saopanel/internal/firewallstate"
)

// Inspect reads every backend once. A backend that is missing or unreadable is
// a row plus a warning, never a failed inventory: the production host has no
// ufw and the page must still show iptables and Docker.
func (m *Manager) Inspect(ctx context.Context) (Inventory, error) {
	return m.inspect(ctx, false)
}

// InspectStatus is Inspect plus one local listener scan, used for the rule
// status column. It runs the same single ss command the scan route uses and
// reuses its result there, so asking both questions costs one scan.
func (m *Manager) InspectStatus(ctx context.Context) (Inventory, error) {
	return m.inspect(ctx, true)
}

func (m *Manager) inspect(ctx context.Context, withScan bool) (Inventory, error) {
	if m.opts.Host == nil {
		return Inventory{}, errors.New("firewall inventory: host is not wired")
	}
	inv := NewInventory(m.opts.Now(), m.opts.Hostname)
	m.inspectUFW(ctx, &inv)
	m.inspectIPTables(ctx, &inv, false)
	m.inspectIPTables(ctx, &inv, true)
	m.inspectFirewalld(ctx, &inv)
	m.inspectNFT(ctx, &inv)
	m.inspectDocker(ctx, &inv)
	if forward := strings.TrimSpace(m.readFile("/proc/sys/net/ipv4/ip_forward")); forward != "" &&
		forward != "1" && len(inv.Forwards) > 0 {
		inv.AddWarning("检测到端口转发，但 /proc/sys/net/ipv4/ip_forward 不是 1；转发可能不生效（只读提示，不修改）")
	}
	m.mergeRuleMetadata(&inv)
	inv.Available = true
	finalize(&inv, m.configuredMode())
	if withScan {
		scan := m.scanInventory(ctx, &inv)
		inv.Scan = &scan
		for _, warning := range m.applyRuleStatus(&inv, &scan) {
			inv.AddWarning(warning)
		}
	} else {
		applyPersistedStatus(&inv)
	}
	return inv, nil
}

// configuredMode is the persisted panel write target. It is deliberately
// separate from the detection verdict: choosing ufw while iptables is also
// active changes what the panel writes, not what the host runs.
func (m *Manager) configuredMode() string {
	if m.opts.Mode == nil {
		return firewallstate.ModeAuto
	}
	return firewallstate.NormalizeMode(m.opts.Mode())
}

func (m *Manager) inspectUFW(ctx context.Context, inv *Inventory) {
	b := Backend{Name: "ufw", Family: "both", Persistence: "unknown"}
	if !m.lookPath("ufw") {
		b.Reason = "binary_missing"
		inv.Backends = append(inv.Backends, b)
		return
	}
	b.Installed = true
	if res, err := m.run(ctx, "ufw", "--version"); err == nil {
		b.Version = versionNumber(res.Stdout)
	}
	b.Service = "ufw"
	b.ServiceActive, b.ServiceEnabled = m.serviceState(ctx, "ufw")
	verbose, err := m.run(ctx, "ufw", "status", "verbose")
	if err != nil || verbose.ExitCode != 0 {
		b.Reason = "status_failed"
		inv.AddWarning("ufw 已安装，但 ufw status verbose 读取失败；状态未知")
		inv.Backends = append(inv.Backends, b)
		return
	}
	status := parseUFWStatus(verbose.Stdout)
	b.Active = status == "active"
	if status == "" {
		b.Reason = "status_unknown"
		inv.AddWarning("ufw 状态行无法解析；不会把它当作已启用")
	}
	if b.Active {
		b.Persistence = "native"
	} else if strings.Contains(m.readFile("/etc/ufw/ufw.conf"), "ENABLED=yes") {
		b.Persistence = "native"
	} else {
		b.Persistence = "none"
	}
	inv.Defaults = append(inv.Defaults, parseUFWDefaults(verbose.Stdout)...)
	numbered, nerr := m.run(ctx, "ufw", "status", "numbered")
	if nerr == nil && numbered.ExitCode == 0 {
		rules, warnings := parseUFWNumbered(numbered.Stdout)
		inv.Rules = append(inv.Rules, rules...)
		for _, warning := range warnings {
			inv.AddWarning(warning)
		}
		b.RuntimeRules = len(rules) > 0
	}
	b.RuleCount = len(inv.Rules)
	inv.Backends = append(inv.Backends, b)
}

func (m *Manager) inspectFirewalld(ctx context.Context, inv *Inventory) {
	b := Backend{Name: "firewalld", Family: "both", Persistence: "unknown"}
	if !m.lookPath("firewall-cmd") {
		b.Reason = "binary_missing"
		inv.Backends = append(inv.Backends, b)
		return
	}
	b.Installed = true
	if res, err := m.run(ctx, "firewall-cmd", "--version"); err == nil {
		b.Version = versionNumber(res.Stdout)
	}
	b.Service = "firewalld"
	b.ServiceActive, b.ServiceEnabled = m.serviceState(ctx, "firewalld")
	state, err := m.run(ctx, "firewall-cmd", "--state")
	running := err == nil && state.ExitCode == 0 &&
		strings.EqualFold(strings.TrimSpace(state.Stdout), "running")
	b.Active = running || b.ServiceActive
	if b.Active {
		b.Persistence = "native"
	} else {
		b.Reason = "inactive"
	}
	zones, zerr := m.run(ctx, "firewall-cmd", "--list-all-zones")
	if zerr != nil || zones.ExitCode != 0 {
		if b.Active {
			b.Reason = "zones_unreadable"
			inv.AddWarning("firewalld 正在运行，但 --list-all-zones 读取失败；规则不可见")
		}
		inv.Backends = append(inv.Backends, b)
		return
	}
	defaultZone := ""
	if res, derr := m.run(ctx, "firewall-cmd", "--get-default-zone"); derr == nil && res.ExitCode == 0 {
		defaultZone = strings.TrimSpace(res.Stdout)
	}
	parsed := parseFirewalldZones(zones.Stdout, defaultZone)
	inv.Defaults = append(inv.Defaults, parsed.defaults...)
	inv.Rules = append(inv.Rules, parsed.rules...)
	inv.Forwards = append(inv.Forwards, parsed.forwards...)
	if policies, perr := m.run(ctx, "firewall-cmd", "--permanent", "--list-all-policies"); perr == nil && policies.ExitCode == 0 {
		inv.Rules = append(inv.Rules, parseFirewalldPolicies(policies.Stdout)...)
	} else if b.Active {
		inv.AddWarning("firewalld 正在运行，但 --permanent --list-all-policies 读取失败；受管策略不可见")
	}
	b.RuntimeRules = b.Active && (len(parsed.rules) > 0 || len(parsed.forwards) > 0)
	b.RuleCount = len(parsed.rules)
	inv.Backends = append(inv.Backends, b)
}

func (m *Manager) inspectNFT(ctx context.Context, inv *Inventory) {
	b := Backend{Name: "nftables", Family: "both", Persistence: "unknown"}
	if !m.lookPath("nft") {
		b.Reason = "binary_missing"
		inv.Backends = append(inv.Backends, b)
		return
	}
	b.Installed = true
	if res, err := m.run(ctx, "nft", "--version"); err == nil {
		b.Version = versionNumber(res.Stdout)
	}
	b.Service = "nftables"
	b.ServiceActive, b.ServiceEnabled = m.serviceState(ctx, "nftables")
	res, err := m.run(ctx, "nft", "-j", "list", "ruleset")
	if err != nil || res.ExitCode != 0 {
		if parsed, ok := m.nftTextFallback(ctx, inv); ok {
			b.RuntimeRules = len(parsed.rules) > 0
			b.RuleCount = len(parsed.rules)
			b.Active = b.ServiceActive || parsed.managedTable
		} else {
			b.Active = b.ServiceActive
			b.Reason = "ruleset_unreadable"
		}
		inv.Backends = append(inv.Backends, b)
		return
	}
	parsed, perr := parseNFTRuleset([]byte(res.Stdout))
	if perr != nil {
		if fallback, ok := m.nftTextFallback(ctx, inv); ok {
			b.RuntimeRules = len(fallback.rules) > 0
			b.RuleCount = len(fallback.rules)
			b.Active = b.ServiceActive || fallback.managedTable
			b.Implementation = "nftables"
			inv.Backends = append(inv.Backends, b)
			return
		} else {
			b.Active = b.ServiceActive
			b.Reason = "ruleset_invalid"
			inv.AddWarning("nft 规则集 JSON 无法解析：" + perr.Error())
			inv.Backends = append(inv.Backends, b)
			return
		}
	}
	inv.Defaults = append(inv.Defaults, parsed.defaults...)
	inv.Rules = append(inv.Rules, parsed.rules...)
	inv.Forwards = append(inv.Forwards, parsed.forwards...)
	b.RuntimeRules = len(parsed.rules) > 0
	b.Active = b.ServiceActive || parsed.managedTable
	if parsed.managedTable && !b.ServiceActive {
		b.Persistence = "ruleset"
	} else if b.ServiceActive {
		b.Persistence = "native"
	}
	b.Implementation = "nftables"
	b.RuleCount = len(parsed.rules)
	inv.Backends = append(inv.Backends, b)
}

func (m *Manager) nftTextFallback(ctx context.Context, inv *Inventory) (nftParse, bool) {
	fallback, err := m.run(ctx, "nft", "list", "ruleset", "-a")
	if err != nil || fallback.ExitCode != 0 {
		return nftParse{}, false
	}
	inv.AddWarning("nft JSON 输出不可用，已使用 nft list ruleset -a 文本解析")
	parsed := parseNFTText(fallback.Stdout)
	inv.Defaults = append(inv.Defaults, parsed.defaults...)
	inv.Rules = append(inv.Rules, parsed.rules...)
	inv.Forwards = append(inv.Forwards, parsed.forwards...)
	return parsed, true
}

// finalize resolves the detection verdict, the panel write target and Docker
// collisions. selected_backend stays the effective write target; suggested is
// the auto detection proposal, kept even when an explicit mode overrides it.
func finalize(inv *Inventory, configured string) {
	configured = firewallstate.NormalizeMode(configured)
	inv.ConfiguredMode = configured
	logical := activeLogical(inv)
	suggested := ""
	switch {
	case len(logical) > 1:
		inv.Conflict = true
		inv.Mode = ModeConfl
		inv.Conflicts = append(inv.Conflicts, Conflict{
			Code: "multiple_active_backends", Backends: logical,
			Message: "检测到多个活跃防火墙后端；不自动选择，管理后端需管理员手动指定",
		})
		inv.AddWarning("检测到多个活跃防火墙后端：" + strings.Join(logical, ", ") +
			"；只读展示，不自动切换")
	case len(logical) == 1:
		inv.Mode = ModeAuto
		suggested = logical[0]
	default:
		inv.Mode = ModeNone
	}
	if len(logical) == 0 && len(inv.Backends) > 0 {
		inv.AddWarning("没有检测到已启用的防火墙后端；仅展示已安装状态")
	}
	inv.Suggested = suggested
	if configured == firewallstate.ModeAuto {
		inv.Selected = suggested
	} else {
		inv.Selected = configured
		inv.AddWarning("管理后端已固定为 " + configured +
			"；只改变面板写入目标，未停用或启用任何系统防火墙")
		if len(logical) > 0 && !containsLogical(logical, configured) &&
			configured != firewallstate.ModeIP6tables {
			inv.AddWarning("所选管理后端 " + configured + " 未检测到活跃状态")
		}
	}
	markDockerCollisions(inv)
	sortInventory(inv)
}

func containsLogical(list []string, mode string) bool {
	for _, item := range list {
		if item == mode {
			return true
		}
	}
	return false
}

// activeLogical collapses ip6tables into the iptables decision so a host with
// both families does not conflict with itself.
func activeLogical(inv *Inventory) []string {
	var out []string
	seen := map[string]bool{}
	for _, b := range inv.Backends {
		if !b.Active {
			continue
		}
		name := b.Name
		if name == "ip6tables" {
			name = "iptables"
		}
		if seen[name] {
			continue
		}
		seen[name] = true
		out = append(out, name)
	}
	return out
}

func markDockerCollisions(inv *Inventory) {
	if len(inv.DockerPorts) == 0 {
		return
	}
	inv.AddWarning("Docker 发布端口可能绕过主机防火墙；本面板不修改 DOCKER/DOCKER-USER 链")
	for i := range inv.DockerPorts {
		port := &inv.DockerPorts[i]
		if !port.Published {
			continue
		}
		port.Warnings = append(port.Warnings,
			"Docker 发布端口可能不受主机防火墙 INPUT 规则限制")
		for j := range inv.Rules {
			rule := &inv.Rules[j]
			if rule.Docker || !ruleMatchesDocker(rule, port) {
				continue
			}
			rule.Docker = true
			port.Conflict = true
			port.RuleRefs = append(port.RuleRefs, rule.Ref)
			port.Warnings = append(port.Warnings,
				fmt.Sprintf("防火墙规则 %s 与 Docker 发布端口 %s/%s 重叠；容器流量可能不受该规则限制",
					rule.Ref, port.HostPort, port.Protocol))
		}
	}
}

func ruleMatchesDocker(rule *Rule, port *DockerPort) bool {
	if rule.Family == "ipv6" && !strings.Contains(port.HostIP, ":") && port.HostIP != "" {
		return false
	}
	if !protocolCompatible(rule.Protocol, port.Protocol) {
		return false
	}
	return portsContain(rule.Ports, port.HostPort)
}

func protocolCompatible(rule, docker string) bool {
	rule = strings.ToLower(strings.TrimSpace(rule))
	if rule == "" || rule == "all" || rule == "any" || rule == "both" {
		return true
	}
	if strings.Contains(rule, "tcp") && docker == "tcp" {
		return true
	}
	if strings.Contains(rule, "udp") && docker == "udp" {
		return true
	}
	return rule == docker
}

func sortInventory(inv *Inventory) {
	sort.SliceStable(inv.Rules, func(i, j int) bool {
		if inv.Rules[i].Backend != inv.Rules[j].Backend {
			return inv.Rules[i].Backend < inv.Rules[j].Backend
		}
		if inv.Rules[i].Table != inv.Rules[j].Table {
			return inv.Rules[i].Table < inv.Rules[j].Table
		}
		if inv.Rules[i].Chain != inv.Rules[j].Chain {
			return inv.Rules[i].Chain < inv.Rules[j].Chain
		}
		return inv.Rules[i].Ref < inv.Rules[j].Ref
	})
	sort.SliceStable(inv.Forwards, func(i, j int) bool {
		return inv.Forwards[i].Ref < inv.Forwards[j].Ref
	})
	sort.SliceStable(inv.DockerPorts, func(i, j int) bool {
		if inv.DockerPorts[i].Container != inv.DockerPorts[j].Container {
			return inv.DockerPorts[i].Container < inv.DockerPorts[j].Container
		}
		return inv.DockerPorts[i].HostPort < inv.DockerPorts[j].HostPort
	})
}

var versionRE = regexp.MustCompile(`\d+(?:\.\d+)+`)

func versionNumber(text string) string {
	return versionRE.FindString(text)
}

func firstLine(text string) string {
	line := strings.TrimSpace(text)
	if i := strings.IndexByte(line, '\n'); i >= 0 {
		line = line[:i]
	}
	return strings.TrimSpace(line)
}
