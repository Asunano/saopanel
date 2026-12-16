package firewallrules

// Cross-backend conversion for the takeover migration. The inventory's rule
// rows feed the same closed AddRuleRequest the normal write path accepts; a row
// that the target's model cannot express is reported as unsupported, never
// dropped and never widened.

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"sort"
	"strings"

	"saopanel/internal/firewallinventory"
)

// takeoverRow is one normalized source row.
type takeoverRow struct {
	backend   string
	family    string
	direction string
	action    string
	protocol  string
	ports     string
	source    string
	note      string
	reason    string
}

// takeoverAcc accumulates rows that share one marker.
type takeoverAcc struct {
	group       TakeoverGroup
	reason      string
	ports       map[string]bool
	sources     map[string]bool
	anySource   bool
	sourceNames map[string]bool
	rows        int
}

// planMigration converts every managed marker (and, with includeAll, every
// unmanaged row) from the active backends into the target's closed model.
func (m *Manager) planMigration(inv firewallinventory.Inventory, target string,
	includeAll bool) ([]plannedTakeover, TakeoverSummary, []TakeoverForward, error) {
	active, targetSet := takeoverSourceSets(inv, target)
	targetMarkers := takeoverTargetMarkers(inv, targetSet)
	accs, order := map[string]*takeoverAcc{}, []string{}
	summary := TakeoverSummary{}
	for _, rule := range inv.Rules {
		if !active[rule.Backend] || targetSet[rule.Backend] {
			continue
		}
		marker, managed := takeoverManagedMarker(rule)
		switch {
		case managed:
			m.addManagedRule(accs, &order, targetMarkers, marker, rule)
		case includeAll:
			m.addUnmanagedRule(accs, &order, targetMarkers, rule, &summary)
		}
	}
	groups, err := m.finalizeTakeoverGroups(accs, order, target, &summary)
	if err != nil {
		return nil, summary, nil, err
	}
	forwards := takeoverForwards(inv, active, targetSet, includeAll, &summary)
	return groups, summary, forwards, nil
}

func takeoverSourceSets(inv firewallinventory.Inventory, target string) (map[string]bool, map[string]bool) {
	active := map[string]bool{}
	for _, backend := range inv.Backends {
		if backend.Active {
			active[backend.Name] = true
		}
	}
	targetSet := map[string]bool{}
	for _, name := range takeoverRuleBackends(target) {
		targetSet[name] = true
	}
	return active, targetSet
}

func takeoverTargetMarkers(inv firewallinventory.Inventory, targetSet map[string]bool) map[string]bool {
	out := map[string]bool{}
	for _, rule := range inv.Rules {
		if !rule.Managed || !targetSet[rule.Backend] {
			continue
		}
		if marker, ok := takeoverManagedMarker(rule); ok {
			out[marker] = true
		}
	}
	return out
}

func takeoverManagedMarker(rule firewallinventory.Rule) (string, bool) {
	marker := strings.TrimSpace(rule.Marker)
	if marker == "" {
		return "", false
	}
	id, ok := strings.CutPrefix(marker, MarkerPrefix)
	if !ok || !ValidID(id) {
		return "", false
	}
	return MarkerPrefix + id, true
}

func (m *Manager) addManagedRule(accs map[string]*takeoverAcc, order *[]string,
	targetMarkers map[string]bool, marker string, rule firewallinventory.Rule) {
	key := "m|" + marker
	if targetMarkers[marker] {
		acc := ensureTakeoverAcc(accs, order, key, marker, rule.Backend)
		acc.group.Outcome = "skip_exists"
		acc.reason = "目标后端已有相同 marker"
		return
	}
	acc := ensureTakeoverAcc(accs, order, key, marker, rule.Backend)
	row, reason := convertTakeoverRow(rule, marker)
	if reason != "" {
		acc.reason = reason
		return
	}
	acc.addRow(row)
}

func (m *Manager) addUnmanagedRule(accs map[string]*takeoverAcc, order *[]string,
	targetMarkers map[string]bool, rule firewallinventory.Rule, summary *TakeoverSummary) {
	if rule.Docker {
		summary.Unmanaged++
		return
	}
	marker := stableTakeoverMarker(rule)
	key := "u|" + marker
	if targetMarkers[marker] {
		acc := ensureTakeoverAcc(accs, order, key, marker, rule.Backend)
		acc.group.Outcome = "skip_exists"
		acc.group.Unmanaged = true
		acc.reason = "目标后端已有相同生成 marker"
		return
	}
	acc := ensureTakeoverAcc(accs, order, key, marker, rule.Backend)
	acc.group.Unmanaged = true
	summary.Unmanaged++
	row, reason := convertTakeoverRow(rule, marker)
	if reason != "" {
		acc.reason = reason
		return
	}
	acc.addRow(row)
}

func ensureTakeoverAcc(accs map[string]*takeoverAcc, order *[]string,
	key, marker, source string) *takeoverAcc {
	if acc, ok := accs[key]; ok {
		acc.sourceNames[source] = true
		acc.group.Source = joinSorted(acc.sourceNames)
		return acc
	}
	acc := &takeoverAcc{
		group: TakeoverGroup{Marker: marker, Source: source,
			Sources: []string{}, Outcome: "migrate"},
		ports: map[string]bool{}, sources: map[string]bool{},
		sourceNames: map[string]bool{source: true},
	}
	accs[key] = acc
	*order = append(*order, key)
	return acc
}

func (a *takeoverAcc) addRow(row takeoverRow) {
	a.rows++
	a.sourceNames[row.backend] = true
	a.group.Source = joinSorted(a.sourceNames)
	switch {
	case a.group.Family == "":
		a.group.Family, a.group.Direction = row.family, row.direction
		a.group.Action, a.group.Protocol = row.action, row.protocol
		a.group.Note = row.note
	case a.group.Direction != row.direction || a.group.Action != row.action ||
		a.group.Protocol != row.protocol:
		a.reason = "同一 marker 的规则在方向、策略或协议上不一致"
		return
	}
	a.group.Family = mergeTakeoverFamily(a.group.Family, row.family)
	if a.group.Note != "" && row.note != "" && a.group.Note != row.note {
		a.reason = "同一 marker 的备注不一致"
		return
	}
	if a.group.Note == "" {
		a.group.Note = row.note
	}
	a.mergePorts(row.ports)
	a.mergeSource(row.source)
}

func (a *takeoverAcc) mergePorts(ports string) {
	if ports == "" {
		if len(a.ports) > 0 {
			a.reason = "同一 marker 同时包含全部端口和指定端口"
			return
		}
		return
	}
	for _, part := range strings.Split(ports, ",") {
		a.ports[part] = true
	}
}

func (a *takeoverAcc) mergeSource(source string) {
	if source == "" {
		if len(a.sources) > 0 {
			a.reason = "同一 marker 同时使用任意来源和指定来源"
			return
		}
		a.anySource = true
		return
	}
	if a.anySource {
		a.reason = "同一 marker 同时使用任意来源和指定来源"
		return
	}
	a.sources[source] = true
}

func mergeTakeoverFamily(a, b string) string {
	if a == b || b == "" {
		return a
	}
	if a == "" {
		return b
	}
	return "both"
}

func joinSorted(set map[string]bool) string {
	values := make([]string, 0, len(set))
	for value := range set {
		values = append(values, value)
	}
	sort.Strings(values)
	return strings.Join(values, ",")
}

func sortedKeys(set map[string]bool) []string {
	values := make([]string, 0, len(set))
	for value := range set {
		values = append(values, value)
	}
	sort.Strings(values)
	return values
}

// stableTakeoverMarker derives a deterministic 16-hex id for an unmanaged row,
// so preview and apply name the same marker and a retry is idempotent.
func stableTakeoverMarker(rule firewallinventory.Rule) string {
	key := strings.Join([]string{rule.Backend, rule.Table, rule.Chain, rule.Direction,
		rule.Action, rule.Protocol, rule.Ports, rule.Source, rule.Destination,
		rule.InInterface, rule.OutInterface}, "|")
	sum := sha256.Sum256([]byte(key))
	return MarkerPrefix + hex.EncodeToString(sum[:8])
}

// finalizeTakeoverGroups validates each group through the one closed rule
// model and counts the expanded host rules.
func (m *Manager) finalizeTakeoverGroups(accs map[string]*takeoverAcc,
	order []string, target string, summary *TakeoverSummary) ([]plannedTakeover, error) {
	out := make([]plannedTakeover, 0, len(accs))
	total := 0
	for _, key := range order {
		acc := accs[key]
		if len(out) >= MaxImportGroups {
			return nil, codedf(CodeImportInvalid,
				"单次系统接管最多 %d 个标记组，收到 %d", MaxImportGroups, len(accs))
		}
		planned := m.finalizeTakeoverGroup(acc, target, summary)
		total += planned.group.Count
		if total > MaxImportRules {
			return nil, codedf(CodeImportInvalid,
				"单次系统接管展开超过 %d 条规则", MaxImportRules)
		}
		out = append(out, planned)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].group.Outcome != out[j].group.Outcome {
			return out[i].group.Outcome < out[j].group.Outcome
		}
		return out[i].group.Marker < out[j].group.Marker
	})
	return out, nil
}

func (m *Manager) finalizeTakeoverGroup(acc *takeoverAcc, target string,
	summary *TakeoverSummary) plannedTakeover {
	planned := plannedTakeover{group: acc.group, marker: acc.group.Marker,
		source: acc.group.Source}
	if acc.group.Outcome == "skip_exists" {
		summary.Groups++
		summary.SkipExists++
		return planned
	}
	if acc.reason != "" {
		return takeawayUnsupported(planned, acc.reason, summary)
	}
	if target == "ip6tables" && strings.Contains(acc.group.Family, "ipv4") {
		return takeawayUnsupported(planned, "目标 ip6tables 不能承载 IPv4 规则", summary)
	}
	return m.validateTakeoverGroup(acc, planned, target, summary)
}

func takeawayUnsupported(planned plannedTakeover, reason string,
	summary *TakeoverSummary) plannedTakeover {
	planned.group.Outcome = "unsupported"
	planned.group.Reason = reason
	summary.Groups++
	summary.Unsupported++
	return planned
}

func (m *Manager) validateTakeoverGroup(acc *takeoverAcc, planned plannedTakeover,
	target string, summary *TakeoverSummary) plannedTakeover {
	request := AddRuleRequest{
		Backend: target, Family: acc.group.Family, Direction: acc.group.Direction,
		Action: acc.group.Action, Protocol: acc.group.Protocol,
		Ports: joinSorted(acc.ports), Sources: sortedKeys(acc.sources),
		Note: acc.group.Note,
	}
	expansion, err := normalizeAddRule(request)
	if err != nil {
		var codedErr *Error
		if errors.As(err, &codedErr) && codedErr.CodeName == CodeUnsupported {
			planned.group.Outcome = "unsupported"
			summary.Unsupported++
		} else {
			planned.group.Outcome = "invalid"
			summary.Invalid++
		}
		planned.group.Reason = err.Error()
		summary.Groups++
		return planned
	}
	planned.expansion = expansion
	planned.note = expansion.note
	planned.group.Backend = expansion.backend
	planned.group.Family = expansion.family
	planned.group.Direction = expansion.direction
	planned.group.Action = expansion.action
	planned.group.Protocol = expansion.protocol
	planned.group.Ports = expansion.ports
	planned.group.Sources = expansion.sources
	planned.group.Count = len(expansion.targets)
	planned.group.Outcome = "migrate"
	planned.group.Reason = ""
	if id, ok := strings.CutPrefix(acc.group.Marker, MarkerPrefix); ok {
		planned.group.GroupID = id
	}
	summary.Groups++
	summary.Migrate++
	summary.Rules += planned.group.Count
	return planned
}

func takeoverForwards(inv firewallinventory.Inventory, active, targetSet map[string]bool,
	includeAll bool, summary *TakeoverSummary) []TakeoverForward {
	out := []TakeoverForward{}
	for _, fwd := range inv.Forwards {
		if !active[fwd.Backend] || targetSet[fwd.Backend] {
			continue
		}
		if !fwd.Managed && !includeAll {
			continue
		}
		out = append(out, TakeoverForward{
			Marker: fwd.Marker, Backend: fwd.Backend, Family: fwd.Family,
			Public: fwd.PublicPort, Managed: fwd.Managed,
			Reason: "本版本不迁移转发（DNAT）；源后端规则保持不变",
		})
	}
	summary.ForwardsUnsupported = len(out)
	return out
}
