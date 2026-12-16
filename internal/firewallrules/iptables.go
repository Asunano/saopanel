package firewallrules

import (
	"context"
	"strings"
	"time"
)

// iptablesPlan is the fixed chain set a rule or a forward may touch. Docker
// chains are deliberately absent and chainAllowed rejects them at the host.
type iptablesChain struct {
	table string
	chain string
}

// ruleChains are the only chains a port/source rule may touch. forwardChains
// are the only chains a DNAT group may touch; keeping them separate means a
// kernel without the nat table can still add and delete a filter rule.
var (
	ruleChains    = []iptablesChain{{table: "filter", chain: "INPUT"}, {table: "filter", chain: "OUTPUT"}}
	forwardChains = []iptablesChain{{table: "nat", chain: "PREROUTING"}, {table: "filter", chain: "FORWARD"}}
)

func (m *Manager) hasBinary(name string) bool {
	_, err := m.opts.Host.LookPath(name)
	return err == nil
}

// addIPTables writes every target for one binary. A failure after the first
// write deletes the whole marker so no half-expanded group survives.
func (m *Manager) addIPTables(ctx context.Context, binary string,
	targets []RuleTarget, marker string, note string) ([]string, error) {
	comment := commentFor(marker, note)
	for _, target := range targets {
		res, err := m.run(ctx, iptablesAddArgv(binary, target, comment)...)
		if err != nil {
			m.cleanupIPTables(ctx, binary, marker)
			return nil, coded(CodeApplyFailed, "执行 "+binary+" 失败："+err.Error())
		}
		if res.ExitCode != 0 {
			m.cleanupIPTables(ctx, binary, marker)
			return nil, coded(CodeApplyFailed,
				binary+" 添加规则失败："+commandDetail(res))
		}
	}
	seen, warnings, err := m.iptablesMarkerCount(ctx, binary, marker, ruleChains)
	if err != nil {
		m.cleanupIPTables(ctx, binary, marker)
		return warnings, err
	}
	if seen < len(targets) {
		m.cleanupIPTables(ctx, binary, marker)
		return warnings, codedf(CodeApplyFailed,
			"%s 添加后只找到 %d/%d 条标记规则，已清理本次写入",
			binary, seen, len(targets))
	}
	return warnings, nil
}

func (m *Manager) cleanupIPTables(ctx context.Context, binary, marker string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
	defer cancel()
	_, _, _ = m.deleteIPTables(ctx, binary, marker, ruleChains)
}

// deleteIPTables removes every marked rule this package can own. It never
// flushes: each line is read from -S and replayed as one -D with the same
// argv tokens, so an unmarked rule or another chain is untouched.
func (m *Manager) deleteIPTables(ctx context.Context, binary, marker string,
	chains []iptablesChain) (int, []string, error) {
	if !m.hasBinary(binary) {
		return 0, nil, nil
	}
	deleted := 0
	var warnings []string
	for _, entry := range chains {
		lines, err := m.iptablesLines(ctx, binary, entry.table, entry.chain)
		if err != nil {
			return deleted, warnings, err
		}
		for _, line := range lines {
			tokens, ok := splitRuleTokens(line)
			if !ok || len(tokens) < 3 || tokens[0] != "-A" || tokens[1] != entry.chain {
				continue
			}
			if !ruleHasMarker(tokens, marker) {
				continue
			}
			argv := []string{binary}
			if entry.table == "nat" {
				argv = append(argv, "-t", "nat")
			}
			argv = append(argv, "-D", entry.chain)
			argv = append(argv, tokens[2:]...)
			res, runErr := m.run(ctx, argv...)
			if runErr != nil {
				return deleted, warnings,
					coded(CodeApplyFailed, "执行 "+binary+" -D 失败："+runErr.Error())
			}
			if res.ExitCode != 0 {
				return deleted, warnings,
					coded(CodeApplyFailed, binary+" 删除规则失败："+commandDetail(res))
			}
			deleted++
		}
	}
	left, countWarnings, err := m.iptablesMarkerCount(ctx, binary, marker, chains)
	warnings = append(warnings, countWarnings...)
	if err != nil {
		return deleted, warnings, err
	}
	if left > 0 {
		return deleted, warnings, codedf(CodeApplyFailed,
			"%s 删除后仍有 %d 条标记规则", binary, left)
	}
	return deleted, warnings, nil
}

func (m *Manager) iptablesMarkerCount(ctx context.Context, binary, marker string,
	chains []iptablesChain) (int, []string, error) {
	count := 0
	var warnings []string
	for _, entry := range chains {
		lines, err := m.iptablesLines(ctx, binary, entry.table, entry.chain)
		if err != nil {
			return count, warnings, err
		}
		for _, line := range lines {
			tokens, ok := splitRuleTokens(line)
			if !ok {
				warnings = append(warnings, "无法解析的 "+binary+" -S 行，已跳过")
				continue
			}
			if ruleHasMarker(tokens, marker) {
				count++
			}
		}
	}
	return count, warnings, nil
}

func (m *Manager) iptablesLines(ctx context.Context, binary, table, chain string) ([]string, error) {
	argv := []string{binary}
	if table == "nat" {
		argv = append(argv, "-t", "nat")
	}
	argv = append(argv, "-S", chain)
	res, err := m.run(ctx, argv...)
	if err != nil {
		return nil, coded(CodeInspectFailed, "执行 "+binary+" -S 失败："+err.Error())
	}
	if res.ExitCode != 0 {
		return nil, coded(CodeInspectFailed,
			binary+" -S 返回非零状态："+commandDetail(res))
	}
	return strings.Split(strings.TrimSpace(res.Stdout), "\n"), nil
}

// ruleHasMarker finds the exact -m comment --comment token. A marker buried in
// another comment's text does not count.
func ruleHasMarker(tokens []string, marker string) bool {
	for i := 0; i+3 < len(tokens); i++ {
		if tokens[i] != "-m" || tokens[i+1] != "comment" || tokens[i+2] != "--comment" {
			continue
		}
		if found, ok := splitMarkerComment(tokens[i+3]); ok && found == marker {
			return true
		}
	}
	return false
}

// splitRuleTokens parses one iptables -S line. It handles the double quotes and
// backslash escapes iptables uses for a comment with spaces; the result is an
// argv slice, never a shell string.
func splitRuleTokens(line string) ([]string, bool) {
	var (
		out     []string
		cur     strings.Builder
		quoted  bool
		escaped bool
		has     bool
	)
	for _, r := range line {
		switch {
		case escaped:
			cur.WriteRune(r)
			has = true
			escaped = false
		case r == '\\':
			escaped = true
			has = true
		case r == '"':
			quoted = !quoted
			has = true
		case (r == ' ' || r == '\t') && !quoted:
			if has {
				out = append(out, cur.String())
				cur.Reset()
				has = false
			}
		case r == '\n' || r == '\r':
			return nil, false
		default:
			cur.WriteRune(r)
			has = true
		}
	}
	if quoted || escaped {
		return nil, false
	}
	if has {
		out = append(out, cur.String())
	}
	return out, len(out) > 0
}
