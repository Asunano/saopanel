package firewallinventory

// Rule status. A managed rule is normal when a local listener matches its
// port/protocol/family, docker when a published container port overlaps it,
// unused when the scan is available and nothing listens, and unknown when no
// scan can decide. Only an available scan may claim unused: a failed scan is
// never evidence that a port is closed.

import (
	"strconv"
	"strings"

	"saopanel/internal/firewallstate"
)

func (m *Manager) applyRuleStatus(inv *Inventory, scan *PortScan) []string {
	if scan == nil || !scan.Available {
		applyPersistedStatus(inv)
		return []string{"端口扫描不可用；受管规则状态保持上次记录或未知，不推断为未使用"}
	}
	statuses := map[string]string{}
	for i := range inv.Rules {
		rule := &inv.Rules[i]
		if !rule.Managed {
			continue
		}
		status := classifyRule(*rule, scan.Listeners)
		rule.Status = status
		observed := scan.GeneratedAt.UTC()
		rule.StatusAt = &observed
		if rule.Marker != "" {
			statuses[fullMarker(rule.Marker)] = status
		}
	}
	return m.recordStatuses(inv, statuses)
}

func applyPersistedStatus(inv *Inventory) {
	for i := range inv.Rules {
		rule := &inv.Rules[i]
		if rule.Managed && rule.Status == "" {
			rule.Status = firewallstate.StatusUnknown
		}
	}
}

func (m *Manager) recordStatuses(inv *Inventory, statuses map[string]string) []string {
	if len(statuses) == 0 || m.opts.RecordRuleStatuses == nil {
		return nil
	}
	if err := m.opts.RecordRuleStatuses(statuses); err != nil {
		return []string{"端口状态已计算，但面板状态保存失败：" + err.Error()}
	}
	return nil
}

func classifyRule(rule Rule, listeners []PortListener) string {
	if rule.Docker {
		return firewallstate.StatusDocker
	}
	if strings.EqualFold(rule.Protocol, "icmp") {
		return firewallstate.StatusUnknown
	}
	for _, listener := range listeners {
		if ruleMatchesListener(rule, listener) {
			return firewallstate.StatusNormal
		}
	}
	return firewallstate.StatusUnused
}

// ruleMatchesListener is the same match the scan annotation uses, kept here so
// status and the listener's rules list cannot drift.
func ruleMatchesListener(rule Rule, listener PortListener) bool {
	if !ruleFamilyMatches(rule.Family, listener.Family) ||
		!protocolCompatible(rule.Protocol, listener.Protocol) {
		return false
	}
	ports := strings.TrimSpace(rule.Ports)
	if ports == "" || strings.EqualFold(ports, "any") {
		return true
	}
	return portsContain(ports, strconv.Itoa(listener.Port))
}
