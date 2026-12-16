package firewallrules

// Import grouping: rows that share a marker become one AddRuleRequest and then
// one expansion. The prepared group is what ApplyImport writes and what the
// preview displays, so preview and apply cannot drift apart.

import "strings"

func addImportRow(plan *importPlan, byMarker map[string]*importGroupState, row *importRow) {
	group := byMarker[row.marker]
	if group == nil {
		group = &importGroupState{
			id: strings.TrimPrefix(row.marker, MarkerPrefix), marker: row.marker,
			backend: row.backend, family: row.family, direction: row.direction,
			action: row.action, protocol: row.protocol, note: row.note,
			anySource: row.anySource, groupID: row.groupID, createdAt: row.createdAt,
		}
		group.ports = append(group.ports, row.ports...)
		group.sources = append(group.sources, row.sources...)
		group.rows = 1
		byMarker[row.marker] = group
		return
	}
	if group.invalid != "" {
		return
	}
	if reason := mergeImportRow(group, row); reason != "" {
		group.invalid = reason
	}
	group.rows++
}

func mergeImportRow(group *importGroupState, row *importRow) string {
	if group.backend != row.backend || group.direction != row.direction ||
		group.action != row.action || group.protocol != row.protocol {
		return "同一 marker 的规则在 backend/方向/策略/协议上不一致"
	}
	merged, ok := mergeFamily(group.family, row.family)
	if !ok {
		return "同一 marker 的规则族不一致"
	}
	group.family = merged
	if group.note != "" && row.note != "" && group.note != row.note {
		return "同一 marker 的备注不一致"
	}
	if group.note == "" {
		group.note = row.note
	}
	if group.groupID == "" {
		group.groupID = row.groupID
	}
	if group.createdAt.IsZero() && !row.createdAt.IsZero() {
		group.createdAt = row.createdAt
	}
	if group.anySource && len(row.sources) > 0 || row.anySource && len(group.sources) > 0 {
		return "同一 marker 同时使用任意来源和指定来源"
	}
	group.anySource = group.anySource || row.anySource
	group.ports = mergeStrings(group.ports, row.ports)
	group.sources = mergeStrings(group.sources, row.sources)
	return ""
}

func mergeFamily(a, b string) (string, bool) {
	if a == b {
		return a, true
	}
	if a == "" {
		return b, true
	}
	if b == "" {
		return a, true
	}
	return "both", true
}

func mergeStrings(dst, src []string) []string {
	seen := map[string]bool{}
	for _, value := range dst {
		seen[value] = true
	}
	for _, value := range src {
		if seen[value] {
			continue
		}
		seen[value] = true
		dst = append(dst, value)
	}
	return dst
}

// prepareGroups turns each consistent marker group into the same AddRuleRequest
// the normal write path accepts. An invalid group stays out of the apply set and
// is reported in preview.
func (m *Manager) prepareGroups(plan *importPlan) ([]preparedGroup, error) {
	out := make([]preparedGroup, 0, len(plan.groups))
	total := 0
	for _, group := range plan.groups {
		if group.invalid != "" {
			continue
		}
		prepared, err := m.prepareGroup(group)
		if err != nil {
			group.invalid = err.Error()
			continue
		}
		total += len(prepared.expansion.targets)
		if total > MaxImportRules {
			return nil, codedf(CodeImportInvalid,
				"单次导入展开超过 %d 条规则", MaxImportRules)
		}
		out = append(out, prepared)
	}
	return out, nil
}

func (m *Manager) prepareGroup(group *importGroupState) (preparedGroup, error) {
	req := AddRuleRequest{
		Backend: group.backend, Family: group.family,
		Direction: group.direction, Action: group.action,
		Protocol: group.protocol, Ports: strings.Join(group.ports, ","),
		Sources: group.sources, Note: group.note,
	}
	e, err := normalizeAddRule(req)
	if err != nil {
		return preparedGroup{}, err
	}
	preview := ImportGroupPreview{
		Marker: group.marker, Backend: e.backend, Family: e.family,
		Direction: e.direction, Action: e.action, Protocol: e.protocol,
		Ports: e.ports, Sources: e.sources, Note: e.note,
		Count: len(e.targets), Outcome: "create",
	}
	preview.GroupID = group.groupID
	if !group.createdAt.IsZero() {
		created := group.createdAt.UTC()
		preview.CreatedAt = &created
	}
	return preparedGroup{id: group.id, marker: group.marker, req: req,
		expansion: e, preview: preview}, nil
}
