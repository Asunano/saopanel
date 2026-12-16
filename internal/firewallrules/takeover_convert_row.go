package firewallrules

// One inventory row to one closed rule row. Each rejection names exactly what
// the target model cannot express; the caller marks the whole marker group
// unsupported so no partial group is written.

import (
	"strings"

	"saopanel/internal/firewallinventory"
)

var takeoverServicePorts = map[string]string{
	"ssh": "22", "http": "80", "https": "443",
}

func convertTakeoverRow(rule firewallinventory.Rule, marker string) (takeoverRow, string) {
	row := takeoverRow{backend: rule.Backend}
	if reason := takeoverRowShape(rule); reason != "" {
		return row, reason
	}
	family, reason := takeoverFamilyValue(rule.Family)
	if reason != "" {
		return row, reason
	}
	direction := strings.ToLower(strings.TrimSpace(rule.Direction))
	if direction != "in" && direction != "out" {
		return row, "方向 " + rule.Direction + " 不可表达（只支持入站/出站）"
	}
	action := takeoverActionValue(rule.Action)
	if action == "" {
		return row, "动作 " + rule.Action + " 不可表达（只支持 allow/deny）"
	}
	protocol, ports, reason := takeoverProtocolValue(rule.Protocol, rule.Ports)
	if reason != "" {
		return row, reason
	}
	if direction == "in" && meaningfulAddress(rule.Destination) {
		return row, "入站规则携带目的地址，无法转换"
	}
	source, reason := takeoverRemoteValue(rule, direction)
	if reason != "" {
		return row, reason
	}
	note, err := normalizeNote(takeoverRowNote(rule, marker))
	if err != nil {
		return row, "备注不可转换：" + err.Error()
	}
	return takeoverRow{backend: rule.Backend, family: family, direction: direction,
		action: action, protocol: protocol, ports: ports, source: source,
		note: note}, ""
}

// takeoverRowShape rejects rows with a chain, table or interface the closed
// model cannot name. Docker chains never reach this point (inventory marks
// them), but the guard keeps the converter fail-closed.
func takeoverRowShape(rule firewallinventory.Rule) string {
	if rule.Docker {
		return "Docker 链规则不迁移"
	}
	if strings.TrimSpace(rule.InInterface) != "" || strings.TrimSpace(rule.OutInterface) != "" {
		return "规则绑定网卡接口，无法转换"
	}
	table := strings.ToLower(strings.TrimSpace(rule.Table))
	if strings.Contains(table, "nat") {
		return "NAT 表规则不迁移（转发另列，不支持）"
	}
	chain := strings.ToUpper(strings.TrimSpace(rule.Chain))
	switch rule.Backend {
	case "ufw":
		if chain != "IN" && chain != "OUT" {
			return "UFW 链 " + rule.Chain + " 不可表达（只支持 IN/OUT）"
		}
	case "iptables", "ip6tables":
		if chain != "INPUT" && chain != "OUTPUT" {
			return "链 " + rule.Chain + " 不可表达（只支持 INPUT/OUTPUT）"
		}
	case "nftables":
		lower := strings.ToLower(chain)
		if lower != "input" && lower != "output" && lower != "" {
			return "nftables 链 " + rule.Chain + " 不可表达（只支持 input/output）"
		}
	}
	return ""
}

func takeoverFamilyValue(raw string) (string, string) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "any", "both":
		return "both", ""
	case "ipv4", "ipv6":
		return strings.ToLower(strings.TrimSpace(raw)), ""
	}
	return "", "地址族 " + raw + " 不可表达"
}

func takeoverActionValue(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "allow", "accept":
		return "allow"
	case "deny", "drop":
		return "deny"
	}
	return ""
}

// takeoverProtocolValue maps a service name through a small closed table and
// rejects every other protocol.
func takeoverProtocolValue(raw, ports string) (string, string, string) {
	protocol := strings.ToLower(strings.TrimSpace(raw))
	switch protocol {
	case "service":
		name := strings.ToLower(strings.TrimSpace(ports))
		mapped, ok := takeoverServicePorts[name]
		if !ok {
			return "", "", "firewalld 服务 " + name + " 没有可表达的端口"
		}
		return "tcp", mapped, ""
	case "", "all":
		protocol = "all"
	case "tcp", "udp", "icmp":
	case "ipv6-icmp", "icmpv6":
		protocol = "icmp"
	default:
		return "", "", "协议 " + raw + " 不可表达（只支持 tcp/udp/icmp/all）"
	}
	normalized, reason := takeoverPortsValue(protocol, ports)
	return protocol, normalized, reason
}

func takeoverPortsValue(protocol, raw string) (string, string) {
	ports := strings.TrimSpace(raw)
	if strings.EqualFold(ports, "any") || strings.EqualFold(ports, "anywhere") {
		ports = ""
	}
	if protocol == "all" || protocol == "icmp" {
		if ports != "" {
			return "", protocol + " 协议不能携带端口"
		}
		return "", ""
	}
	if ports == "" {
		return "", "tcp/udp 规则没有可迁移的端口"
	}
	return ports, ""
}

func takeoverRemoteValue(rule firewallinventory.Rule, direction string) (string, string) {
	if direction == "in" {
		return takeoverAddressValue(rule.Source), ""
	}
	source := takeoverAddressValue(rule.Source)
	destination := takeoverAddressValue(rule.Destination)
	if source != "" && destination != "" && source != destination {
		return "", "出站规则的来源与目的地址冲突"
	}
	if source == "" {
		return destination, ""
	}
	return source, ""
}

func takeoverAddressValue(raw string) string {
	value := strings.TrimSpace(raw)
	if value == "" || strings.EqualFold(value, "any") ||
		strings.EqualFold(value, "anywhere") {
		return ""
	}
	return value
}

func meaningfulAddress(raw string) bool {
	return takeoverAddressValue(raw) != ""
}

// takeoverRowNote keeps the comment tail after the marker. A comment that
// mentions the marker prefix anywhere else is not copied: normalizeNote would
// refuse it, and dropping the readable note is safer than dropping the rule.
func takeoverRowNote(rule firewallinventory.Rule, marker string) string {
	comment := strings.TrimSpace(rule.Comment)
	if marker != "" && strings.HasPrefix(comment, marker) {
		comment = strings.TrimSpace(strings.TrimPrefix(comment, marker))
	}
	if strings.Contains(strings.ToLower(comment), MarkerPrefix) {
		return ""
	}
	return comment
}
