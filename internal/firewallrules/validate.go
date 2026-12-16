package firewallrules

// Closed validation of POST /v1/firewall/rules. Every field is normalized
// before a backend sees it; the request has no chain, argv, shell or rule
// number field, and an invalid field never reaches the host.

import (
	"strings"
)

var (
	validBackends = map[string]bool{
		"ufw": true, "iptables": true, "ip6tables": true,
		"firewalld": true, "nftables": true,
	}
	validFamilies  = map[string]bool{"ipv4": true, "ipv6": true, "both": true}
	validDirection = map[string]bool{"in": true, "out": true}
	validActions   = map[string]bool{"allow": true, "deny": true}
	validProtocols = map[string]bool{"tcp": true, "udp": true, "icmp": true, "all": true}
	markerAlphabet = "0123456789abcdef"
)

// ValidID reports whether id is exactly 16 lowercase hex characters.
func ValidID(id string) bool {
	if len(id) != 16 {
		return false
	}
	for i := 0; i < len(id); i++ {
		if !strings.ContainsRune(markerAlphabet, rune(id[i])) {
			return false
		}
	}
	return true
}

func markerOf(id string) string { return MarkerPrefix + id }

// expansion is one validated request after every closed field is normalized.
type expansion struct {
	backend      string
	family       string
	direction    string
	action       string
	protocol     string
	ports        string
	sources      []string
	note         string
	targets      []RuleTarget
	useUFW       bool
	useFirewalld bool
	useNFT       bool
	useV4        bool
	useV6        bool
}

// normalizeAddRule validates the closed request and expands it into concrete
// host rules. Every error is codeArgsInvalid or codeUnsupported; the caller
// never sees a partially validated request.
func normalizeAddRule(req AddRuleRequest) (expansion, error) {
	backend := strings.ToLower(strings.TrimSpace(req.Backend))
	family := strings.ToLower(strings.TrimSpace(req.Family))
	direction := strings.ToLower(strings.TrimSpace(req.Direction))
	action := strings.ToLower(strings.TrimSpace(req.Action))
	protocol := strings.ToLower(strings.TrimSpace(req.Protocol))
	switch {
	case !validBackends[backend]:
		return expansion{}, coded(CodeArgsInvalid,
			"backend 必须是 ufw、iptables、ip6tables、firewalld 或 nftables")
	case !validFamilies[family]:
		return expansion{}, coded(CodeArgsInvalid, "family 必须是 ipv4、ipv6 或 both")
	case !validDirection[direction]:
		return expansion{}, coded(CodeArgsInvalid, "direction 必须是 in 或 out")
	case !validActions[action]:
		return expansion{}, coded(CodeArgsInvalid, "action 必须是 allow 或 deny")
	case !validProtocols[protocol]:
		return expansion{}, coded(CodeArgsInvalid, "protocol 必须是 tcp、udp、icmp 或 all")
	case backend == "ufw" && direction == "out":
		return expansion{}, coded(CodeUnsupported,
			"本版本不支持 UFW 出站规则；请使用 iptables、firewalld 或 nftables 后端")
	}
	note, err := normalizeNote(req.Note)
	if err != nil {
		return expansion{}, err
	}
	ports, err := normalizePorts(protocol, req.Ports)
	if err != nil {
		return expansion{}, err
	}
	sources, explicit, err := normalizeSources(req.Sources)
	if err != nil {
		return expansion{}, err
	}
	useV4, useV6, err := backendFamilies(backend, family)
	if err != nil {
		return expansion{}, err
	}
	targets, err := expandTargets(backend, direction, action, protocol, ports,
		sources, explicit, useV4, useV6)
	if err != nil {
		return expansion{}, err
	}
	return expansion{
		backend: backend, family: family, direction: direction, action: action,
		protocol: protocol, ports: joinPorts(ports), note: note,
		sources: sourceList(targets), targets: targets,
		useUFW: backend == "ufw", useFirewalld: backend == "firewalld",
		useNFT: backend == "nftables", useV4: useV4, useV6: useV6,
	}, nil
}

// backendFamilies resolves which binaries or native families a request writes.
func backendFamilies(backend, family string) (bool, bool, error) {
	switch backend {
	case "ufw", "iptables", "firewalld", "nftables":
		return family == "ipv4" || family == "both",
			family == "ipv6" || family == "both", nil
	case "ip6tables":
		if family == "ipv4" || family == "both" {
			return false, false, coded(CodeArgsInvalid,
				"backend=ip6tables 只接受 family=ipv6")
		}
		return false, true, nil
	default:
		return false, false, coded(CodeArgsInvalid, "未知 backend")
	}
}

// expandTargets multiplies ports, sources and families. A family whose source
// list is empty is skipped when the caller supplied explicit sources.
func expandTargets(backend, direction, action, protocol string,
	ports []string, sources []source, explicit, useV4, useV6 bool) ([]RuleTarget, error) {
	families := make([]string, 0, 2)
	if useV4 {
		families = append(families, "ipv4")
	}
	if useV6 {
		families = append(families, "ipv6")
	}
	out := make([]RuleTarget, 0, len(ports)*len(families))
	for _, family := range families {
		list := sourcesForFamily(sources, family)
		if len(list) == 0 && !explicit {
			list = []string{defaultSource(family)}
		}
		for _, src := range list {
			for _, port := range ports {
				if len(out) >= MaxExpansion {
					return nil, codedf(CodeArgsInvalid,
						"单次展开超过 %d 条规则；请拆分端口或来源", MaxExpansion)
				}
				out = append(out, RuleTarget{
					Family: family, Direction: direction, Action: action,
					Protocol: protocol, Port: port, Source: src,
					Chain: chainFor(backend, direction),
				})
			}
		}
	}
	if len(out) == 0 {
		return nil, coded(CodeArgsInvalid, "family 与 sources 没有产生任何规则")
	}
	return out, nil
}

// chainFor is the logical chain label shown in a result. iptables and ufw use
// the kernel chain names; nftables and firewalld use their native lower-case
// chain/policy direction.
func chainFor(backend, direction string) string {
	switch backend {
	case "nftables", "firewalld":
		if direction == "in" {
			return "input"
		}
		return "output"
	}
	if direction == "in" {
		return "INPUT"
	}
	return "OUTPUT"
}
