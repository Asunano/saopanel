package firewallinventory

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

type firewalldZone struct {
	name    string
	active  bool
	target  string
	ports   []string
	service []string
	rich    []string
	forward []string
}

type firewalldParse struct {
	defaults []Default
	rules    []Rule
	forwards []Forward
}

// parseFirewalldZones reads --list-all-zones text. The block format is stable
// across firewalld versions: an unindented zone heading followed by indented
// key/value lines, with rich rules and forward ports as indented list items.
func parseFirewalldZones(output, defaultZone string) firewalldParse {
	var out firewalldParse
	var zone *firewalldZone
	section := ""
	for _, line := range strings.Split(output, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		if line[0] != ' ' && line[0] != '\t' {
			if zone != nil {
				appendFirewalldZone(&out, zone, defaultZone)
			}
			zone, section = newFirewalldZone(line), ""
			continue
		}
		if zone != nil {
			section = parseFirewalldLine(zone, strings.TrimSpace(line), section)
		}
	}
	if zone != nil {
		appendFirewalldZone(&out, zone, defaultZone)
	}
	return out
}

func parseFirewalldLine(zone *firewalldZone, trimmed, section string) string {
	if section == "rich" && strings.HasPrefix(trimmed, "rule ") {
		zone.rich = append(zone.rich, trimmed)
		return section
	}
	if section == "forward" && (strings.HasPrefix(trimmed, "port=") ||
		strings.HasPrefix(trimmed, "forward-port")) {
		zone.forward = append(zone.forward, trimmed)
		return section
	}
	key, value, ok := strings.Cut(trimmed, ":")
	if !ok {
		return section
	}
	switch strings.TrimSpace(key) {
	case "target":
		zone.target = strings.TrimSpace(value)
		return ""
	case "ports":
		zone.ports = append(zone.ports, strings.Fields(value)...)
		return ""
	case "services":
		zone.service = append(zone.service, strings.Fields(value)...)
		return ""
	case "forward-ports":
		if strings.TrimSpace(value) != "" {
			zone.forward = append(zone.forward, strings.TrimSpace(value))
		}
		return "forward"
	case "rich rules":
		return "rich"
	default:
		return ""
	}
}

func appendFirewalldZone(out *firewalldParse, zone *firewalldZone, defaultZone string) {
	if zone.target == "" {
		zone.target = "default"
	}
	out.defaults = append(out.defaults, Default{
		Backend: "firewalld", Family: "both", Table: "zone", Chain: zone.name,
		Policy: zone.target, Zone: zone.name, Default: zone.name == defaultZone,
	})
	seq := 0
	for _, spec := range zone.ports {
		seq++
		if rule, ok := firewalldPortRule(zone, spec, zone.name == defaultZone, seq); ok {
			out.rules = append(out.rules, rule)
		}
	}
	for _, service := range zone.service {
		seq++
		out.rules = append(out.rules, Rule{
			Ref:     fmt.Sprintf("firewalld:%s:service:%d", zone.name, seq),
			Backend: "firewalld", Family: "both", Table: "zone", Chain: zone.name,
			Direction: "in", Action: "allow", Protocol: "service", Ports: service,
			Zone: zone.name, DefaultZone: zone.name == defaultZone, Raw: service,
		})
	}
	for _, rich := range zone.rich {
		seq++
		if rule, ok := parseRichRule(rich, zone.name, zone.name == defaultZone, seq); ok {
			out.rules = append(out.rules, rule)
		}
	}
	for _, forward := range zone.forward {
		seq++
		out.forwards = append(out.forwards, parseFirewalldForward(forward, zone.name, seq))
	}
}

func newFirewalldZone(line string) *firewalldZone {
	name := strings.TrimSpace(line)
	active := false
	if strings.HasSuffix(name, "(active)") {
		active = true
		name = strings.TrimSpace(strings.TrimSuffix(name, "(active)"))
	}
	return &firewalldZone{name: name, active: active}
}

func firewalldPortRule(zone *firewalldZone, spec string, defaultZone bool, seq int) (Rule, bool) {
	protocol := "tcp"
	ports := spec
	if slash := strings.LastIndexByte(spec, '/'); slash > 0 {
		protocol = strings.ToLower(spec[slash+1:])
		ports = strings.ReplaceAll(spec[:slash], ":", "-")
	}
	if _, err := strconv.Atoi(strings.Split(ports, "-")[0]); err != nil {
		return Rule{}, false
	}
	return Rule{
		Ref:     fmt.Sprintf("firewalld:%s:port:%d", zone.name, seq),
		Backend: "firewalld", Family: firewalldFamily(spec), Table: "zone",
		Chain: zone.name, Direction: "in", Action: "allow", Protocol: protocol,
		Ports: ports, Source: "any", Zone: zone.name,
		DefaultZone: defaultZone, Raw: spec,
	}, true
}

func firewalldFamily(spec string) string {
	if strings.Contains(spec, ":") && strings.Count(spec, ":") > 1 {
		return "ipv6"
	}
	return "ipv4"
}

var (
	richAttr      = regexp.MustCompile(`([a-zA-Z][a-zA-Z0-9_-]*)="([^"]*)"`)
	richSource    = regexp.MustCompile(`source\s+address="([^"]*)"`)
	richDest      = regexp.MustCompile(`destination\s+address="([^"]*)"`)
	richServiceRE = regexp.MustCompile(`service\s+name="([^"]*)"`)
)

func parseRichRule(line, zone string, defaultZone bool, seq int) (Rule, bool) {
	attrs := map[string]string{}
	for _, m := range richAttr.FindAllStringSubmatch(line, -1) {
		attrs[strings.ToLower(m[1])] = m[2]
	}
	rule := Rule{
		Ref:     fmt.Sprintf("firewalld:%s:rich:%d", zone, seq),
		Backend: "firewalld", Family: "ipv4", Table: "zone", Chain: zone,
		Direction: "in", Action: "unknown", Protocol: "all", Source: "any",
		Destination: "any", Zone: zone, DefaultZone: defaultZone, Raw: line,
	}
	if attrs["family"] == "ipv6" {
		rule.Family = "ipv6"
	}
	if attrs["direction"] == "out" {
		rule.Direction = "out"
	}
	if source := richAddress(line, "source"); source != "" {
		rule.Source = source
	}
	if dest := richAddress(line, "destination"); dest != "" {
		rule.Destination = dest
	}
	if service := richService(line); service != "" {
		rule.Protocol, rule.Ports = "service", service
	}
	if port := attrs["port"]; port != "" {
		rule.Ports = normalizePorts(port)
	}
	if proto := attrs["protocol"]; proto != "" {
		rule.Protocol = strings.ToLower(proto)
	}
	rule.Action = richAction(line)
	return rule, true
}

func richAddress(line, key string) string {
	re := richSource
	if key == "destination" {
		re = richDest
	}
	m := re.FindStringSubmatch(line)
	if len(m) < 2 {
		return ""
	}
	return m[1]
}

func richService(line string) string {
	m := richServiceRE.FindStringSubmatch(line)
	if len(m) < 2 {
		return ""
	}
	return m[1]
}

func richAction(line string) string {
	lower := strings.ToLower(line)
	for _, verb := range []string{"accept", "reject", "drop", "mark", "log"} {
		if strings.HasSuffix(strings.TrimSpace(lower), verb) {
			switch verb {
			case "accept":
				return "allow"
			case "drop":
				return "deny"
			default:
				return verb
			}
		}
	}
	return "unknown"
}

func parseFirewalldForward(line, zone string, seq int) Forward {
	spec := strings.TrimSpace(line)
	if _, value, ok := strings.Cut(spec, ":"); ok && !strings.Contains(spec, "=") {
		spec = value
	}
	attrs := map[string]string{}
	normalized := strings.ReplaceAll(spec, ":", " ")
	for _, part := range strings.Fields(normalized) {
		if key, value, ok := strings.Cut(part, "="); ok {
			attrs[strings.ToLower(key)] = value
		}
	}
	protocol := firstNonEmpty(attrs["proto"], attrs["protocol"], "tcp")
	destinationIP := firstNonEmpty(attrs["toaddr"], attrs["to-addr"])
	fwd := Forward{
		Ref:     fmt.Sprintf("firewalld:%s:forward:%d", zone, seq),
		Backend: "firewalld", Family: "ipv4", Table: "nat", Chain: zone,
		Protocol: protocol, PublicPort: firstNonEmpty(attrs["port"], attrs["public-port"]),
		DestinationIP:   destinationIP,
		DestinationPort: firstNonEmpty(attrs["toport"], attrs["to-port"]),
		Raw:             line,
	}
	if strings.Contains(destinationIP, ":") {
		fwd.Family = "ipv6"
	}
	return fwd
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}
