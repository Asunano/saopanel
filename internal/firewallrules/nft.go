package firewallrules

// nftables writes live in one dedicated table, "inet saopanel". The package
// creates only that table and its own chains; it never lists or flushes another
// table, never changes a chain policy, and never touches a Docker chain. Rules
// carry the same saopanel:<id> comment as the other backends and are deleted by
// their kernel handle.

import (
	"context"
	"encoding/json"
	"strings"
	"time"
)

// NFTPersistencePath is the one fixed file a save may write. It is a fragment,
// never /etc/nftables.conf: overwriting the distribution file would discard
// rules the panel does not own. The save is only reported as saved when
// /etc/nftables.conf includes this file.
const NFTPersistencePath = "/etc/nftables.d/99-saopanel.nft"

type nftDoc struct {
	Nftables []map[string]json.RawMessage `json:"nftables"`
}

type nftChainRow struct {
	Family string `json:"family"`
	Table  string `json:"table"`
	Name   string `json:"name"`
}

type nftRuleRow struct {
	Family  string `json:"family"`
	Table   string `json:"table"`
	Chain   string `json:"chain"`
	Handle  int    `json:"handle"`
	Comment string `json:"comment"`
}

type nftState struct {
	exists bool
	chains map[string]bool
	rules  []nftRuleRow
}

func (m *Manager) nftState(ctx context.Context) (nftState, error) {
	res, err := m.run(ctx, nftListTableJSONArgv()...)
	if err != nil {
		return nftState{}, coded(CodeInspectFailed, "执行 nft list table 失败："+err.Error())
	}
	if res.ExitCode != 0 {
		if nftTableMissing(res.Stderr) {
			return nftState{exists: false, chains: map[string]bool{}}, nil
		}
		return nftState{}, coded(CodeInspectFailed,
			"nft list table 返回非零状态："+commandDetail(res))
	}
	var doc nftDoc
	if err := json.Unmarshal([]byte(res.Stdout), &doc); err != nil {
		return nftState{}, coded(CodeInspectFailed,
			"nft JSON 无法解析："+err.Error())
	}
	state := nftState{exists: true, chains: map[string]bool{}}
	tableSeen := false
	for _, entry := range doc.Nftables {
		if raw, ok := entry["table"]; ok {
			var table struct {
				Family string `json:"family"`
				Name   string `json:"name"`
			}
			if json.Unmarshal(raw, &table) == nil && table.Family == nftFamily &&
				table.Name == nftTable {
				tableSeen = true
			}
		}
		if raw, ok := entry["chain"]; ok {
			var chain nftChainRow
			if json.Unmarshal(raw, &chain) == nil && chain.Family == nftFamily &&
				chain.Table == nftTable {
				state.chains[chain.Name] = true
			}
		}
		if raw, ok := entry["rule"]; ok {
			var rule nftRuleRow
			if json.Unmarshal(raw, &rule) == nil && rule.Family == nftFamily &&
				rule.Table == nftTable {
				state.rules = append(state.rules, rule)
			}
		}
	}
	state.exists = tableSeen
	return state, nil
}

// nftTableMissing recognizes nft's table-absent answer. Any other non-zero exit
// is an inspect failure: a permission or parse error must not look like "no
// table" and silently skip managed rules.
func nftTableMissing(stderr string) bool {
	text := strings.ToLower(stderr)
	return strings.Contains(text, "no such file") || strings.Contains(text, "does not exist")
}

// ensureNFTTable creates the table and the two filter chains when missing. It
// never recreates a chain that already exists.
func (m *Manager) ensureNFTTable(ctx context.Context, needForward, needNAT bool) (nftState, error) {
	if !m.hasBinary("nft") {
		return nftState{}, coded(CodeUnsupported, "主机没有安装 nftables（nft）")
	}
	state, err := m.nftState(ctx)
	if err != nil {
		return state, err
	}
	if !state.exists {
		if err := m.runNFT(ctx, nftAddTableArgv()); err != nil {
			return state, err
		}
		state.exists = true
	}
	wanted := []string{nftChainInput, nftChainOutput}
	if needForward {
		wanted = append(wanted, nftChainForward)
	}
	if needNAT {
		wanted = append(wanted, nftChainPrerouting)
	}
	for _, chain := range wanted {
		if state.chains[chain] {
			continue
		}
		if err := m.runNFT(ctx, nftAddChainArgv(chain)); err != nil {
			return state, err
		}
		state.chains[chain] = true
	}
	return state, nil
}

func (m *Manager) runNFT(ctx context.Context, argv []string) error {
	res, err := m.run(ctx, argv...)
	if err != nil {
		return coded(CodeApplyFailed, "执行 nft 失败："+err.Error())
	}
	if res.ExitCode != 0 {
		return coded(CodeApplyFailed, "nft 失败："+commandDetail(res))
	}
	return nil
}

func (m *Manager) nftMarkerRules(ctx context.Context, marker string, chains []string) ([]nftRuleRow, error) {
	if !m.hasBinary("nft") {
		return nil, nil
	}
	state, err := m.nftState(ctx)
	if err != nil {
		return nil, err
	}
	if !state.exists {
		return nil, nil
	}
	out := make([]nftRuleRow, 0, 4)
	for _, rule := range state.rules {
		if !chainIn(rule.Chain, chains) {
			continue
		}
		if found, ok := splitMarkerComment(rule.Comment); ok && found == marker {
			out = append(out, rule)
		}
	}
	return out, nil
}

func chainIn(chain string, list []string) bool {
	for _, item := range list {
		if chain == item {
			return true
		}
	}
	return false
}

func nftFilterChains() []string { return []string{nftChainInput, nftChainOutput} }
func nftForwardChains() []string {
	return []string{nftChainPrerouting, nftChainForward}
}

// addNFT creates the table, chains and every rule, then persists the fragment.
func (m *Manager) addNFT(ctx context.Context, e expansion, id string) (PersistResult, []string, error) {
	if _, err := m.ensureNFTTable(ctx, false, false); err != nil {
		return PersistResult{}, nil, err
	}
	marker := markerOf(id)
	existing, err := m.nftMarkerRules(ctx, marker, nftFilterChains())
	if err != nil {
		return PersistResult{}, nil, err
	}
	if len(existing) > 0 {
		return PersistResult{}, nil, coded(CodeExists, "相同规则标识已存在于 nftables")
	}
	comment := commentFor(marker, e.note)
	for _, target := range e.targets {
		if err := m.runNFT(ctx, nftAddRuleArgv(target, comment)); err != nil {
			m.cleanupNFT(ctx, marker)
			return PersistResult{}, nil, err
		}
	}
	written, err := m.nftMarkerRules(ctx, marker, nftFilterChains())
	if err != nil {
		m.cleanupNFT(ctx, marker)
		return PersistResult{}, nil, err
	}
	if len(written) != len(e.targets) {
		m.cleanupNFT(ctx, marker)
		return PersistResult{}, nil, codedf(CodeApplyFailed,
			"nft 添加后只找到 %d/%d 条标记规则，已清理本次写入",
			len(written), len(e.targets))
	}
	persist, warnings := m.persistNFT(ctx)
	if persist.Attempted && !persist.Saved {
		warnings = append(warnings, nftPersistWarning)
	}
	return persist, warnings, nil
}

func (m *Manager) cleanupNFT(ctx context.Context, marker string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
	defer cancel()
	_, _, _ = m.deleteNFT(ctx, marker, nftForwardChains())
	_, _, _ = m.deleteNFT(ctx, marker, nftFilterChains())
}

// deleteNFT removes every marked rule in the selected chains by handle. It
// never deletes a chain, flushes a table or touches another table.
func (m *Manager) deleteNFT(ctx context.Context, marker string, chains []string) (int, []string, error) {
	if !m.hasBinary("nft") {
		return 0, nil, nil
	}
	rules, err := m.nftMarkerRules(ctx, marker, chains)
	if err != nil {
		return 0, nil, err
	}
	deleted := 0
	for _, rule := range rules {
		if err := m.runNFT(ctx, nftDeleteRuleArgv(rule.Chain, rule.Handle)); err != nil {
			return deleted, nil, err
		}
		deleted++
	}
	left, err := m.nftMarkerRules(ctx, marker, chains)
	if err != nil {
		return deleted, nil, err
	}
	if len(left) > 0 {
		return deleted, nil, codedf(CodeApplyFailed,
			"nft 删除后仍有 %d 条标记规则", len(left))
	}
	return deleted, nil, nil
}
