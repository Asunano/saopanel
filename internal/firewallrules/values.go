package firewallrules

// Closed value helpers shared by every backend: note text, port lists and
// source addresses. They never build a shell string; each result is an argv
// token or a validated component.

import (
	"fmt"
	"net"
	"strconv"
	"strings"
	"unicode"
)

func normalizeNote(raw string) (string, error) {
	note := strings.TrimSpace(raw)
	if note == "" {
		return "", nil
	}
	if len([]rune(note)) > MaxNoteRunes {
		return "", codedf(CodeArgsInvalid, "note 超过 %d 个字符", MaxNoteRunes)
	}
	if len(note) > 200 {
		return "", coded(CodeArgsInvalid, "note 超过 200 字节；内核注释上限为 256 字节")
	}
	if strings.Contains(strings.ToLower(note), MarkerPrefix) {
		return "", coded(CodeArgsInvalid, "note 不能包含 saopanel: 标记前缀")
	}
	for _, r := range note {
		if r == '"' || r == '\\' || unicode.IsControl(r) {
			return "", coded(CodeArgsInvalid, "note 不能包含引号、反斜杠或控制字符")
		}
	}
	return note, nil
}

func normalizePorts(protocol, raw string) ([]string, error) {
	text := strings.TrimSpace(raw)
	if protocol == "icmp" || protocol == "all" {
		if text != "" {
			return nil, coded(CodeArgsInvalid, "icmp/all 协议不能携带端口")
		}
		return []string{""}, nil
	}
	if text == "" {
		return nil, coded(CodeArgsInvalid, "tcp/udp 规则必须指定端口")
	}
	parts := strings.Split(text, ",")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			return nil, coded(CodeArgsInvalid, "端口列表包含空项")
		}
		lo, hi, isRange := strings.Cut(part, "-")
		first, err := parsePort(lo)
		if err != nil {
			return nil, err
		}
		if !isRange {
			out = append(out, strconv.Itoa(first))
			continue
		}
		last, err := parsePort(hi)
		if err != nil {
			return nil, err
		}
		if first > last {
			return nil, codedf(CodeArgsInvalid, "端口范围 %s 起点大于终点", part)
		}
		out = append(out, strconv.Itoa(first)+"-"+strconv.Itoa(last))
	}
	return out, nil
}

func parsePort(raw string) (int, error) {
	n, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || n < 1 || n > 65535 {
		return 0, codedf(CodeArgsInvalid, "端口 %q 不是 1-65535 的整数", raw)
	}
	return n, nil
}

// source is one normalized peer address and the family it belongs to.
type source struct {
	family string
	cidr   string
}

func normalizeSources(raw []string) ([]source, bool, error) {
	if len(raw) == 0 {
		return nil, false, nil
	}
	if len(raw) > MaxExpansion {
		return nil, true, codedf(CodeArgsInvalid, "sources 最多 %d 项", MaxExpansion)
	}
	out := make([]source, 0, len(raw))
	seen := map[string]bool{}
	for _, item := range raw {
		item = strings.TrimSpace(item)
		if item == "" {
			return nil, true, coded(CodeArgsInvalid, "sources 包含空项")
		}
		if item == "any" {
			return nil, true, coded(CodeArgsInvalid,
				"sources 不能使用 any；留空表示任意地址")
		}
		src, err := parseSource(item)
		if err != nil {
			return nil, true, err
		}
		key := src.family + "|" + src.cidr
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, src)
	}
	return out, true, nil
}

func parseSource(raw string) (source, error) {
	if strings.ContainsAny(raw, " \t\r\n") {
		return source{}, codedf(CodeArgsInvalid, "来源 %q 不能包含空白", raw)
	}
	if ip := net.ParseIP(raw); ip != nil {
		return sourceOfIP(ip, nil), nil
	}
	ip, ipnet, err := net.ParseCIDR(raw)
	if err != nil {
		return source{}, codedf(CodeArgsInvalid, "来源 %q 不是 IP 或 CIDR", raw)
	}
	return sourceOfIP(ip, ipnet), nil
}

func sourceOfIP(ip net.IP, ipnet *net.IPNet) source {
	if v4 := ip.To4(); v4 != nil {
		ones := 32
		if ipnet != nil {
			ones, _ = ipnet.Mask.Size()
		}
		return source{family: "ipv4", cidr: (&net.IPNet{IP: v4.Mask(net.CIDRMask(ones, 32)), Mask: net.CIDRMask(ones, 32)}).String()}
	}
	ones := 128
	if ipnet != nil {
		ones, _ = ipnet.Mask.Size()
	}
	return source{family: "ipv6", cidr: (&net.IPNet{IP: ip.Mask(net.CIDRMask(ones, 128)), Mask: net.CIDRMask(ones, 128)}).String()}
}

func sourcesForFamily(sources []source, family string) []string {
	out := make([]string, 0, len(sources))
	for _, src := range sources {
		if src.family == family {
			out = append(out, src.cidr)
		}
	}
	return out
}

func defaultSource(family string) string {
	if family == "ipv4" {
		return "0.0.0.0/0"
	}
	return "::/0"
}

func joinPorts(ports []string) string {
	if len(ports) == 1 && ports[0] == "" {
		return ""
	}
	return strings.Join(ports, ",")
}

func sourceList(targets []RuleTarget) []string {
	seen := map[string]bool{}
	out := make([]string, 0, 2)
	for _, t := range targets {
		if seen[t.Source] {
			continue
		}
		seen[t.Source] = true
		out = append(out, t.Source)
	}
	return out
}

// commentFor builds the backend comment: marker first so the inventory and the
// delete scan can anchor on it, then the optional note after one space.
func commentFor(marker, note string) string {
	if note == "" {
		return marker
	}
	return marker + " " + note
}

// splitMarkerComment returns the marker when comment begins with a valid one.
func splitMarkerComment(comment string) (string, bool) {
	comment = strings.TrimSpace(comment)
	if !strings.HasPrefix(comment, MarkerPrefix) {
		return "", false
	}
	rest := comment[len(MarkerPrefix):]
	id, tail, _ := strings.Cut(rest, " ")
	if !ValidID(id) {
		return "", false
	}
	if tail != "" && strings.TrimSpace(tail) == "" {
		return "", false
	}
	return MarkerPrefix + id, true
}

func describeTargets(targets []RuleTarget) string {
	parts := make([]string, 0, len(targets))
	for _, t := range targets {
		parts = append(parts, fmt.Sprintf("%s/%s/%s", t.Family, t.Chain, t.Source))
	}
	return strings.Join(parts, ", ")
}
