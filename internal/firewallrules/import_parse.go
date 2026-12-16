package firewallrules

// Import parsing and grouping. The exported document is one row per expanded
// host rule; importing regroups rows that share a marker and feeds the same
// closed validator AddRule uses. There is no second grammar and no argv.

import (
	"sort"
	"strings"
	"time"

	"saopanel/internal/firewallstate"
)

type importRow struct {
	marker    string
	backend   string
	family    string
	direction string
	action    string
	protocol  string
	note      string
	ports     []string
	sources   []string
	anySource bool
	ref       string
	groupID   string
	createdAt time.Time
}

type importGroupState struct {
	id        string
	marker    string
	backend   string
	family    string
	direction string
	action    string
	protocol  string
	note      string
	ports     []string
	sources   []string
	anySource bool
	rows      int
	invalid   string
	groupID   string
	createdAt time.Time
}

type preparedGroup struct {
	id        string
	marker    string
	req       AddRuleRequest
	expansion expansion
	preview   ImportGroupPreview
}

type importPlan struct {
	format           string
	backend          string
	includeUnmanaged bool
	adopt            bool
	byMarker         map[string]*importGroupState
	groups           []*importGroupState
	forwards         []*importForwardState
	adoptions        []adoptCandidate
	skipped          []ImportSkip
	warnings         []string
	unmanaged        int
	unsupported      int
	invalid          int
	companion        int
}

func (m *Manager) planImport(req ImportRequest) (*importPlan, error) {
	if strings.TrimSpace(req.Format) != ImportFormat {
		return nil, codedf(CodeImportInvalid,
			"format 必须是 %s", ImportFormat)
	}
	backend, err := m.importBackend(req)
	if err != nil {
		return nil, err
	}
	plan := &importPlan{format: req.Format, backend: backend,
		includeUnmanaged: req.IncludeUnmanaged || req.IncludeAll,
		adopt:            req.AdoptUnmanaged,
		byMarker:         map[string]*importGroupState{}}
	forwardMarkers := forwardDocMarkers(req.Forwards)
	companionRules := forwardCompanionRules(req.Rules)
	for _, rule := range req.Rules {
		if plan.addCompanion(rule, forwardMarkers) {
			continue
		}
		plan.addRuleRow(m, rule, backend)
	}
	if err := plan.addForwardRows(req.Forwards, backend, companionRules); err != nil {
		return nil, err
	}
	if len(plan.byMarker) > MaxImportGroups {
		return nil, codedf(CodeImportInvalid,
			"单次导入最多 %d 个标记组，收到 %d", MaxImportGroups, len(plan.byMarker))
	}
	plan.sortRules()
	if plan.adopt && len(plan.adoptions) == 0 {
		plan.warnings = append(plan.warnings,
			"没有可接管的未管理规则；导出时请使用 include_all=true")
	}
	if plan.invalid > 0 {
		plan.warnings = append(plan.warnings,
			"导入文档包含无法转换的行；修正后重新预览，应用会被拒绝")
	}
	return plan, nil
}

// addRuleRow validates one rule row or records why it cannot be applied. An
// unmanaged row becomes an adoption candidate only when adopt_unmanaged is set.
func (p *importPlan) addRuleRow(m *Manager, rule ImportRule, backend string) {
	row, skip, unmanaged, rowErr := m.importRow(rule, backend)
	if skip != nil {
		if unmanaged && p.adopt {
			candidate := classifyAdoptRow(rule, backend)
			if candidate.reason == "" {
				p.adoptions = append(p.adoptions, candidate)
			} else {
				skip.Reason = "不能接管：" + candidate.reason
			}
		}
		p.addSkip(*skip, unmanaged)
		return
	}
	if rowErr != nil {
		p.addSkip(ImportSkip{Marker: rule.Marker, Backend: rule.Backend,
			Reason: rowErr.Error()}, false)
		return
	}
	addImportRow(p, p.byMarker, row)
}

// addCompanion recognizes the FORWARD accept row a DNAT group wrote and skips
// it: the forward import writes that pair itself.
func (p *importPlan) addCompanion(rule ImportRule, forwardMarkers map[string]bool) bool {
	marker, managed, err := importMarker(rule)
	if err != nil || !managed || !forwardMarkers[marker] {
		return false
	}
	if !strings.EqualFold(strings.TrimSpace(rule.Chain), "FORWARD") {
		return false
	}
	p.companion++
	p.skipped = append(p.skipped, ImportSkip{Marker: rule.Marker,
		Backend: rule.Backend, Ref: rule.Ref,
		Reason: "转发配套的 FORWARD 规则由 DNAT 导入一并写入"})
	return true
}

func (p *importPlan) sortRules() {
	p.groups = p.groups[:0]
	for _, group := range p.byMarker {
		p.groups = append(p.groups, group)
	}
	sort.Slice(p.groups, func(i, j int) bool {
		return p.groups[i].marker < p.groups[j].marker
	})
}

func (m *Manager) importBackend(req ImportRequest) (string, error) {
	requested := strings.ToLower(strings.TrimSpace(req.Backend))
	if requested != "" && requested != firewallstate.ModeAuto {
		return requested, nil
	}
	if mode := m.mode(); mode != firewallstate.ModeAuto {
		return mode, nil
	}
	found := ""
	for _, rule := range req.Rules {
		backend := strings.ToLower(strings.TrimSpace(rule.Backend))
		if backend == "" {
			continue
		}
		if found != "" && found != backend {
			return "", coded(CodeImportInvalid,
				"文档混用了多个 backend，且未指定要导入的管理后端")
		}
		found = backend
	}
	if found == "" {
		for _, forward := range req.Forwards {
			backend := strings.ToLower(strings.TrimSpace(forward.Backend))
			if backend == "" {
				continue
			}
			if found != "" && found != backend {
				return "", coded(CodeImportInvalid,
					"文档混用了多个 backend，且未指定要导入的管理后端")
			}
			found = backend
		}
	}
	if found == "" {
		return "", coded(CodeImportInvalid,
			"无法确定导入后端；请设置 backend 或先选择管理后端")
	}
	return found, nil
}

// importRow validates one closed row and returns it, or a skip with the reason.
// A nil rowErr means the row is usable; a nil rowErr with skip means it is
// read-only (unmanaged) and intentionally not applied.
func (m *Manager) importRow(rule ImportRule, backend string) (*importRow, *ImportSkip, bool, error) {
	marker, managed, err := importMarker(rule)
	if err != nil {
		return nil, nil, false, err
	}
	if !managed {
		return nil, &ImportSkip{Marker: rule.Marker, Backend: rule.Backend,
			Ref: rule.Ref, Reason: "无 saopanel 标记的规则只读，不导入"}, true, nil
	}
	row, err := validateImportRule(rule, marker, backend)
	if err != nil {
		return nil, nil, false, err
	}
	return row, nil, false, nil
}

func importMarker(rule ImportRule) (string, bool, error) {
	raw := strings.TrimSpace(rule.Marker)
	if raw == "" {
		if rule.Managed != nil && *rule.Managed {
			return "", false, coded(CodeImportInvalid, "managed=true 的规则必须带 marker")
		}
		return "", false, nil
	}
	marker, ok := splitMarkerComment(raw)
	if !ok {
		return "", false, codedf(CodeImportInvalid,
			"marker %q 不是 saopanel:<16 位小写十六进制>", raw)
	}
	return marker, true, nil
}

func validateImportRule(rule ImportRule, marker, backend string) (*importRow, error) {
	rowBackend := strings.ToLower(strings.TrimSpace(rule.Backend))
	if rowBackend == "" {
		rowBackend = backend
	}
	if rowBackend != backend {
		return nil, codedf(CodeImportInvalid,
			"规则 %s 的 backend 是 %s，与导入后端 %s 不一致", marker, rowBackend, backend)
	}
	if err := importTableChain(rule, backend); err != nil {
		return nil, err
	}
	row := &importRow{
		marker: marker, backend: rowBackend,
		family:    strings.ToLower(strings.TrimSpace(rule.Family)),
		direction: strings.ToLower(strings.TrimSpace(rule.Direction)),
		action:    strings.ToLower(strings.TrimSpace(rule.Action)),
		protocol:  strings.ToLower(strings.TrimSpace(rule.Protocol)),
		ref:       rule.Ref,
		groupID:   strings.TrimSpace(rule.GroupID),
	}
	if rule.CreatedAt != nil {
		row.createdAt = rule.CreatedAt.UTC()
	}
	row.note = importNote(rule, marker)
	row.ports = importPorts(rule.Ports)
	sources, anySource, err := importSources(rule, row.direction)
	if err != nil {
		return nil, err
	}
	row.sources, row.anySource = sources, anySource
	return row, nil
}

// importTableChain keeps a document from naming a chain the writer cannot own:
// only filter INPUT/OUTPUT (and UFW's display table) are representable.
func importTableChain(rule ImportRule, backend string) error {
	table := strings.ToLower(strings.TrimSpace(rule.Table))
	if table != "" && table != "filter" && !(table == "ufw" && backend == "ufw") {
		return codedf(CodeImportInvalid,
			"规则 %s 的表 %q 不受支持；只导入 filter 规则", rule.Marker, rule.Table)
	}
	chain := strings.ToUpper(strings.TrimSpace(rule.Chain))
	if chain == "" {
		return nil
	}
	if backend == "ufw" && (chain == "IN" || chain == "OUT") {
		return nil
	}
	if chain != "INPUT" && chain != "OUTPUT" {
		return codedf(CodeImportInvalid,
			"规则 %s 的链 %q 不受支持；只导入 INPUT/OUTPUT", rule.Marker, rule.Chain)
	}
	return nil
}

func importNote(rule ImportRule, marker string) string {
	if note := strings.TrimSpace(rule.Note); note != "" {
		return note
	}
	comment := strings.TrimSpace(rule.Comment)
	if !strings.HasPrefix(comment, marker) {
		return ""
	}
	return strings.TrimSpace(strings.TrimPrefix(comment, marker))
}

func importPorts(raw string) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" || strings.EqualFold(raw, "any") {
		return nil
	}
	return splitPortList(raw)
}

func splitPortList(raw string) []string {
	out := []string{}
	seen := map[string]bool{}
	for _, part := range strings.Split(raw, ",") {
		part = strings.TrimSpace(part)
		if part == "" || seen[part] {
			continue
		}
		seen[part] = true
		out = append(out, part)
	}
	return out
}

func importSources(rule ImportRule, direction string) ([]string, bool, error) {
	out := []string{}
	seen := map[string]bool{}
	anySource := false
	primary := strings.TrimSpace(rule.Source)
	dest := strings.TrimSpace(rule.Destination)
	if direction == "in" && dest != "" && !strings.EqualFold(dest, "any") {
		return nil, false, coded(CodeImportInvalid,
			"入站规则不能指定 destination；请把来源写入 source/sources")
	}
	if direction == "out" && (primary == "" || strings.EqualFold(primary, "any")) {
		primary = dest
	} else if direction == "out" && dest != "" && !strings.EqualFold(dest, "any") &&
		!strings.EqualFold(dest, primary) {
		return nil, false, coded(CodeImportInvalid,
			"出站规则的 source 与 destination 冲突；只能指定一个远端地址")
	}
	add := func(raw string) error {
		raw = strings.TrimSpace(raw)
		if raw == "" || strings.EqualFold(raw, "any") {
			anySource = true
			return nil
		}
		if seen[raw] {
			return nil
		}
		seen[raw] = true
		out = append(out, raw)
		return nil
	}
	if err := add(primary); err != nil {
		return nil, false, err
	}
	for _, raw := range rule.Sources {
		if err := add(raw); err != nil {
			return nil, false, err
		}
	}
	if anySource && len(out) > 0 {
		return nil, false, coded(CodeImportInvalid,
			"同一规则组不能同时使用任意来源和指定来源")
	}
	return out, anySource, nil
}

func (p *importPlan) addSkip(skip ImportSkip, unmanaged bool) {
	if unmanaged {
		p.unmanaged++
		if p.includeUnmanaged {
			p.skipped = append(p.skipped, skip)
		}
		return
	}
	p.invalid++
	p.skipped = append(p.skipped, skip)
}
