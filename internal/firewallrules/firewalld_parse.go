package firewallrules

// Parsers for the two firewalld reads this package needs: the permanent policy
// list and one policy's rich rules. They read only; no parser can name a zone
// or a rich rule element that the writers do not build.

import (
	"regexp"
	"strconv"
	"strings"
)

var firewalldVersionRE = regexp.MustCompile(`^(\d+)\.(\d+)`)

type firewalldPolicy struct {
	name string
	rich []string
}

// parseFirewalldVersion returns major.minor from "2.1.0".
func parseFirewalldVersion(text string) (int, int, bool) {
	match := firewalldVersionRE.FindStringSubmatch(strings.TrimSpace(text))
	if len(match) < 3 {
		return 0, 0, false
	}
	major, err := strconv.Atoi(match[1])
	if err != nil {
		return 0, 0, false
	}
	minor, err := strconv.Atoi(match[2])
	if err != nil {
		return 0, 0, false
	}
	return major, minor, true
}

// parseFirewalldPolicies reads `--permanent --list-all-policies`. A policy
// heading is unindented; `rich rules:` starts the list section. A heading that
// is also a key line ("policy: x") is accepted for older output shapes.
func parseFirewalldPolicies(output string) []firewalldPolicy {
	var out []firewalldPolicy
	var cur *firewalldPolicy
	section := ""
	for _, line := range strings.Split(output, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		if line[0] != ' ' && line[0] != '\t' {
			if cur != nil {
				out = append(out, *cur)
			}
			name := strings.TrimSpace(line)
			name = strings.TrimSpace(strings.TrimSuffix(name, "(active)"))
			if value, ok := strings.CutPrefix(name, "policy:"); ok {
				name = strings.TrimSpace(value)
			}
			cur, section = &firewalldPolicy{name: name}, ""
			continue
		}
		if cur == nil {
			continue
		}
		section = parseFirewalldPolicyLine(cur, strings.TrimSpace(line), section)
	}
	if cur != nil {
		out = append(out, *cur)
	}
	return out
}

func parseFirewalldPolicyLine(policy *firewalldPolicy, trimmed, section string) string {
	if section == "rich" && strings.HasPrefix(trimmed, "rule ") {
		policy.rich = append(policy.rich, trimmed)
		return section
	}
	key, value, ok := strings.Cut(trimmed, ":")
	if !ok {
		return section
	}
	switch strings.TrimSpace(key) {
	case "rich rules":
		if strings.TrimSpace(value) != "" {
			policy.rich = append(policy.rich, strings.TrimSpace(value))
		}
		return "rich"
	default:
		return ""
	}
}

// findFirewalldPolicy returns the policy with exactly this name.
func findFirewalldPolicy(policies []firewalldPolicy, name string) (firewalldPolicy, bool) {
	for _, policy := range policies {
		if policy.name == name {
			return policy, true
		}
	}
	return firewalldPolicy{}, false
}

// splitRichRules turns the newline-separated --list-rich-rules answer into
// non-empty rule lines.
func splitRichRules(output string) []string {
	var out []string
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			out = append(out, line)
		}
	}
	return out
}

// richRulesAllMine reports whether every rule line is exactly the grammar this
// package writes. A policy carrying anything else is not deleted silently.
func richRulesAllMine(rules []string) bool {
	for _, rule := range rules {
		if !firewalldRichRuleOK(rule) {
			return false
		}
	}
	return true
}
