package firewallrules

// The SSH/panel guard of a takeover. Apply refuses before the first write when
// a retained port would lose its any-source allow rule once the active backend
// is disabled. Coverage is read from the target's current rules, from a
// permissive default policy, and — where the target can accept rules before it
// is enabled — from the migration plan itself.

import (
	"context"
	"strconv"
	"strings"

	"saopanel/internal/firewallinventory"
)

func (m *Manager) evaluateTakeoverGuard(ctx context.Context, p *takeoverPlan) TakeoverGuard {
	guard := TakeoverGuard{Ports: append([]int{}, p.req.GuardPorts...), Missing: []int{}}
	if p.target == "" {
		guard.Detail = "未指定目标后端；无法检查 SSH/面板 guard"
		return guard
	}
	covered := map[int]bool{}
	var notes []string
	if permissive, detail := takeoverPermissive(p.inv, p.target); permissive {
		for _, port := range guard.Ports {
			covered[port] = true
		}
		notes = append(notes, detail)
	}
	switch {
	case p.target == "ufw":
		m.ufwTakeoverCoverage(ctx, guard.Ports, covered, &notes)
		markTakeoverGroups(covered, p.groups, guard.Ports)
		notes = append(notes, "已合并 ufw show added 与待迁移规则")
	case p.target == "firewalld" && !p.active:
		m.firewalldTakeoverCoverage(ctx, guard.Ports, covered, &notes)
	case p.target == "nftables" && !p.active:
		m.nftTakeoverCoverage(ctx, guard.Ports, covered, &notes)
	default:
		markTakeoverRules(covered, p.inv.Rules, takeoverRuleBackends(p.target), guard.Ports)
		markTakeoverGroups(covered, p.groups, guard.Ports)
	}
	for _, port := range guard.Ports {
		if !covered[port] {
			guard.Missing = append(guard.Missing, port)
		}
	}
	guard.OK = len(guard.Missing) == 0
	guard.Source = strings.Join(notes, "；")
	if !guard.OK {
		guard.Detail = "以下端口在目标后端没有任意来源的放行规则，接管会锁死 SSH/面板：" +
			joinInts(guard.Missing)
	} else {
		guard.Detail = "每个保留端口在目标后端均有任意来源的放行规则或允许的默认策略"
	}
	return guard
}

// takeoverPermissive reports a default policy that already accepts every port.
func takeoverPermissive(inv firewallinventory.Inventory, target string) (bool, string) {
	switch target {
	case "ufw":
		for _, d := range inv.Defaults {
			if d.Backend == "ufw" && strings.EqualFold(d.Chain, "incoming") &&
				strings.EqualFold(d.Policy, "allow") {
				return true, "UFW 默认入站策略为 allow"
			}
		}
	case "firewalld":
		for _, d := range inv.Defaults {
			if d.Backend == "firewalld" && d.Default &&
				strings.EqualFold(d.Policy, "ACCEPT") {
				return true, "firewalld 默认 zone target 为 ACCEPT"
			}
		}
	case "iptables", "ip6tables":
		if backend, ok := iptablesInputPermissive(inv, target); ok {
			return true, backend + " INPUT 默认策略为 ACCEPT"
		}
	case "nftables":
		if nftInputPermissive(inv) {
			return true, "nftables 入站 base chain 默认策略为 accept（或不过滤入站）"
		}
	}
	return false, ""
}

func iptablesInputPermissive(inv firewallinventory.Inventory, target string) (string, bool) {
	for _, d := range inv.Defaults {
		if d.Backend != target || !strings.EqualFold(d.Chain, "INPUT") {
			continue
		}
		if strings.EqualFold(d.Policy, "ACCEPT") {
			return target, true
		}
	}
	return "", false
}

// nftInputPermissive looks at every input base chain except the panel's own
// table: that table's accept policy cannot override a drop elsewhere.
func nftInputPermissive(inv firewallinventory.Inventory) bool {
	found := false
	for _, d := range inv.Defaults {
		if d.Backend != "nftables" || !strings.EqualFold(d.Chain, "input") ||
			strings.EqualFold(d.Table, nftTable) {
			continue
		}
		found = true
		if !strings.EqualFold(d.Policy, "accept") {
			return false
		}
	}
	if found {
		return true
	}
	for _, rule := range inv.Rules {
		if rule.Backend == "nftables" {
			return false
		}
	}
	return true
}

// markTakeoverRules counts existing target allow rules that cover a port from
// anywhere.
func markTakeoverRules(covered map[int]bool, rules []firewallinventory.Rule,
	backends []string, ports []int) {
	set := map[string]bool{}
	for _, name := range backends {
		set[name] = true
	}
	for _, rule := range rules {
		if !set[rule.Backend] || !takeoverRuleCovers(rule) {
			continue
		}
		for _, port := range ports {
			if portCovered(rule.Ports, port) {
				covered[port] = true
			}
		}
	}
}

func takeoverRuleCovers(rule firewallinventory.Rule) bool {
	if !strings.EqualFold(rule.Action, "allow") || !strings.EqualFold(rule.Direction, "in") {
		return false
	}
	if takeoverAddressValue(rule.Source) != "" {
		return false
	}
	if strings.TrimSpace(rule.InInterface) != "" {
		return false
	}
	protocol := strings.ToLower(strings.TrimSpace(rule.Protocol))
	return protocol == "tcp" || protocol == "all" || protocol == "any" || protocol == ""
}

// markTakeoverGroups counts the allow groups that will be written before any
// source is disabled.
func markTakeoverGroups(covered map[int]bool, groups []plannedTakeover, ports []int) {
	for _, planned := range groups {
		if planned.group.Outcome != "migrate" || planned.group.Action != "allow" ||
			planned.group.Direction != "in" || !takeoverAnySources(planned.group.Sources) {
			continue
		}
		if planned.group.Protocol != "tcp" && planned.group.Protocol != "all" {
			continue
		}
		for _, port := range ports {
			if portCovered(planned.group.Ports, port) {
				covered[port] = true
			}
		}
	}
}

// takeoverAnySources treats an empty list and the default per-family CIDRs as
// "from anywhere"; normalizeAddRule materializes those defaults in the group.
func takeoverAnySources(sources []string) bool {
	if len(sources) == 0 {
		return true
	}
	for _, source := range sources {
		if source != "0.0.0.0/0" && source != "::/0" {
			return false
		}
	}
	return true
}

func portCovered(spec string, port int) bool {
	spec = strings.TrimSpace(spec)
	if spec == "" || strings.EqualFold(spec, "any") {
		return true
	}
	for _, part := range strings.Split(spec, ",") {
		lo, hi, isRange := strings.Cut(strings.TrimSpace(part), "-")
		first, err := strconv.Atoi(lo)
		if err != nil {
			continue
		}
		last := first
		if isRange {
			parsed, err := strconv.Atoi(hi)
			if err != nil {
				continue
			}
			last = parsed
		}
		if port >= first && port <= last {
			return true
		}
	}
	return false
}
