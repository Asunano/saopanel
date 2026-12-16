package firewallinventory

import (
	"context"
	"strings"
)

// inspectIPTables reads one family. v6 uses ip6tables/ip6tables-save; both
// share the parser and the same read-only argv contract.
func (m *Manager) inspectIPTables(ctx context.Context, inv *Inventory, v6 bool) {
	name, binary, save := "iptables", "iptables", "iptables-save"
	family, rulesPath := "ipv4", "/etc/iptables/rules.v4"
	if v6 {
		name, binary, save = "ip6tables", "ip6tables", "ip6tables-save"
		family, rulesPath = "ipv6", "/etc/iptables/rules.v6"
	}
	b := Backend{Name: name, Family: family, Persistence: "unknown"}
	if !m.lookPath(binary) {
		b.Reason = "binary_missing"
		inv.Backends = append(inv.Backends, b)
		return
	}
	b.Installed = true
	if res, err := m.run(ctx, binary, "--version"); err == nil {
		b.Version = firstLine(res.Stdout)
		b.Implementation = iptablesImplementation(res.Stdout)
	}
	b.Service = "netfilter-persistent"
	b.ServiceActive, b.ServiceEnabled = m.serviceState(ctx, "netfilter-persistent")
	persisted := m.iptablesPersisted(v6, rulesPath)
	b.Persistence = iptablesPersistence(persisted, b.ServiceEnabled)
	defaults, rules, forwards := m.readIPTables(ctx, inv, name, binary, save, family)
	inv.Defaults = append(inv.Defaults, defaults...)
	inv.Rules = append(inv.Rules, rules...)
	inv.Forwards = append(inv.Forwards, forwards...)
	b.RuleCount = len(rules)
	b.RuntimeRules = len(rules) > 0 || nonAcceptInputOutput(defaults)
	b.Active = runtimeActive(rules, defaults) || persisted
	if b.RuntimeRules && persisted && !hasRuntimePolicy(rules, defaults) {
		inv.AddWarning(name + " 存在持久化规则文件，但当前没有读取到 INPUT/OUTPUT 运行时规则")
	}
	if !persisted && b.RuntimeRules {
		inv.AddWarning(name + " 有运行时规则，但未检测到持久化配置；重启后可能丢失")
	}
	inv.Backends = append(inv.Backends, b)
}

func (m *Manager) iptablesPersisted(v6 bool, rulesPath string) bool {
	if hasRulesText(m.readFile(rulesPath)) {
		return true
	}
	if v6 {
		return hasRulesText(m.readFile("/etc/sysconfig/ip6tables"))
	}
	return hasRulesText(m.readFile("/etc/sysconfig/iptables"))
}

func iptablesPersistence(persisted, enabled bool) string {
	switch {
	case persisted:
		return "rules-file"
	case enabled:
		return "netfilter-persistent"
	default:
		return "none"
	}
}

func (m *Manager) readIPTables(ctx context.Context, inv *Inventory,
	name, binary, save, family string) ([]Default, []Rule, []Forward) {
	var defaults []Default
	var rules []Rule
	var forwards []Forward
	res, err := m.run(ctx, binary, "-S")
	if err == nil && res.ExitCode == 0 {
		defaults, rules = parseIPTablesS(res.Stdout, name, family)
	} else {
		inv.AddWarning(name + " -S 读取失败；尝试使用 " + save + " 的 filter 表")
	}
	saved, serr := m.run(ctx, save)
	if serr == nil && saved.ExitCode == 0 {
		parsed := parseIPTablesSave(saved.Stdout, name, family)
		forwards = append(forwards, parsed.forwards...)
		if len(rules) == 0 {
			defaults, rules = parsed.filterDefaults, parsed.filterRules
		}
	}
	return defaults, rules, forwards
}

func iptablesImplementation(version string) string {
	lower := strings.ToLower(version)
	switch {
	case strings.Contains(lower, "nf_tables"):
		return "iptables-nft"
	case strings.Contains(lower, "legacy"):
		return "iptables-legacy"
	case version == "":
		return "unknown"
	default:
		return "iptables"
	}
}

func hasRulesText(text string) bool {
	for _, line := range strings.Split(text, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		return true
	}
	return false
}

func nonAcceptInputOutput(defaults []Default) bool {
	for _, d := range defaults {
		if !strings.EqualFold(d.Chain, "INPUT") && !strings.EqualFold(d.Chain, "OUTPUT") {
			continue
		}
		if d.Policy != "" && !strings.EqualFold(d.Policy, "ACCEPT") {
			return true
		}
	}
	return false
}

func runtimeActive(rules []Rule, defaults []Default) bool {
	for _, rule := range rules {
		if strings.EqualFold(rule.Chain, "INPUT") || strings.EqualFold(rule.Chain, "OUTPUT") {
			return true
		}
	}
	return nonAcceptInputOutput(defaults)
}

func hasRuntimePolicy(rules []Rule, defaults []Default) bool {
	return runtimeActive(rules, defaults)
}
