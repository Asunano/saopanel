package firewallinventory

import (
	"fmt"
	"strconv"
	"strings"
)

// splitTokens splits one iptables/ip6tables line without a shell. Quotes group
// a comment; nothing is expanded or executed.
func splitTokens(line string) []string {
	var out []string
	var b strings.Builder
	quoted, escaped := false, false
	for _, r := range line {
		switch {
		case escaped:
			b.WriteRune(r)
			escaped = false
		case r == '\\' && quoted:
			escaped = true
		case r == '"':
			quoted = !quoted
		case (r == ' ' || r == '\t') && !quoted:
			if b.Len() > 0 {
				out = append(out, b.String())
				b.Reset()
			}
		default:
			b.WriteRune(r)
		}
	}
	if b.Len() > 0 {
		out = append(out, b.String())
	}
	return out
}

func parseIPTablesS(output, backend, family string) ([]Default, []Rule) {
	defaults := []Default{}
	rules := []Rule{}
	seq := 0
	for _, line := range strings.Split(output, "\n") {
		trimmed := strings.TrimSpace(line)
		fields := splitTokens(trimmed)
		if len(fields) < 3 || fields[0] != "-P" && fields[0] != "-A" {
			continue
		}
		if fields[0] == "-P" {
			defaults = append(defaults, Default{
				Backend: backend, Family: family, Table: "filter",
				Chain: strings.ToUpper(fields[1]), Policy: strings.ToUpper(fields[2]),
			})
			continue
		}
		seq++
		rule, ok := parseIPTablesRule(trimmed, backend, family, "filter", seq)
		if ok {
			rules = append(rules, rule)
		}
	}
	return defaults, rules
}

func parseIPTablesRule(line, backend, family, table string, seq int) (Rule, bool) {
	tokens := splitTokens(line)
	if len(tokens) < 3 || tokens[0] != "-A" {
		return Rule{}, false
	}
	chain := tokens[1]
	rule := Rule{
		Ref:     fmt.Sprintf("%s:%s:%s:%d", backend, table, chain, seq),
		Backend: backend, Family: family, Table: table,
		Chain: chain, Direction: chainDirection(chain),
		Action: "unknown", Protocol: "all", Source: "any", Destination: "any",
		Docker: strings.Contains(strings.ToUpper(chain), "DOCKER"), Raw: line,
	}
	negate := false
	for i := 2; i < len(tokens); i++ {
		tok := tokens[i]
		if tok == "!" {
			negate = true
			continue
		}
		value := ""
		if iptablesValueFlag(tok) && i+1 < len(tokens) {
			i++
			value = tokens[i]
		}
		if negate {
			value = "! " + value
			negate = false
		}
		applyIPTablesToken(&rule, tok, value)
	}
	if rule.Ports == "" {
		rule.Ports = "any"
	}
	return rule, true
}

func applyIPTablesToken(rule *Rule, tok, value string) {
	switch tok {
	case "-p", "--protocol":
		rule.Protocol = strings.ToLower(value)
	case "-s", "--source":
		rule.Source = value
	case "-d", "--destination":
		rule.Destination = value
	case "-i", "--in-interface":
		rule.InInterface = value
	case "-o", "--out-interface":
		rule.OutInterface = value
	case "--sport", "--source-port":
		if rule.Ports == "" {
			rule.Ports = normalizePorts(value)
		}
	case "--dport", "--destination-port", "--dports", "--ports":
		rule.Ports = normalizePorts(value)
	case "--comment":
		rule.Comment = value
		rule.Marker = markerOf(value)
		rule.Managed = rule.Marker != ""
	case "-j", "--jump", "-g", "--goto":
		rule.Action = iptablesAction(value)
	}
}

func iptablesValueFlag(flag string) bool {
	switch flag {
	case "-p", "--protocol", "-s", "--source", "-d", "--destination",
		"-i", "--in-interface", "-o", "--out-interface",
		"--sport", "--source-port", "--dport", "--destination-port",
		"--dports", "--ports", "--comment", "-j", "--jump", "-g", "--goto",
		"-m", "--match", "--ctstate", "--state", "--tcp-flags", "--icmp-type",
		"--limit", "--limit-burst", "--log-prefix", "--log-level",
		"--reject-with", "--to-destination", "--to-source", "--to-ports":
		return true
	}
	return false
}

func iptablesAction(target string) string {
	switch strings.ToUpper(target) {
	case "ACCEPT":
		return "allow"
	case "DROP":
		return "deny"
	case "REJECT":
		return "reject"
	case "DNAT":
		return "dnat"
	case "SNAT":
		return "snat"
	case "MASQUERADE":
		return "masquerade"
	case "LOG":
		return "log"
	case "RETURN":
		return "return"
	case "":
		return "unknown"
	default:
		return strings.ToLower(target)
	}
}

func isIPTablesVerdict(target string) bool {
	switch strings.ToUpper(target) {
	case "ACCEPT", "DROP", "REJECT":
		return true
	}
	return false
}

func chainDirection(chain string) string {
	switch strings.ToUpper(chain) {
	case "INPUT":
		return "in"
	case "OUTPUT":
		return "out"
	case "FORWARD":
		return "forward"
	}
	if strings.Contains(strings.ToUpper(chain), "DOCKER") {
		return "forward"
	}
	return "unknown"
}

func normalizePorts(value string) string {
	value = strings.TrimSpace(value)
	value = strings.ReplaceAll(value, ":", "-")
	return value
}

// saveParse is the iptables-save projection: filter rules are a fallback for a
// failed -S, NAT DNAT rows become read-only forwards.
type saveParse struct {
	filterDefaults []Default
	filterRules    []Rule
	forwards       []Forward
}

func parseIPTablesSave(output, backend, family string) saveParse {
	var out saveParse
	table := ""
	seq := 0
	for _, line := range strings.Split(output, "\n") {
		trimmed := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(trimmed, "*"):
			table = strings.TrimPrefix(trimmed, "*")
			continue
		case strings.HasPrefix(trimmed, ":"):
			fields := strings.Fields(trimmed)
			if table == "filter" && len(fields) >= 2 {
				out.filterDefaults = append(out.filterDefaults, Default{
					Backend: backend, Family: family, Table: table,
					Chain:  strings.TrimPrefix(fields[0], ":"),
					Policy: strings.ToUpper(fields[1]),
				})
			}
			continue
		case !strings.HasPrefix(trimmed, "-A"):
			continue
		}
		if table == "" {
			table = "filter"
		}
		seq++
		rule, ok := parseIPTablesRule(trimmed, backend, family, table, seq)
		if !ok {
			continue
		}
		switch table {
		case "filter":
			out.filterRules = append(out.filterRules, rule)
		case "nat":
			if rule.Action == "dnat" || rule.Action == "redirect" {
				out.forwards = append(out.forwards, forwardFromRule(rule))
			}
		}
	}
	return out
}

func forwardFromRule(rule Rule) Forward {
	fwd := Forward{
		Ref: rule.Ref, Marker: rule.Marker, Backend: rule.Backend, Family: rule.Family,
		Table: rule.Table, Chain: rule.Chain, Protocol: rule.Protocol,
		PublicPort: rule.Ports, Source: rule.Source, Comment: rule.Comment,
		Managed: rule.Managed, Docker: rule.Docker, Raw: rule.Raw,
	}
	tokens := splitTokens(rule.Raw)
	for i := 0; i+1 < len(tokens); i++ {
		switch tokens[i] {
		case "--to-destination":
			fwd.DestinationIP, fwd.DestinationPort = splitHostPort(tokens[i+1])
		case "--to-ports":
			fwd.DestinationIP, fwd.DestinationPort = "local", tokens[i+1]
		}
	}
	return fwd
}

func splitHostPort(value string) (host, port string) {
	value = strings.TrimSpace(value)
	if strings.HasPrefix(value, "[") {
		if end := strings.Index(value, "]"); end > 0 {
			host = value[1:end]
			if end+1 < len(value) && value[end+1] == ':' {
				port = value[end+2:]
			}
			return host, port
		}
	}
	if i := strings.LastIndexByte(value, ':'); i > 0 && !strings.Contains(value[:i], ":") {
		return value[:i], value[i+1:]
	}
	return value, ""
}

// portsContain reports whether a "80,443,8000-8010" spec includes port. A rule
// with "any" covers every Docker port.
func portsContain(spec, port string) bool {
	want, err := strconv.Atoi(strings.TrimSpace(port))
	if err != nil {
		return false
	}
	for _, part := range strings.Split(spec, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if strings.EqualFold(part, "any") || part == "*" {
			return true
		}
		if i := strings.IndexByte(part, '-'); i > 0 {
			lo, e1 := strconv.Atoi(strings.TrimSpace(part[:i]))
			hi, e2 := strconv.Atoi(strings.TrimSpace(part[i+1:]))
			if e1 == nil && e2 == nil && want >= lo && want <= hi {
				return true
			}
			continue
		}
		if got, err := strconv.Atoi(part); err == nil && got == want {
			return true
		}
	}
	return false
}
