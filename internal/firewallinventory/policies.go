package firewallinventory

// firewalld policy inventory. P13 firewalld writes each managed rule group as a
// dedicated policy named "s<16hex>"; zone parsing alone cannot see those rules.
// This reader is read-only: it lists policies and turns their rich rules and
// ports into the same Rule rows the zones produce.

import (
	"fmt"
	"strings"
)

// parseFirewalldPolicies reads `firewall-cmd --permanent --list-all-policies`
// text. A policy block is an unindented "name (active)" heading followed by
// indented key/list lines. Only firewall-cmd's stable text shape is accepted.
func parseFirewalldPolicies(output string) []Rule {
	var out []Rule
	var name string
	var lines []string
	flush := func() {
		if name != "" {
			out = append(out, firewalldPolicyRules(name, lines)...)
		}
	}
	for _, line := range strings.Split(output, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		if line[0] != ' ' && line[0] != '\t' {
			flush()
			name = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(line), "(active)"))
			lines = nil
			continue
		}
		if name != "" {
			lines = append(lines, strings.TrimSpace(line))
		}
	}
	flush()
	return out
}

type policyFields struct {
	ingress     string
	egress      string
	description string
	rich        []string
	ports       []string
	services    []string
}

func firewalldPolicyRules(name string, lines []string) []Rule {
	fields := parsePolicyFields(lines)
	marker := firewalldPolicyMarker(name)
	direction := firewalldPolicyDirection(fields.ingress, fields.egress)
	comment := firewalldPolicyComment(marker, fields.description)
	out := firewalldPolicyPortRules(name, direction, marker, comment, fields.ports)
	out = append(out, firewalldPolicyServiceRules(name, direction, marker, comment, fields.services)...)
	for i, richRule := range fields.rich {
		rule, ok := parseRichRule(richRule, name, false, i+1)
		if !ok {
			continue
		}
		rule.Ref = fmt.Sprintf("firewalld:policy:%s:rich:%d", name, i+1)
		rule.Table, rule.Chain = "policy", name
		if direction == "out" && rule.Direction == "in" {
			rule.Direction = "out"
		}
		rule.Marker, rule.Managed = marker, marker != ""
		rule.Comment = comment
		out = append(out, rule)
	}
	return out
}

func parsePolicyFields(lines []string) policyFields {
	var fields policyFields
	section := ""
	for _, line := range lines {
		if section == "rich" && strings.HasPrefix(line, "rule ") {
			fields.rich = append(fields.rich, line)
			continue
		}
		key, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		key, value = strings.TrimSpace(key), strings.TrimSpace(value)
		switch key {
		case "ingress-zones":
			fields.ingress, section = value, ""
		case "egress-zones":
			fields.egress, section = value, ""
		case "description":
			fields.description, section = value, ""
		case "ports":
			fields.ports = append(fields.ports, strings.Fields(value)...)
			section = ""
		case "services":
			fields.services = append(fields.services, strings.Fields(value)...)
			section = ""
		case "rich rules":
			section = "rich"
		default:
			section = ""
		}
	}
	return fields
}

func firewalldPolicyPortRules(chain, direction, marker, comment string,
	ports []string) []Rule {
	out := []Rule{}
	for i, spec := range ports {
		rule, ok := firewalldPortRule(&firewalldZone{name: chain}, spec, false, i+1)
		if !ok {
			continue
		}
		rule.Backend, rule.Table, rule.Chain = "firewalld", "policy", chain
		rule.Direction = direction
		rule.Marker, rule.Managed = marker, marker != ""
		rule.Comment = comment
		out = append(out, rule)
	}
	return out
}

func firewalldPolicyServiceRules(chain, direction, marker, comment string,
	services []string) []Rule {
	out := []Rule{}
	for i, service := range services {
		out = append(out, Rule{
			Ref:     fmt.Sprintf("firewalld:policy:%s:service:%d", chain, i+1),
			Backend: "firewalld", Family: "both", Table: "policy", Chain: chain,
			Direction: direction, Action: "allow", Protocol: "service", Ports: service,
			Source: "any", Marker: marker, Managed: marker != "",
			Comment: comment, Raw: service,
		})
	}
	return out
}

// firewalldPolicyMarker accepts only the writer's s<16hex> policy name. Any
// other policy is read-only and gets no marker.
func firewalldPolicyMarker(name string) string {
	rest, ok := strings.CutPrefix(name, "s")
	if !ok || len(rest) != 16 {
		return ""
	}
	for _, r := range rest {
		if !strings.ContainsRune("0123456789abcdef", r) {
			return ""
		}
	}
	return "saopanel:" + rest
}

func firewalldPolicyDirection(ingress, egress string) string {
	has := func(value, want string) bool {
		for _, field := range strings.Fields(strings.ToUpper(value)) {
			if field == want {
				return true
			}
		}
		return false
	}
	if has(ingress, "HOST") && has(egress, "ANY") {
		return "out"
	}
	if has(ingress, "ANY") || has(egress, "HOST") {
		return "in"
	}
	if has(ingress, "HOST") && !has(egress, "HOST") {
		return "out"
	}
	return "in"
}

func firewalldPolicyComment(marker, description string) string {
	description = strings.TrimSpace(description)
	if marker == "" {
		return description
	}
	if strings.HasPrefix(description, marker) {
		return description
	}
	if description == "" {
		return marker
	}
	return marker + " " + description
}
