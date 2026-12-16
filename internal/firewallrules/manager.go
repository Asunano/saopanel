package firewallrules

import (
	"context"
	"strings"
	"time"
)

const hostTimeout = 30 * time.Second

func (m *Manager) run(ctx context.Context, argv ...string) (ExecResult, error) {
	if m.opts.Host == nil {
		return ExecResult{}, coded(CodeUnavailable, "防火墙执行层未初始化")
	}
	runCtx, cancel := context.WithTimeout(ctx, hostTimeout)
	defer cancel()
	return m.opts.Host.Run(runCtx, argv)
}

// AddRule validates, expands, writes and persists one managed rule group.
func (m *Manager) AddRule(ctx context.Context, req AddRuleRequest) (AddRuleResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.opts.Host == nil {
		return AddRuleResult{}, coded(CodeUnavailable, "防火墙执行层未初始化")
	}
	backend, err := m.effectiveBackend(req.Backend)
	if err != nil {
		return AddRuleResult{}, err
	}
	req.Backend = backend
	e, err := normalizeAddRule(req)
	if err != nil {
		return AddRuleResult{}, err
	}
	id, err := NewID()
	if err != nil {
		return AddRuleResult{}, coded(CodeUnavailable, "无法生成规则标识")
	}
	persist, warnings, err := m.addRuleLocked(ctx, e, id)
	if err != nil {
		return AddRuleResult{}, err
	}
	marker := markerOf(id)
	warnings = append(warnings, m.recordRuleMeta(marker, id, e.backend, e.note, time.Time{})...)
	return AddRuleResult{
		SchemaVersion: SchemaVersion, ID: id, Marker: marker,
		Backend: e.backend, Family: e.family, Direction: e.direction,
		Action: e.action, Protocol: e.protocol, Ports: e.ports,
		Sources: e.sources, Note: e.note, Count: len(e.targets),
		Rules: e.targets, Native: nativeName(e, id),
		Persist: persist, Warnings: ensureWarnings(warnings),
	}, nil
}

// nativeName is the backend-specific anchor: a firewalld policy name or the
// nftables table. iptables and ufw need no extra name.
func nativeName(e expansion, id string) string {
	switch {
	case e.useFirewalld:
		return firewalldPolicyName(id)
	case e.useNFT:
		return nftFamily + " " + nftTable
	}
	return ""
}

// addRuleLocked writes one already-normalized group under a caller-chosen id.
// Import uses it with a marker read from the document; AddRule uses a fresh id.
func (m *Manager) addRuleLocked(ctx context.Context, e expansion, id string) (PersistResult, []string, error) {
	if err := m.precheckBackend(ctx, e); err != nil {
		return PersistResult{}, nil, err
	}
	marker := markerOf(id)
	found, err := m.markerExists(ctx, e, marker)
	if err != nil {
		return PersistResult{}, nil, err
	}
	if found {
		return PersistResult{}, nil, coded(CodeExists, "相同规则标识已存在于主机")
	}
	switch {
	case e.useUFW:
		warnings, err := m.addUFW(ctx, e, marker)
		if err != nil {
			return PersistResult{}, warnings, err
		}
		persist, persistWarnings := m.persistRule(ctx, e)
		warnings = append(warnings, persistWarnings...)
		if persist.Attempted && !persist.Saved {
			warnings = append(warnings, "规则已生效但未持久化；重启后可能丢失")
		}
		return persist, warnings, nil
	case e.useFirewalld:
		return m.addFirewalld(ctx, e, id)
	case e.useNFT:
		return m.addNFT(ctx, e, id)
	}
	warnings, err := m.writeRuleGroup(ctx, e, marker)
	if err != nil {
		return PersistResult{}, nil, err
	}
	persist, persistWarnings := m.persistRule(ctx, e)
	warnings = append(warnings, persistWarnings...)
	if persist.Attempted && !persist.Saved {
		warnings = append(warnings, "规则已生效但未持久化；重启后可能丢失")
	}
	return persist, warnings, nil
}

func (m *Manager) precheckBackend(ctx context.Context, e expansion) error {
	if e.useUFW {
		_, err := m.ensureUFW(ctx)
		return err
	}
	if e.useFirewalld {
		if !m.hasBinary("firewall-cmd") {
			return coded(CodeUnsupported, "主机没有安装 firewalld（firewall-cmd）")
		}
		return nil
	}
	if e.useNFT {
		if !m.hasBinary("nft") {
			return coded(CodeUnsupported, "主机没有安装 nftables（nft）")
		}
		return nil
	}
	if e.useV4 && !m.hasBinary("iptables") {
		return coded(CodeUnsupported, "主机没有安装 iptables")
	}
	if e.useV6 && !m.hasBinary("ip6tables") {
		return coded(CodeUnsupported, "主机没有安装 ip6tables")
	}
	return nil
}

func (m *Manager) rollbackRule(ctx context.Context, e expansion, marker string) {
	switch {
	case e.useUFW:
		m.cleanupUFW(ctx, marker)
	case e.useFirewalld:
		if id, ok := strings.CutPrefix(marker, MarkerPrefix); ok {
			m.rollbackFirewalld(ctx, firewalldPolicyName(id))
		}
	case e.useNFT:
		m.cleanupNFT(ctx, marker)
	default:
		for _, binary := range binariesFor(e) {
			m.cleanupIPTables(ctx, binary, marker)
		}
	}
}

// writeRuleGroup performs every write and rolls the whole marker back on the
// first failure, so a half-expanded group never survives. Import calls it
// directly; AddRule reaches the same backends through addRuleLocked.
func (m *Manager) writeRuleGroup(ctx context.Context, e expansion, marker string) ([]string, error) {
	switch {
	case e.useUFW:
		return m.addUFW(ctx, e, marker)
	case e.useFirewalld:
		if id, ok := strings.CutPrefix(marker, MarkerPrefix); ok {
			_, warnings, err := m.addFirewalld(ctx, e, id)
			return warnings, err
		}
		return nil, coded(CodeArgsInvalid, "无效的规则标识")
	case e.useNFT:
		if id, ok := strings.CutPrefix(marker, MarkerPrefix); ok {
			_, warnings, err := m.addNFT(ctx, e, id)
			return warnings, err
		}
		return nil, coded(CodeArgsInvalid, "无效的规则标识")
	}
	var warnings []string
	for _, binary := range binariesFor(e) {
		targets := targetsForFamily(e.targets, familyOfBinary(binary))
		warn, err := m.addIPTables(ctx, binary, targets, marker, e.note)
		warnings = append(warnings, warn...)
		if err != nil {
			m.rollbackRule(ctx, e, marker)
			return warnings, err
		}
	}
	return warnings, nil
}

// markerExists scans every backend the request will write. A read failure is
// fatal: a duplicate marker must never be created on a half-known host.
func (m *Manager) markerExists(ctx context.Context, e expansion, marker string) (bool, error) {
	switch {
	case e.useUFW:
		numbers, _, err := m.ufwNumbers(ctx, marker)
		return len(numbers) > 0, err
	case e.useFirewalld:
		return m.firewalldMarkerExists(ctx, marker)
	case e.useNFT:
		rules, err := m.nftMarkerRules(ctx, marker, nftFilterChains())
		return len(rules) > 0, err
	}
	for _, binary := range binariesFor(e) {
		count, _, err := m.iptablesMarkerCount(ctx, binary, marker, ruleChains)
		if err != nil {
			return false, err
		}
		if count > 0 {
			return true, nil
		}
	}
	return false, nil
}

func binariesFor(e expansion) []string {
	out := make([]string, 0, 2)
	if e.useV4 {
		out = append(out, "iptables")
	}
	if e.useV6 {
		out = append(out, "ip6tables")
	}
	return out
}

func familyOfBinary(binary string) string {
	if binary == "ip6tables" {
		return "ipv6"
	}
	return "ipv4"
}

func targetsForFamily(targets []RuleTarget, family string) []RuleTarget {
	out := make([]RuleTarget, 0, len(targets))
	for _, target := range targets {
		if target.Family == family {
			out = append(out, target)
		}
	}
	return out
}

// persistRule saves every backend the request changed.
func (m *Manager) persistRule(ctx context.Context, e expansion) (PersistResult, []string) {
	switch {
	case e.useUFW:
		res, warnings := m.persist(ctx, "ufw")
		m.recordPersist("ufw", res)
		return res, warnings
	case e.useFirewalld:
		res, warnings := m.persistFirewalld(ctx)
		m.recordPersist("firewalld", res)
		return res, warnings
	case e.useNFT:
		res, warnings := m.persistNFT(ctx)
		m.recordPersist("nftables", res)
		return res, warnings
	}
	var warnings []string
	var merged PersistResult
	first := true
	for _, binary := range binariesFor(e) {
		res, warn := m.persist(ctx, binary)
		warnings = append(warnings, warn...)
		merged = mergePersist(merged, res, first)
		first = false
	}
	m.recordPersist(strings.Join(binariesFor(e), "+"), merged)
	return merged, warnings
}

func mergePersist(dst, src PersistResult, first bool) PersistResult {
	if first {
		return src
	}
	dst.Attempted = dst.Attempted || src.Attempted
	dst.Saved = dst.Saved && src.Saved
	dst.Tool = joinNonEmpty(dst.Tool, src.Tool)
	dst.Path = joinNonEmpty(dst.Path, src.Path)
	dst.Detail = joinNonEmpty(dst.Detail, src.Detail)
	return dst
}

func joinNonEmpty(a, b string) string {
	switch {
	case a == "":
		return b
	case b == "":
		return a
	case a == b:
		return a
	default:
		return a + "; " + b
	}
}

// DeleteRule removes every rule of the marker across the backends present on
// the host. The id carries no backend, which is what lets one delete close a
// group that expanded across several backends.
func (m *Manager) DeleteRule(ctx context.Context, id string) (DeleteResult, error) {
	return m.deleteGroup(ctx, id, true, ruleChains)
}

// deleteGroup scopes the scan by kind: a rule delete never reads the nat table,
// and a forward delete never touches INPUT/OUTPUT.
func (m *Manager) deleteGroup(ctx context.Context, id string, scanRules bool,
	chains []iptablesChain) (DeleteResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.opts.Host == nil {
		return DeleteResult{}, coded(CodeUnavailable, "防火墙执行层未初始化")
	}
	id = strings.TrimSpace(id)
	if !ValidID(id) {
		return DeleteResult{}, coded(CodeArgsInvalid, "规则标识必须是 16 位小写十六进制")
	}
	marker := markerOf(id)
	deleted, backends, warnings, err := m.deleteLegacy(ctx, marker, scanRules, chains)
	if err != nil {
		return DeleteResult{}, err
	}
	more, moreBackends, moreWarnings, err := m.deleteNative(ctx, id, marker, scanRules)
	warnings = append(warnings, moreWarnings...)
	if err != nil {
		return DeleteResult{}, err
	}
	deleted += more
	backends = append(backends, moreBackends...)
	if deleted == 0 {
		return DeleteResult{}, coded(CodeNotFound, "没有找到该标识的受管规则")
	}
	persist, persistWarnings := m.persistDeleted(ctx, backends)
	warnings = append(warnings, persistWarnings...)
	if persist.Attempted && !persist.Saved {
		warnings = append(warnings, "规则已删除但持久化未完成；重启后旧规则可能恢复")
	}
	warnings = append(warnings, m.forgetRuleMeta(marker)...)
	return DeleteResult{
		SchemaVersion: SchemaVersion, ID: id, Marker: marker,
		Backend: "auto", Backends: backends, Deleted: deleted,
		Persist: persist, Warnings: ensureWarnings(warnings),
	}, nil
}

func ensureWarnings(in []string) []string {
	if in == nil {
		return []string{}
	}
	return in
}
