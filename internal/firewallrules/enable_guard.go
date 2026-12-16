package firewallrules

// The SSH/panel guard of UFW enable. It answers one question — does every port
// the operator must retain have an any-source allow rule? — by reading
// `ufw show added`, the only UFW read that lists configured rules while the
// firewall is inactive.

import (
	"context"
	"strconv"
	"strings"
)

func normalizeGuardPorts(raw []int) ([]int, error) {
	if len(raw) == 0 {
		return []int{22}, nil
	}
	if len(raw) > maxGuardPorts {
		return nil, codedf(CodeArgsInvalid, "guard_ports 最多 %d 个", maxGuardPorts)
	}
	out := make([]int, 0, len(raw))
	seen := map[int]bool{}
	for _, port := range raw {
		if port < 1 || port > 65535 {
			return nil, coded(CodeArgsInvalid, "guard_ports 必须是 1-65535 的端口")
		}
		if seen[port] {
			continue
		}
		seen[port] = true
		out = append(out, port)
	}
	return out, nil
}

// guardUFW refuses to enable an inactive UFW unless every retained port has an
// any-source allow rule. `ufw show added` is the one read that lists configured
// rules while UFW is inactive; a read failure fails closed.
func (m *Manager) guardUFW(ctx context.Context, ports []int) error {
	res, err := m.run(ctx, "ufw", "show", "added")
	if err != nil {
		return coded(CodeGuardFailed,
			"无法读取 ufw show added；不能确认 SSH/面板端口已放行，拒绝启用："+err.Error())
	}
	if res.ExitCode != 0 {
		return coded(CodeGuardFailed,
			"ufw show added 返回非零状态；不能确认 SSH/面板端口已放行，拒绝启用："+commandDetail(res))
	}
	allowed := parseUFWAdded(res.Stdout)
	var missing []int
	for _, port := range ports {
		if !allowed.covers(port) {
			missing = append(missing, port)
		}
	}
	if len(missing) > 0 {
		return codedf(CodeGuardFailed,
			"以下端口没有任意来源的 ufw allow 规则，启用会锁死 SSH/面板：%s；请先添加放行规则",
			joinInts(missing))
	}
	return nil
}

func joinInts(values []int) string {
	parts := make([]string, 0, len(values))
	for _, value := range values {
		parts = append(parts, strconv.Itoa(value))
	}
	return strings.Join(parts, ", ")
}

// ufwAllowed is the parsed `ufw show added` rule set restricted to any-source
// incoming allow rules. It is intentionally small: the guard only needs "is
// this TCP port allowed from anywhere", not a full UFW model.
type ufwAllowed struct {
	all   bool
	ports []portSpec
}

type portSpec struct {
	lo, hi int
}

func (a ufwAllowed) covers(port int) bool {
	if a.all {
		return true
	}
	for _, spec := range a.ports {
		if port >= spec.lo && port <= spec.hi {
			return true
		}
	}
	return false
}

func parseUFWAdded(output string) ufwAllowed {
	var out ufwAllowed
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		if lower := strings.ToLower(line); strings.HasPrefix(lower, "ufw allow") {
			out.addLine(line)
		}
	}
	return out
}

func (a *ufwAllowed) addLine(line string) {
	if idx := strings.Index(strings.ToLower(line), " comment "); idx >= 0 {
		line = line[:idx]
	}
	tokens := strings.Fields(line)
	if len(tokens) < 2 || tokens[0] != "ufw" || tokens[1] != "allow" {
		return
	}
	if !ufwAnySource(tokens) || !ufwTCPOrAny(tokens) {
		return
	}
	specs, all := ufwLinePorts(tokens[2:])
	if all {
		a.all = true
		return
	}
	a.ports = append(a.ports, specs...)
}

func ufwAnySource(tokens []string) bool {
	for i := 0; i+1 < len(tokens); i++ {
		if tokens[i] != "from" {
			continue
		}
		switch tokens[i+1] {
		case "any", "0.0.0.0/0", "::/0":
			return true
		default:
			return false
		}
	}
	return true
}

func ufwTCPOrAny(tokens []string) bool {
	for i := 0; i+1 < len(tokens); i++ {
		if tokens[i] == "proto" {
			return tokens[i+1] == "tcp" || tokens[i+1] == "any"
		}
	}
	return true
}

// ufwLinePorts reads the target port of one rule. A rule with no port covers
// every port; an unparsable port covers nothing (fail closed).
func ufwLinePorts(tokens []string) ([]portSpec, bool) {
	for i := 0; i+1 < len(tokens); i++ {
		if tokens[i] != "port" {
			continue
		}
		specs, ok := parsePortSpecs(tokens[i+1])
		if !ok {
			return nil, false
		}
		return specs, false
	}
	for _, token := range tokens {
		specs, ok := parsePortSpecs(token)
		if ok {
			return specs, false
		}
		if looksLikePortToken(token) {
			return nil, false
		}
	}
	return nil, true
}

// looksLikePortToken distinguishes "22/udp" (a port this guard cannot count)
// from "from"/"any"/a CIDR, so an unsupported rule never becomes "all ports".
func looksLikePortToken(token string) bool {
	base := token
	if slash := strings.IndexByte(base, '/'); slash >= 0 {
		base = base[:slash]
	}
	if base == "" {
		return false
	}
	for _, part := range strings.Split(base, ",") {
		part = strings.TrimSpace(part)
		if lo, hi, isRange := strings.Cut(part, "-"); isRange {
			if _, e1 := strconv.Atoi(lo); e1 == nil {
				if _, e2 := strconv.Atoi(hi); e2 == nil {
					return true
				}
			}
			continue
		}
		if _, err := strconv.Atoi(part); err == nil {
			return true
		}
	}
	return false
}

func parsePortSpecs(value string) ([]portSpec, bool) {
	value = strings.TrimSpace(value)
	if slash := strings.IndexByte(value, '/'); slash >= 0 {
		proto := strings.ToLower(value[slash+1:])
		if proto != "tcp" && proto != "any" {
			return nil, false
		}
		value = value[:slash]
	}
	if value == "" || strings.EqualFold(value, "any") {
		return nil, false
	}
	var out []portSpec
	for _, part := range strings.Split(value, ",") {
		part = strings.TrimSpace(part)
		if part == "" || strings.ContainsAny(part, "/:") {
			return nil, false
		}
		if lo, hi, isRange := strings.Cut(part, "-"); isRange {
			first, e1 := strconv.Atoi(lo)
			last, e2 := strconv.Atoi(hi)
			if e1 != nil || e2 != nil || first < 1 || last > 65535 || first > last {
				return nil, false
			}
			out = append(out, portSpec{lo: first, hi: last})
			continue
		}
		port, err := strconv.Atoi(part)
		if err != nil || port < 1 || port > 65535 {
			return nil, false
		}
		out = append(out, portSpec{lo: port, hi: port})
	}
	return out, len(out) > 0
}
