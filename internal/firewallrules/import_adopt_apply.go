package firewallrules

// Adoption apply and rollback: insert the marker version, delete the exact
// native spec, record metadata, and on failure remove the marker and restore
// the native rule.

import (
	"context"
	"time"
)

func (m *Manager) applyAdoptions(ctx context.Context, resolved []adoption,
	result *ImportResult) ([]adoption, error) {
	applied := make([]adoption, 0, len(resolved))
	for _, item := range resolved {
		id, err := NewID()
		if err != nil {
			return applied, coded(CodeUnavailable, "无法生成规则标识")
		}
		item.marker = markerOf(id)
		warnings, err := m.writeRuleGroup(ctx, item.expansion, item.marker)
		result.Warnings = append(result.Warnings, warnings...)
		if err != nil {
			return applied, err
		}
		if err := m.deleteAdoptSpec(ctx, item); err != nil {
			m.cleanupIPTables(ctx, item.cand.backend, item.marker)
			return applied, err
		}
		result.Warnings = append(result.Warnings, m.recordRuleMeta(item.marker,
			adoptGroupID(item, id), item.cand.backend, item.cand.note, time.Time{})...)
		result.Groups = append(result.Groups, adoptPreview(item, "adopted", ""))
		applied = append(applied, item)
	}
	return applied, nil
}

func (m *Manager) deleteAdoptSpec(ctx context.Context, item adoption) error {
	argv := append([]string{item.cand.backend, "-D", item.cand.chain}, item.spec...)
	res, err := m.run(ctx, argv...)
	if err != nil {
		return coded(CodeApplyFailed, "执行 "+item.cand.backend+" -D 失败："+err.Error())
	}
	if res.ExitCode != 0 {
		return coded(CodeApplyFailed,
			item.cand.backend+" 删除无标记规则失败："+commandDetail(res))
	}
	return nil
}

func (m *Manager) rollbackAdoptions(ctx context.Context, adopted []adoption) []string {
	var warnings []string
	for i := len(adopted) - 1; i >= 0; i-- {
		item := adopted[i]
		m.cleanupIPTables(ctx, item.cand.backend, item.marker)
		argv := append([]string{item.cand.backend, "-I", item.cand.chain, "1"}, item.spec...)
		res, err := m.run(ctx, argv...)
		if err != nil {
			warnings = append(warnings, "回滚接管 "+item.marker+" 失败："+err.Error())
			continue
		}
		if res.ExitCode != 0 {
			warnings = append(warnings, "回滚接管 "+item.marker+" 的原生规则失败："+commandDetail(res))
		}
	}
	return warnings
}

func adoptGroupID(item adoption, fallback string) string {
	if item.cand.groupID != "" {
		return item.cand.groupID
	}
	return fallback
}

func adoptPreview(item adoption, outcome, reason string) ImportGroupPreview {
	return ImportGroupPreview{
		Marker: item.marker, Backend: item.cand.backend, Family: item.cand.family,
		Direction: item.cand.direction, Action: item.cand.action,
		Protocol: item.cand.protocol, Ports: item.cand.ports,
		Sources: []string{item.cand.source}, Note: item.cand.note,
		Count: len(item.expansion.targets), Outcome: outcome, Reason: reason,
		GroupID: item.cand.groupID,
	}
}
