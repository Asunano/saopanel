package firewallrules

// Adoption: turn an unmanaged iptables/ip6tables filter rule from an exported
// document into a managed panel rule. The document row is classified first
// (preview), then resolved against the live -S output (apply preflight), then
// the managed marker rule is inserted and the unmarked original is deleted. A
// failure re-inserts the original spec; nothing is flushed and no chain, nat
// table, Docker chain or firewalld zone is touched.

import (
	"context"
	"strings"
)

// adoptCandidate is one unmanaged filter row and whether it is expressible as
// the panel's closed AddRuleRequest.
type adoptCandidate struct {
	ref       string
	backend   string
	family    string
	chain     string
	direction string
	action    string
	protocol  string
	ports     string
	source    string
	note      string
	groupID   string
	reason    string
}

// adoption is a resolved candidate: the exact -S spec and the panel expansion.
type adoption struct {
	cand      adoptCandidate
	spec      []string
	marker    string
	expansion expansion
}

func classifyAdoptRow(rule ImportRule, docBackend string) adoptCandidate {
	cand := adoptCandidate{
		ref: strings.TrimSpace(rule.Ref), note: strings.TrimSpace(rule.Note),
		groupID: strings.TrimSpace(rule.GroupID),
	}
	backend := strings.ToLower(strings.TrimSpace(rule.Backend))
	if backend == "" {
		backend = strings.ToLower(strings.TrimSpace(docBackend))
	}
	if backend != "iptables" && backend != "ip6tables" {
		cand.reason = "接管只支持 iptables/ip6tables 的 filter 规则"
		return cand
	}
	if comment := strings.TrimSpace(rule.Comment); comment != "" {
		cand.reason = "规则带非 saopanel 注释，无法安全替换"
		return cand
	}
	cand.backend = backend
	if backend == "ip6tables" {
		cand.family = "ipv6"
	} else {
		cand.family = "ipv4"
	}
	cand.chain, cand.direction, cand.reason = adoptChainDirection(rule)
	if cand.reason != "" {
		return cand
	}
	cand.reason = adoptRuleValues(&cand, rule)
	return cand
}

func adoptChainDirection(rule ImportRule) (string, string, string) {
	table := strings.ToLower(strings.TrimSpace(rule.Table))
	if table != "" && table != "filter" {
		return "", "", "只接管 filter 表规则"
	}
	chain := strings.ToUpper(strings.TrimSpace(rule.Chain))
	direction := strings.ToLower(strings.TrimSpace(rule.Direction))
	switch chain {
	case "":
		switch direction {
		case "in":
			chain = "INPUT"
		case "out":
			chain = "OUTPUT"
		default:
			return "", "", "无法确定规则链；只接管入站/出站 filter 规则"
		}
	case "INPUT":
		direction = "in"
	case "OUTPUT":
		direction = "out"
	default:
		return "", "", "链 " + chain + " 不支持接管；只接管 INPUT/OUTPUT"
	}
	if direction != "in" && direction != "out" {
		return "", "", "方向 " + direction + " 不支持接管"
	}
	return chain, direction, ""
}

func adoptRuleValues(cand *adoptCandidate, rule ImportRule) string {
	action := strings.ToLower(strings.TrimSpace(rule.Action))
	if action != "allow" && action != "deny" {
		return "策略 " + action + " 不能表达为面板规则"
	}
	protocol := strings.ToLower(strings.TrimSpace(rule.Protocol))
	if protocol == "" {
		protocol = "all"
	}
	if !validProtocols[protocol] {
		return "协议 " + protocol + " 不支持接管"
	}
	ports, reason := adoptPorts(protocol, rule.Ports)
	if reason != "" {
		return reason
	}
	source, reason := adoptSource(cand.direction, rule)
	if reason != "" {
		return reason
	}
	note, err := normalizeNote(rule.Note)
	if err != nil {
		return "备注无法写入主机注释：" + err.Error()
	}
	cand.action, cand.protocol, cand.ports, cand.source, cand.note =
		action, protocol, ports, source, note
	return ""
}

func adoptPorts(protocol, raw string) (string, string) {
	text := strings.TrimSpace(raw)
	if protocol == "icmp" || protocol == "all" {
		if text != "" && !strings.EqualFold(text, "any") {
			return "", "icmp/all 规则不能携带端口"
		}
		return "", ""
	}
	if text == "" || strings.EqualFold(text, "any") {
		return "", "无端口限制的 tcp/udp 规则无法用面板规则表达"
	}
	ports, err := normalizePorts(protocol, text)
	if err != nil {
		return "", "端口 " + text + " 无法表达：" + err.Error()
	}
	return joinPorts(ports), ""
}

func adoptSource(direction string, rule ImportRule) (string, string) {
	raw := strings.TrimSpace(rule.Source)
	if len(rule.Sources) > 0 {
		if len(rule.Sources) > 1 {
			return "", "同一行包含多个来源，无法确定接管哪一条"
		}
		raw = strings.TrimSpace(rule.Sources[0])
	}
	dest := strings.TrimSpace(rule.Destination)
	if direction == "in" && dest != "" && !strings.EqualFold(dest, "any") {
		return "", "入站规则带 destination，无法表达"
	}
	if direction == "out" && (raw == "" || strings.EqualFold(raw, "any")) {
		raw = dest
	} else if direction == "out" && dest != "" && !strings.EqualFold(dest, "any") &&
		!strings.EqualFold(dest, strings.TrimSpace(rule.Source)) {
		return "", "出站规则的 source 与 destination 冲突"
	}
	if raw == "" || strings.EqualFold(raw, "any") {
		return "any", ""
	}
	if strings.HasPrefix(raw, "!") {
		return "", "取反来源无法表达"
	}
	src, err := parseSource(raw)
	if err != nil {
		return "", "来源 " + raw + " 无法表达：" + err.Error()
	}
	if (src.family == "ipv6") != (ruleFamilyIsV6(rule)) {
		return "", "来源地址族与 backend 不一致"
	}
	return src.cidr, ""
}

func ruleFamilyIsV6(rule ImportRule) bool {
	backend := strings.ToLower(strings.TrimSpace(rule.Backend))
	family := strings.ToLower(strings.TrimSpace(rule.Family))
	return backend == "ip6tables" || family == "ipv6"
}

func adoptRequest(cand adoptCandidate) AddRuleRequest {
	req := AddRuleRequest{
		Backend: cand.backend, Family: cand.family, Direction: cand.direction,
		Action: cand.action, Protocol: cand.protocol, Ports: cand.ports,
		Note: cand.note,
	}
	if cand.source != "any" {
		req.Sources = []string{cand.source}
	}
	return req
}

// resolveAdoptions reads -S once per backend/chain and matches every candidate
// to exactly one unmarked line. It writes nothing; a mismatch fails the whole
// apply before the first write.
func (m *Manager) resolveAdoptions(ctx context.Context, cands []adoptCandidate) ([]adoption, error) {
	cache := map[string][][]string{}
	out := make([]adoption, 0, len(cands))
	for _, cand := range cands {
		spec, err := m.uniqueAdoptSpec(ctx, cand, cache)
		if err != nil {
			return nil, err
		}
		e, err := normalizeAddRule(adoptRequest(cand))
		if err != nil {
			return nil, codedf(CodeImportInvalid,
				"接管 %s 无法转换为面板规则：%s", cand.ref, err.Error())
		}
		out = append(out, adoption{cand: cand, spec: spec, expansion: e})
	}
	return out, nil
}

func (m *Manager) uniqueAdoptSpec(ctx context.Context, cand adoptCandidate,
	cache map[string][][]string) ([]string, error) {
	key := cand.backend + "|" + cand.chain
	if _, ok := cache[key]; !ok {
		lines, err := m.iptablesLines(ctx, cand.backend, "filter", cand.chain)
		if err != nil {
			return nil, err
		}
		cache[key] = collectUnmarkedSpecs(lines, cand.chain)
	}
	matches := [][]string{}
	for _, spec := range cache[key] {
		if adoptSpecMatches(spec, cand) {
			matches = append(matches, spec)
		}
	}
	switch len(matches) {
	case 0:
		return nil, codedf(CodeApplyFailed,
			"主机上找不到未管理规则 %s（%s %s）；可能已变更，请重新导出后再接管",
			cand.ref, cand.backend, cand.chain)
	case 1:
		return matches[0], nil
	default:
		return nil, codedf(CodeApplyFailed,
			"未管理规则 %s 匹配到 %d 条相同规则，无法确定替换哪一条", cand.ref, len(matches))
	}
}

func collectUnmarkedSpecs(lines []string, chain string) [][]string {
	out := [][]string{}
	for _, line := range lines {
		tokens, ok := splitRuleTokens(line)
		if !ok || len(tokens) < 4 || tokens[0] != "-A" || tokens[1] != chain {
			continue
		}
		if hasMarkerToken(tokens) || !AdoptArgv(adoptProbeArgv(chain, tokens[2:])) {
			continue
		}
		out = append(out, tokens[2:])
	}
	return out
}

func adoptProbeArgv(chain string, spec []string) []string {
	argv := []string{"iptables", "-D", chain}
	return append(argv, spec...)
}

func hasMarkerToken(tokens []string) bool {
	for i := 0; i+3 < len(tokens); i++ {
		if tokens[i] == "-m" && tokens[i+1] == "comment" &&
			tokens[i+2] == "--comment" {
			return true
		}
	}
	return false
}

func adoptSpecMatches(spec []string, cand adoptCandidate) bool {
	protocol, ports, source, destination, action := "", "", "any", "any", ""
	for i := 0; i+1 < len(spec); i += 2 {
		switch spec[i] {
		case "-p":
			protocol = spec[i+1]
		case "--dport":
			ports = strings.ReplaceAll(spec[i+1], ":", "-")
		case "-s":
			source = spec[i+1]
		case "-d":
			destination = spec[i+1]
		case "-j":
			action = strings.ToLower(spec[i+1])
		}
	}
	if protocol == "" {
		protocol = "all"
	}
	if action == "accept" {
		action = "allow"
	} else if action == "drop" {
		action = "deny"
	}
	peer := source
	if cand.direction == "out" {
		peer = destination
	}
	return protocol == cand.protocol && ports == cand.ports &&
		adoptSourceEqual(peer, cand.source, cand.family) && action == cand.action
}

func adoptSourceEqual(line, cand, family string) bool {
	line = strings.TrimSpace(line)
	cand = strings.TrimSpace(cand)
	if line == "" {
		line = "any"
	}
	if cand == "" {
		cand = "any"
	}
	if line == cand {
		return true
	}
	anyPair := map[string]string{"ipv4": "0.0.0.0/0", "ipv6": "::/0"}[family]
	return (line == "any" && cand == anyPair) || (cand == "any" && line == anyPair)
}
