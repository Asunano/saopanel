package firewallrules

// firewalld uses a dedicated policy per managed group. firewalld's rich
// language has no comment attribute, and zones cannot filter host output, so a
// policy name carrying the marker is the only safe, version-stable anchor:
//
//   policy "s<16hex>" + priority -1 + ingress/egress HOST or ANY + rich rules
//
// Priority -1 places the managed policy just before zone rules, which matches
// the iptables backend's head insert: an allow can override a zone drop for the
// exact port/source the operator named, and a deny can drop before a zone
// accept. The zone target and every other policy are untouched.
//
// firewalld limits a policy name to 17 characters, so "s" + the 16-hex id is
// the longest exact marker that fits. The policy description carries the
// readable "saopanel:<id> <note>" comment.
//
// The policy target is always CONTINUE: an unmatched packet continues to the
// zone pipeline exactly as before. No zone, interface, default zone or default
// target is modified.

import (
	"net"
	"strings"
)

const firewalldPolicyPrefix = "s"

func firewalldPolicyName(id string) string { return firewalldPolicyPrefix + id }

// parseFirewalldPolicyName returns the id when name is exactly our marker.
func parseFirewalldPolicyName(name string) (string, bool) {
	rest, ok := strings.CutPrefix(name, firewalldPolicyPrefix)
	if !ok || !ValidID(rest) {
		return "", false
	}
	return rest, true
}

// firewalldDirector decides the policy's symbolic zones. HOST egress is the
// INPUT chain; HOST ingress is the OUTPUT chain.
func firewalldZones(direction string) (ingress, egress string) {
	if direction == "out" {
		return "HOST", "ANY"
	}
	return "ANY", "HOST"
}

// firewalldRichRule builds one rich rule. The source/destination is omitted for
// the all-addresses default, and the family attribute is always present.
func firewalldRichRule(t RuleTarget) string {
	var b strings.Builder
	b.WriteString(`rule family="`)
	b.WriteString(t.Family)
	b.WriteByte('"')
	if t.Source != defaultSource(t.Family) {
		if t.Direction == "in" {
			b.WriteString(` source address="`)
		} else {
			b.WriteString(` destination address="`)
		}
		b.WriteString(t.Source)
		b.WriteByte('"')
	}
	switch {
	case t.Port != "":
		b.WriteString(` port port="`)
		b.WriteString(t.Port)
		b.WriteString(`" protocol="`)
		b.WriteString(t.Protocol)
		b.WriteByte('"')
	case t.Protocol == "icmp":
		b.WriteString(` protocol value="`)
		b.WriteString(icmpProtocol(t.Protocol, t.Family))
		b.WriteByte('"')
	}
	if t.Action == "deny" {
		b.WriteString(" drop")
	} else {
		b.WriteString(" accept")
	}
	return b.String()
}

func icmpProtocol(protocol, family string) string {
	if protocol == "icmp" && family == "ipv6" {
		return "ipv6-icmp"
	}
	return protocol
}

// firewalldRichRuleOK accepts exactly the grammar firewalldRichRule emits. It
// rejects log, nflog, audit, limit, mark, masquerade, forward-port, ipset,
// reject, priority and every other rich-language element.
func firewalldRichRuleOK(rule string) bool {
	fields := strings.Fields(rule)
	if len(fields) < 3 || fields[0] != "rule" {
		return false
	}
	family, ok := quotedAttr(fields[1], "family")
	if !ok || (family != "ipv4" && family != "ipv6") {
		return false
	}
	i := 2
	if i < len(fields) && (strings.HasPrefix(fields[i], "source") ||
		strings.HasPrefix(fields[i], "destination")) {
		if i+1 >= len(fields) {
			return false
		}
		addr, ok := quotedAttr(fields[i+1], "address")
		if !ok || !addressFamilyMatches(addr, family) {
			return false
		}
		i += 2
	}
	switch {
	case i < len(fields) && fields[i] == "port":
		if i+3 >= len(fields) {
			return false
		}
		port, ok := quotedAttr(fields[i+1], "port")
		if !ok || !portToken(port) {
			return false
		}
		proto, ok := quotedAttr(fields[i+2], "protocol")
		if !ok || (proto != "tcp" && proto != "udp") {
			return false
		}
		i += 3
	case i < len(fields) && fields[i] == "protocol":
		if i+1 >= len(fields) {
			return false
		}
		value, ok := quotedAttr(fields[i+1], "value")
		if !ok || value != icmpProtocol("icmp", family) {
			return false
		}
		i += 2
	}
	return i+1 == len(fields) && (fields[i] == "accept" || fields[i] == "drop")
}

func quotedAttr(field, key string) (string, bool) {
	rest, ok := strings.CutPrefix(field, key+`="`)
	if !ok || !strings.HasSuffix(rest, `"`) || len(rest) < 2 {
		return "", false
	}
	value := rest[:len(rest)-1]
	if strings.ContainsAny(value, `"\`) {
		return "", false
	}
	return value, true
}

func addressFamilyMatches(addr, family string) bool {
	ip, _, err := net.ParseCIDR(addr)
	if err != nil {
		return false
	}
	isV4 := ip.To4() != nil
	return isV4 == (family == "ipv4")
}

// firewalldDescription is the policy description: marker + optional note. It is
// human-readable only; the policy name is the anchor.
func firewalldDescription(id, note string) string { return commentFor(markerOf(id), note) }

// firewalldArgvOK accepts exactly the policy lifecycle this package builds.
func firewalldArgvOK(args []string) bool {
	if len(args) == 0 {
		return false
	}
	switch args[0] {
	case "--version", "--state", "--reload", "--check-config", "--get-default-zone":
		return len(args) == 1
	case "--permanent":
		return firewalldPermanentArgvOK(args[1:])
	}
	if name, ok := policyFlag(args[0], "--info-policy="); ok {
		return validPolicyName(name) && len(args) == 1
	}
	if name, ok := policyFlag(args[0], "--policy="); ok {
		return validPolicyName(name) && len(args) == 2 && args[1] == "--list-rich-rules"
	}
	return false
}

func firewalldPermanentArgvOK(args []string) bool {
	if len(args) == 0 {
		return false
	}
	if len(args) == 1 && (args[0] == "--list-all-policies" || args[0] == "--list-all-zones" ||
		args[0] == "--get-default-zone") {
		return true
	}
	if name, ok := policyFlag(args[0], "--new-policy="); ok {
		return len(args) == 1 && ok && validPolicyName(name)
	}
	if name, ok := policyFlag(args[0], "--delete-policy="); ok {
		return len(args) == 1 && ok && validPolicyName(name)
	}
	if name, ok := policyFlag(args[0], "--policy="); ok {
		return validPolicyName(name) && firewalldPolicyOptionOK(args[1:])
	}
	return false
}

func firewalldPolicyOptionOK(args []string) bool {
	if len(args) != 1 {
		return false
	}
	switch {
	case args[0] == "--list-rich-rules":
		return true
	case args[0] == "--set-target=CONTINUE":
		return true
	case args[0] == "--set-priority=-1":
		return true
	case args[0] == "--add-ingress-zone=HOST" || args[0] == "--add-ingress-zone=ANY",
		args[0] == "--add-egress-zone=HOST" || args[0] == "--add-egress-zone=ANY":
		return true
	}
	if text, ok := policyFlag(args[0], "--set-description="); ok {
		marker, ok := splitMarkerComment(text)
		return ok && marker != ""
	}
	if rule, ok := policyFlag(args[0], "--add-rich-rule="); ok {
		return ok && firewalldRichRuleOK(rule)
	}
	if rule, ok := policyFlag(args[0], "--remove-rich-rule="); ok {
		return ok && firewalldRichRuleOK(rule)
	}
	return false
}

// policyFlag extracts one --flag=value option. An empty value is refused.
func policyFlag(arg, prefix string) (string, bool) {
	value, ok := strings.CutPrefix(arg, prefix)
	value = strings.TrimSpace(value)
	return value, ok && value != ""
}

func validPolicyName(name string) bool {
	_, ok := parseFirewalldPolicyName(name)
	return ok
}

func firewalldCreatePolicyArgv(name string) []string {
	return []string{"firewall-cmd", "--permanent", "--new-policy=" + name}
}

func firewalldDeletePolicyArgv(name string) []string {
	return []string{"firewall-cmd", "--permanent", "--delete-policy=" + name}
}

func firewalldTargetArgv(name string) []string {
	return []string{"firewall-cmd", "--permanent", "--policy=" + name,
		"--set-target=CONTINUE"}
}

func firewalldPriorityArgv(name string) []string {
	return []string{"firewall-cmd", "--permanent", "--policy=" + name,
		"--set-priority=-1"}
}

func firewalldZoneArgv(name, ingress, egress string) [][]string {
	return [][]string{
		{"firewall-cmd", "--permanent", "--policy=" + name,
			"--add-ingress-zone=" + ingress},
		{"firewall-cmd", "--permanent", "--policy=" + name,
			"--add-egress-zone=" + egress},
	}
}

func firewalldDescriptionArgv(name, description string) []string {
	return []string{"firewall-cmd", "--permanent", "--policy=" + name,
		"--set-description=" + description}
}

func firewalldRichArgv(name, rule string, remove bool) []string {
	verb := "--add-rich-rule="
	if remove {
		verb = "--remove-rich-rule="
	}
	return []string{"firewall-cmd", "--permanent", "--policy=" + name, verb + rule}
}

func firewalldListPoliciesArgv() []string {
	return []string{"firewall-cmd", "--permanent", "--list-all-policies"}
}

func firewalldInfoPolicyArgv(name string) []string {
	return []string{"firewall-cmd", "--info-policy=" + name}
}

func firewalldListRichArgv(name string, permanent bool) []string {
	if permanent {
		return []string{"firewall-cmd", "--permanent", "--policy=" + name,
			"--list-rich-rules"}
	}
	return []string{"firewall-cmd", "--policy=" + name, "--list-rich-rules"}
}

func firewalldReloadArgv() []string      { return []string{"firewall-cmd", "--reload"} }
func firewalldCheckConfigArgv() []string { return []string{"firewall-cmd", "--check-config"} }
func firewalldStateArgv() []string       { return []string{"firewall-cmd", "--state"} }
func firewalldVersionArgv() []string     { return []string{"firewall-cmd", "--version"} }
