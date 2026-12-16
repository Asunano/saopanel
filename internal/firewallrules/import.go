package firewallrules

// P13-4 import preview. It validates the whole document and reports create,
// existing, unsupported, invalid, adoptable-unmanaged and forward rows without
// writing. Apply re-validates and re-reads the host in import_apply.go.

import (
	"context"
	"strings"
)

// PreviewImport answers POST /v1/firewall/import/preview. It runs no write.
func (m *Manager) PreviewImport(ctx context.Context, req ImportRequest) (ImportPreviewResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.opts.Host == nil {
		return ImportPreviewResult{}, coded(CodeUnavailable, "防火墙执行层未初始化")
	}
	plan, prepared, err := m.buildImport(req)
	if err != nil {
		return ImportPreviewResult{}, err
	}
	preparedFw := m.prepareForwards(plan)
	result := ImportPreviewResult{
		SchemaVersion: SchemaVersion, Format: plan.format, Backend: plan.backend,
		Groups: []ImportGroupPreview{}, Skipped: plan.skipped,
		Adoptions: adoptPreviews(plan.adoptions), Warnings: plan.warnings,
	}
	warnings, unknown := m.previewGroups(ctx, plan, preparedByMarker(prepared), &result.Groups)
	result.Warnings = append(result.Warnings, warnings...)
	result.Warnings = append(result.Warnings,
		m.previewForwards(ctx, preparedFw, &result.Groups)...)
	result.Summary = summarizeImport(plan, result.Groups)
	result.Valid = plan.invalid == 0 && !hasInvalidGroup(plan) && unknown == 0 &&
		(result.Summary.Create+result.Summary.SkipExists > 0 ||
			result.Summary.Adopt > 0)
	if !result.Valid && len(result.Warnings) == 0 {
		result.Warnings = append(result.Warnings, "没有可导入的受管规则")
	}
	return result, nil
}

// prepareForwards validates every forward row with the writer's own validator.
// A row the writer would refuse is invalid, never silently dropped.
func (m *Manager) prepareForwards(plan *importPlan) []preparedForward {
	out := make([]preparedForward, 0, len(plan.forwards))
	for _, state := range plan.forwards {
		prepared, reason := m.prepareForward(state)
		if reason != "" {
			plan.invalid++
			plan.skipped = append(plan.skipped, ImportSkip{Marker: state.marker,
				Backend: state.backend, Reason: reason})
			continue
		}
		out = append(out, prepared)
	}
	if plan.invalid > 0 && !hasWarning(plan.warnings, "无法转换的行") {
		plan.warnings = append(plan.warnings,
			"导入文档包含无法转换的行；修正后重新预览，应用会被拒绝")
	}
	return out
}

func hasWarning(warnings []string, needle string) bool {
	for _, warning := range warnings {
		if strings.Contains(warning, needle) {
			return true
		}
	}
	return false
}

func adoptPreviews(candidates []adoptCandidate) []AdoptPreview {
	out := make([]AdoptPreview, 0, len(candidates))
	for _, cand := range candidates {
		out = append(out, AdoptPreview{
			Ref: cand.ref, Backend: cand.backend, Family: cand.family,
			Direction: cand.direction, Action: cand.action, Protocol: cand.protocol,
			Ports: cand.ports, Source: cand.source, Adoptable: true,
		})
	}
	return out
}

// previewForwards checks each forward marker against the host without touching
// the filter chains.
func (m *Manager) previewForwards(ctx context.Context, prepared []preparedForward,
	out *[]ImportGroupPreview) []string {
	var warnings []string
	for _, forward := range prepared {
		exists, err := m.forwardMarkerExists(ctx, forward)
		if err != nil {
			preview := forward.preview
			preview.Outcome, preview.Reason = "unknown", "无法检查主机现有转发标识"
			*out = append(*out, preview)
			warnings = append(warnings,
				"无法检查转发 "+forward.marker+" 是否已存在："+err.Error())
			continue
		}
		preview := forward.preview
		if exists {
			preview.Outcome, preview.Reason = "skip_exists", "主机已有相同 marker"
		}
		*out = append(*out, preview)
	}
	return warnings
}

func preparedByMarker(groups []preparedGroup) map[string]preparedGroup {
	out := make(map[string]preparedGroup, len(groups))
	for _, group := range groups {
		out[group.marker] = group
	}
	return out
}

// previewGroups walks the document order. An invalid group is reported in
// place; an unreadable host marks the group unknown and the preview invalid.
func (m *Manager) previewGroups(ctx context.Context, plan *importPlan,
	prepared map[string]preparedGroup, out *[]ImportGroupPreview) ([]string, int) {
	var warnings []string
	unknown := 0
	for _, group := range plan.groups {
		if group.invalid != "" {
			*out = append(*out, invalidGroupPreview(group))
			continue
		}
		ready, ok := prepared[group.marker]
		if !ok {
			*out = append(*out, invalidGroupPreview(group))
			continue
		}
		exists, err := m.markerExists(ctx, ready.expansion, ready.marker)
		if err != nil {
			preview := ready.preview
			preview.Outcome, preview.Reason = "unknown", "无法检查主机现有标识"
			*out = append(*out, preview)
			warnings = append(warnings, "无法检查 "+group.marker+" 是否已存在："+err.Error())
			unknown++
			continue
		}
		preview := ready.preview
		if exists {
			preview.Outcome, preview.Reason = "skip_exists", "主机已有相同 marker"
		}
		*out = append(*out, preview)
	}
	return warnings, unknown
}

func invalidGroupPreview(group *importGroupState) ImportGroupPreview {
	return ImportGroupPreview{
		Marker: group.marker, Backend: group.backend, Family: group.family,
		Direction: group.direction, Action: group.action, Protocol: group.protocol,
		Ports: strings.Join(group.ports, ","), Sources: group.sources,
		Note: group.note, Outcome: "invalid", Reason: group.invalid,
	}
}

func summarizeImport(plan *importPlan, groups []ImportGroupPreview) ImportSummary {
	out := ImportSummary{Groups: len(groups), Unmanaged: plan.unmanaged,
		Unsupported: plan.unsupported, Invalid: plan.invalid,
		Adopt: len(plan.adoptions), Companion: plan.companion,
		Forwards: len(plan.forwards)}
	for _, group := range groups {
		switch group.Outcome {
		case "create":
			out.Create++
		case "skip_exists":
			out.SkipExists++
		case "invalid", "unknown":
			out.Invalid++
		}
		if group.Kind == "forward" {
			out.ForwardsOut++
		}
	}
	return out
}

func hasInvalidGroup(plan *importPlan) bool {
	for _, group := range plan.groups {
		if group.invalid != "" {
			return true
		}
	}
	return false
}

func (m *Manager) buildImport(req ImportRequest) (*importPlan, []preparedGroup, error) {
	plan, err := m.planImport(req)
	if err != nil {
		return nil, nil, err
	}
	prepared, err := m.prepareGroups(plan)
	if err != nil {
		return nil, nil, err
	}
	return plan, prepared, nil
}
