package firewall

import (
	"fmt"
	"net"
	"regexp"
	"strconv"
	"strings"

	"saopanel/pkg/protocol"
)

var (
	ufwStatusPattern = regexp.MustCompile(`(?mi)^\s*Status:\s*(active|inactive)\s*$`)
	ufwActionPattern = regexp.MustCompile(`(?i)\b(ALLOW|DENY)\s+(IN|OUT|FWD)\b`)
)

func parseUFWStatus(output string) string {
	match := ufwStatusPattern.FindStringSubmatch(output)
	if len(match) < 2 {
		return ""
	}
	return strings.ToLower(match[1])
}

// parseUFWStatusNumbered extracts only rows whose comment is exactly
// saopanel:<valid-id>. Unmarked user rules are never returned by this parser.
func parseUFWStatusNumbered(output string) ([]protocol.FirewallManagedRule, []string) {
	out := []protocol.FirewallManagedRule{}
	warnings := []string{}
	for _, line := range strings.Split(output, "\n") {
		rule, found, err := parseNumberedLine(line)
		if err != nil {
			warnings = append(warnings, err.Error())
			continue
		}
		if found {
			out = append(out, rule)
		}
	}
	return out, warnings
}

func parseNumberedLine(line string) (protocol.FirewallManagedRule, bool, error) {
	trimmed := strings.TrimSpace(line)
	if !strings.HasPrefix(trimmed, "[") {
		return protocol.FirewallManagedRule{}, false, nil
	}
	closeAt := strings.IndexByte(trimmed, ']')
	if closeAt < 0 {
		return protocol.FirewallManagedRule{}, false, nil
	}
	number, err := strconv.Atoi(strings.TrimSpace(trimmed[1:closeAt]))
	if err != nil || number <= 0 {
		return protocol.FirewallManagedRule{}, false, nil
	}
	rest := strings.TrimSpace(trimmed[closeAt+1:])
	hash := strings.IndexByte(rest, '#')
	if hash < 0 {
		return protocol.FirewallManagedRule{}, false, nil
	}
	comment := strings.TrimSpace(rest[hash+1:])
	if !strings.HasPrefix(comment, "saopanel:") {
		return protocol.FirewallManagedRule{}, false, nil
	}
	id := strings.TrimSpace(strings.TrimPrefix(comment, "saopanel:"))
	if !ValidID(id) || comment != marker(id) {
		return protocol.FirewallManagedRule{}, false,
			fmt.Errorf("忽略 ufw 第 %d 条：saopanel 注释格式无效", number)
	}
	rule, err := parseNumberedBody(number, id, strings.TrimSpace(rest[:hash]))
	if err != nil {
		return protocol.FirewallManagedRule{}, false, err
	}
	return rule, true, nil
}

func parseNumberedBody(number int, id, body string) (protocol.FirewallManagedRule, error) {
	match := ufwActionPattern.FindStringSubmatchIndex(body)
	if match == nil {
		return protocol.FirewallManagedRule{}, fmt.Errorf(
			"忽略 ufw 第 %d 条：无法识别 saopanel 规则动作", number)
	}
	toSpec := strings.TrimSpace(body[:match[0]])
	source := strings.TrimSpace(body[match[1]:])
	action := strings.ToLower(body[match[2]:match[3]])
	direction := strings.ToUpper(body[match[4]:match[5]])
	fields := strings.Fields(toSpec)
	if len(fields) == 0 {
		return protocol.FirewallManagedRule{}, fmt.Errorf(
			"忽略 ufw 第 %d 条：缺少目标端口", number)
	}
	port, proto, err := parseToSpec(fields[0])
	if err != nil {
		return protocol.FirewallManagedRule{}, fmt.Errorf(
			"忽略 ufw 第 %d 条：%v", number, err)
	}
	return protocol.FirewallManagedRule{
		Number: number, ID: id, Action: action, Proto: proto,
		Port: port, Source: normalizeRenderSource(source), Direction: direction,
	}, nil
}

func parseToSpec(spec string) (int, string, error) {
	parts := strings.Split(spec, "/")
	if len(parts) != 2 {
		return 0, "", fmt.Errorf("目标端口不是 port/proto 形式")
	}
	port, err := strconv.Atoi(parts[0])
	if err != nil || port < 1 || port > 65535 {
		return 0, "", fmt.Errorf("目标端口无效")
	}
	proto := strings.ToLower(parts[1])
	if proto != "tcp" && proto != "udp" {
		return 0, "", fmt.Errorf("目标协议不是 tcp/udp")
	}
	return port, proto, nil
}

func normalizeRenderSource(source string) string {
	source = strings.TrimSpace(source)
	lower := strings.ToLower(source)
	if lower == "anywhere" || lower == "anywhere (v6)" || lower == "any" {
		return "any"
	}
	source = strings.TrimSpace(strings.TrimSuffix(source, " (v6)"))
	if ip := net.ParseIP(source); ip != nil {
		if v4 := ip.To4(); v4 != nil {
			return v4.String()
		}
		return ip.String()
	}
	if _, network, err := net.ParseCIDR(source); err == nil {
		return network.String()
	}
	return source
}

func sameManagedRule(rule protocol.FirewallRule, row protocol.FirewallManagedRule) bool {
	if row.ID != rule.ID || row.Action != rule.Action ||
		row.Proto != rule.Proto || row.Port != rule.Port {
		return false
	}
	if row.Direction != "" && row.Direction != "IN" {
		return false
	}
	return normalizeRenderSource(row.Source) == rule.Source
}
