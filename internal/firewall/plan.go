package firewall

import (
	"strconv"
	"strings"

	"saopanel/pkg/protocol"
)

func requestRule(req protocol.FirewallRequest, requireID bool) (protocol.FirewallRule, []int, error) {
	if req.Rule == nil {
		return protocol.FirewallRule{}, nil, coded(protocol.CodeFirewallRuleInvalid, "缺少规则")
	}
	rule, err := NormalizeRule(*req.Rule, requireID)
	if err != nil {
		return protocol.FirewallRule{}, nil, err
	}
	ports, err := validateGuardPorts(req.GuardPorts)
	if err != nil {
		return protocol.FirewallRule{}, nil, err
	}
	return rule, ports, nil
}

func checkRuleCollision(rule protocol.FirewallRule, rules []protocol.FirewallManagedRule) error {
	for _, row := range rules {
		if row.ID == rule.ID {
			return coded(protocol.CodeFirewallRuleExists, "该规则标识已存在于 ufw 中")
		}
	}
	return nil
}

func buildPlan(hostname, backend string, rule protocol.FirewallRule,
	ports []int, rules []protocol.FirewallManagedRule, warnings []string) *protocol.FirewallPlan {
	steps := []string{
		"目标规则：" + describeRule(rule),
		"延迟生效：确认后 60 秒执行，窗口内取消不运行任何 ufw 写命令",
		"自检端口：" + joinPorts(ports),
		"写入后对 127.0.0.1 / ::1 做本机 TCP 自检，任一失败自动删除本次标记规则",
	}
	out := &protocol.FirewallPlan{
		Hostname: hostname, Backend: backend, Rule: rule,
		GuardPorts: append([]int(nil), ports...), Steps: steps,
		Warnings: append([]string(nil), warnings...),
	}
	for _, row := range rules {
		if row.ID != rule.ID && sameRuleFields(rule, row) {
			out.Warnings = append(out.Warnings,
				"已存在相同条件的受管规则 saopanel:"+row.ID+"；继续会再添加一条")
		}
	}
	return out
}

func sameRuleFields(rule protocol.FirewallRule, row protocol.FirewallManagedRule) bool {
	return rule.Action == row.Action && rule.Proto == row.Proto &&
		rule.Port == row.Port && rule.Source == normalizeRenderSource(row.Source)
}

func describeRule(rule protocol.FirewallRule) string {
	return rule.Action + " " + rule.Proto + " port " + strconv.Itoa(rule.Port) +
		" from " + rule.Source
}

func joinPorts(ports []int) string {
	parts := make([]string, 0, len(ports))
	for _, port := range ports {
		parts = append(parts, strconv.Itoa(port))
	}
	return strings.Join(parts, ", ")
}
