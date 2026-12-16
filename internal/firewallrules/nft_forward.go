package firewallrules

// nftables DNAT: one rule in the dedicated nat prerouting chain and, when the
// caller asks, one companion accept in the dedicated forward chain. The table
// and chains are the panel's own; no other nat table is touched.

import (
	"context"
	"strconv"
)

// addNFTForward writes the DNAT pair and persists the fragment. The default
// IP-forwarding policy is only read, never changed.
func (m *Manager) addNFTForward(ctx context.Context, norm AddForwardRequest, id string) (int, []string, error) {
	if _, err := m.ensureNFTTable(ctx, norm.ForwardRule, true); err != nil {
		return 0, nil, err
	}
	marker := markerOf(id)
	existing, err := m.nftMarkerRules(ctx, marker, nftForwardChains())
	if err != nil {
		return 0, nil, err
	}
	if len(existing) > 0 {
		return 0, nil, coded(CodeExists, "相同规则标识已存在于 nftables")
	}
	comment := commentFor(marker, norm.Note)
	if err := m.runNFT(ctx, nftAddForwardArgv(norm, comment)); err != nil {
		m.cleanupNFT(ctx, marker)
		return 0, nil, err
	}
	want := 1
	if norm.ForwardRule {
		if err := m.runNFT(ctx, nftForwardAcceptArgv(norm, comment)); err != nil {
			m.cleanupNFT(ctx, marker)
			return 0, nil, err
		}
		want++
	}
	written, err := m.nftMarkerRules(ctx, marker, nftForwardChains())
	if err != nil {
		m.cleanupNFT(ctx, marker)
		return 0, nil, err
	}
	if len(written) != want {
		m.cleanupNFT(ctx, marker)
		return 0, nil, codedf(CodeApplyFailed,
			"nft 添加后只找到 %d/%d 条标记规则，已清理本次写入", len(written), want)
	}
	return want, nil, nil
}

// nftForwardTarget is the result row shown for a DNAT group.
func nftForwardTarget(norm AddForwardRequest) RuleTarget {
	source := defaultSource(norm.Family)
	return RuleTarget{
		Family: norm.Family, Direction: "in", Action: "allow",
		Protocol: norm.Protocol, Port: strconv.Itoa(norm.PublicPort),
		Source: source, Chain: nftChainPrerouting,
	}
}
