package firewallinventory

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

var (
	ufwStatusLine  = regexp.MustCompile(`(?mi)^\s*Status:\s*(active|inactive)\s*$`)
	ufwDefaultLine = regexp.MustCompile(`(?mi)^\s*Default:\s*(\w+)\s*\(incoming\),\s*` +
		`(\w+)\s*\(outgoing\),\s*(\w+)\s*\(routed\)`)
	ufwAction = regexp.MustCompile(`(?i)\b(ALLOW|DENY|REJECT|LIMIT)\s+(IN|OUT|FWD)\b`)
	markerRE  = regexp.MustCompile(`(^|\s)saopanel:([0-9a-f]{16})(\s|$)`)
)

func parseUFWStatus(output string) string {
	m := ufwStatusLine.FindStringSubmatch(output)
	if len(m) < 2 {
		return ""
	}
	return strings.ToLower(m[1])
}

func parseUFWDefaults(output string) []Default {
	m := ufwDefaultLine.FindStringSubmatch(output)
	if len(m) < 4 {
		return nil
	}
	out := []Default{
		{Backend: "ufw", Family: "both", Table: "ufw", Chain: "incoming", Policy: strings.ToLower(m[1])},
		{Backend: "ufw", Family: "both", Table: "ufw", Chain: "outgoing", Policy: strings.ToLower(m[2])},
		{Backend: "ufw", Family: "both", Table: "ufw", Chain: "routed", Policy: strings.ToLower(m[3])},
	}
	return out
}

// parseUFWNumbered reads every row, marked or not. The write manager keeps its
// own marker-only parser; inventory must show operator rules too.
func parseUFWNumbered(output string) ([]Rule, []string) {
	out := []Rule{}
	warnings := []string{}
	for _, line := range strings.Split(output, "\n") {
		trimmed := strings.TrimSpace(line)
		if !strings.HasPrefix(trimmed, "[") {
			continue
		}
		rule, err := parseUFWRow(trimmed)
		if err != nil {
			warnings = append(warnings, err.Error())
			continue
		}
		out = append(out, rule)
	}
	return out, warnings
}

func parseUFWRow(line string) (Rule, error) {
	closeAt := strings.IndexByte(line, ']')
	if closeAt < 0 {
		return Rule{}, nil
	}
	number, err := strconv.Atoi(strings.TrimSpace(line[1:closeAt]))
	if err != nil || number <= 0 {
		return Rule{}, fmt.Errorf("忽略 ufw 行：编号无效")
	}
	body := strings.TrimSpace(line[closeAt+1:])
	comment := ""
	if hash := strings.IndexByte(body, '#'); hash >= 0 {
		comment = strings.TrimSpace(body[hash+1:])
		body = strings.TrimSpace(body[:hash])
	}
	m := ufwAction.FindStringSubmatchIndex(body)
	if m == nil {
		return Rule{}, fmt.Errorf("忽略 ufw 第 %d 条：无法识别动作/方向", number)
	}
	to := strings.TrimSpace(body[:m[0]])
	from := strings.TrimSpace(body[m[1]:])
	action := strings.ToLower(body[m[2]:m[3]])
	direction := mapUFWDirection(body[m[4]:m[5]])
	family, ports := ufwToSpec(to)
	if family == "ipv4" && strings.Contains(from, "(v6)") {
		family = "ipv6"
	}
	source, iface := ufwFromSpec(from)
	marker := markerOf(comment)
	return Rule{
		Ref: fmt.Sprintf("ufw:%d", number), Backend: "ufw", Family: family,
		Table: "ufw", Chain: strings.ToUpper(body[m[4]:m[5]]),
		Direction: direction, Action: action, Protocol: ufwProto(to),
		Ports: ports, Source: source, InInterface: iface,
		Comment: comment, Marker: marker, Managed: marker != "",
		Raw: line,
	}, nil
}

func mapUFWDirection(value string) string {
	switch strings.ToUpper(value) {
	case "IN":
		return "in"
	case "OUT":
		return "out"
	case "FWD":
		return "forward"
	default:
		return "unknown"
	}
}

func ufwFamily(text string) string {
	if strings.Contains(text, "(v6)") {
		return "ipv6"
	}
	return "ipv4"
}

func ufwToSpec(to string) (family, ports string) {
	family = ufwFamily(to)
	to = strings.TrimSpace(strings.ReplaceAll(to, "(v6)", ""))
	if strings.EqualFold(to, "Anywhere") || to == "Anywhere on *" || to == "" {
		return family, "any"
	}
	if idx := strings.Index(to, " on "); idx >= 0 {
		to = strings.TrimSpace(to[:idx])
	}
	if strings.EqualFold(to, "Anywhere") {
		return family, "any"
	}
	if slash := strings.LastIndexByte(to, '/'); slash >= 0 {
		ports = strings.ReplaceAll(to[:slash], ":", "-")
		return family, ports
	}
	if strings.EqualFold(to, "Anywhere") {
		return family, "any"
	}
	return family, strings.ReplaceAll(to, ":", "-")
}

func ufwProto(to string) string {
	to = strings.ReplaceAll(to, "(v6)", "")
	if slash := strings.LastIndexByte(to, '/'); slash >= 0 && slash+1 < len(to) {
		return strings.ToLower(strings.TrimSpace(to[slash+1:]))
	}
	return "all"
}

func ufwFromSpec(from string) (source, iface string) {
	from = strings.TrimSpace(strings.ReplaceAll(from, "(v6)", ""))
	if idx := strings.Index(from, " on "); idx >= 0 {
		iface = strings.TrimSpace(from[idx+4:])
		from = strings.TrimSpace(from[:idx])
	}
	if from == "" || strings.EqualFold(from, "Anywhere") || strings.EqualFold(from, "Any") {
		return "any", iface
	}
	return from, iface
}

// markerOf accepts exactly one saopanel marker anywhere in a comment. A
// malformed or missing marker means the rule is read-only system state.
func markerOf(comment string) string {
	m := markerRE.FindStringSubmatch(comment)
	if len(m) < 3 {
		return ""
	}
	return m[2]
}
