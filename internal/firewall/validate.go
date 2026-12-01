package firewall

import (
	"crypto/rand"
	"encoding/hex"
	"net"
	"regexp"
	"strings"

	"saopanel/pkg/protocol"
)

var ruleIDPattern = regexp.MustCompile(`^[a-f0-9]{16}$`)

// ValidID reports whether s is the exact 16-hex rule/change id shape. Upper
// case, prefixes and variable lengths are rejected rather than normalised.
func ValidID(s string) bool { return ruleIDPattern.MatchString(s) }

// NewID returns 16 lowercase hex characters from crypto/rand. The panel uses it
// for rule ids and the agent uses it for change ids.
func NewID() (string, error) {
	var raw [8]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", coded(protocol.CodeFirewallUnavailable, "生成随机规则标识失败")
	}
	return hex.EncodeToString(raw[:]), nil
}

// NormalizeRule validates the closed allow/deny, tcp/udp, 1..65535, source
// shape and returns canonical lowercase values. requireID is false only for
// look-only helpers; schedule/plan always carry the panel-generated id.
func NormalizeRule(in protocol.FirewallRule, requireID bool) (protocol.FirewallRule, error) {
	out := protocol.FirewallRule{
		ID:     strings.TrimSpace(in.ID),
		Action: strings.ToLower(strings.TrimSpace(in.Action)),
		Proto:  strings.ToLower(strings.TrimSpace(in.Proto)),
		Port:   in.Port,
		Source: strings.TrimSpace(in.Source),
	}
	if requireID && !ValidID(out.ID) {
		return protocol.FirewallRule{}, coded(protocol.CodeFirewallRuleInvalid,
			"规则 id 必须是面板生成的 16 位小写十六进制")
	}
	if out.ID != "" && !ValidID(out.ID) {
		return protocol.FirewallRule{}, coded(protocol.CodeFirewallRuleInvalid,
			"规则 id 格式无效")
	}
	if out.Action != "allow" && out.Action != "deny" {
		return protocol.FirewallRule{}, coded(protocol.CodeFirewallRuleInvalid,
			"action 只支持 allow 或 deny")
	}
	if out.Proto != "tcp" && out.Proto != "udp" {
		return protocol.FirewallRule{}, coded(protocol.CodeFirewallRuleInvalid,
			"proto 只支持 tcp 或 udp")
	}
	if out.Port < 1 || out.Port > 65535 {
		return protocol.FirewallRule{}, coded(protocol.CodeFirewallRuleInvalid,
			"端口必须在 1..65535")
	}
	source, err := normalizeSource(out.Source)
	if err != nil {
		return protocol.FirewallRule{}, err
	}
	out.Source = source
	return out, nil
}

func normalizeSource(value string) (string, error) {
	if strings.EqualFold(value, "any") {
		return "any", nil
	}
	if ip := net.ParseIP(value); ip != nil {
		if v4 := ip.To4(); v4 != nil {
			return v4.String(), nil
		}
		return ip.String(), nil
	}
	if _, network, err := net.ParseCIDR(value); err == nil {
		return network.String(), nil
	}
	return "", coded(protocol.CodeFirewallRuleInvalid,
		"source 只支持 any、IPv4、IPv6 或 CIDR")
}

// NormalizeGuardPorts deduplicates the operator-visible ports the panel must
// still be able to reach after a write. Empty is accepted here and rejected by
// plan/schedule, so the error belongs to the operation rather than the parser.
func NormalizeGuardPorts(ports []int) ([]int, error) {
	out := make([]int, 0, len(ports))
	seen := map[int]bool{}
	for _, port := range ports {
		if port < 1 || port > 65535 {
			return nil, coded(protocol.CodeFirewallRuleInvalid,
				"guard_ports 中的端口必须在 1..65535")
		}
		if seen[port] {
			continue
		}
		seen[port] = true
		out = append(out, port)
	}
	if len(out) > MaxGuardPorts {
		return nil, coded(protocol.CodeFirewallRuleInvalid,
			"guard_ports 最多 8 个")
	}
	return out, nil
}

func marker(id string) string { return "saopanel:" + id }

func validateGuardPorts(ports []int) ([]int, error) {
	out, err := NormalizeGuardPorts(ports)
	if err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return nil, coded(protocol.CodeFirewallRuleInvalid,
			"至少需要一个 guard_port 供写入后本机自检")
	}
	return out, nil
}
