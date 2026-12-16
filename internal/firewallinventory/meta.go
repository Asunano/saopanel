package firewallinventory

// Panel metadata merge. The host owns the rule; this file only projects the
// panel-owned note/time/group/status onto a managed marker. An unmanaged rule
// keeps an empty note and no timestamp: inventing either would claim the panel
// wrote a rule it never wrote.

import (
	"strings"
	"time"

	"saopanel/internal/firewallstate"
)

func (m *Manager) mergeRuleMetadata(inv *Inventory) {
	if m.opts.RuleMetadata == nil {
		return
	}
	index := m.opts.RuleMetadata()
	if len(index) == 0 {
		return
	}
	for i := range inv.Rules {
		rule := &inv.Rules[i]
		if !rule.Managed || rule.Marker == "" {
			continue
		}
		key := fullMarker(rule.Marker)
		meta, ok := index[key]
		if !ok {
			continue
		}
		mergeRuleMeta(rule, meta, key)
		if mismatch := noteMismatch(rule.Comment, key, meta.Note); mismatch {
			inv.AddWarning("标记 " + key + " 的备注与主机注释不一致；以主机注释为准")
		}
	}
	for i := range inv.Forwards {
		forward := &inv.Forwards[i]
		if !forward.Managed || forward.Marker == "" {
			continue
		}
		if meta, ok := index[fullMarker(forward.Marker)]; ok {
			mergeForwardMeta(forward, meta, fullMarker(forward.Marker))
		}
	}
}

// mergeRuleMeta keeps the backend comment authoritative for the note. The panel
// note is only a fallback for a marker whose comment carries no tail.
func mergeRuleMeta(rule *Rule, meta firewallstate.RuleMeta, key string) {
	note := commentNote(rule.Comment, key)
	if note == "" {
		note = firewallstate.NormalizeNote(meta.Note)
	}
	rule.Note = note
	rule.GroupID = meta.GroupID
	rule.CreatedAt = copyTime(meta.CreatedAt)
	rule.UpdatedAt = copyTime(meta.UpdatedAt)
	if rule.Status == "" {
		rule.Status = firewallstate.NormalizeRuleStatus(meta.Status)
		rule.StatusAt = copyTimePtr(meta.StatusAt)
	}
}

func mergeForwardMeta(forward *Forward, meta firewallstate.RuleMeta, key string) {
	note := commentNote(forward.Comment, key)
	if note == "" {
		note = firewallstate.NormalizeNote(meta.Note)
	}
	forward.Note = note
	forward.GroupID = meta.GroupID
	forward.CreatedAt = copyTime(meta.CreatedAt)
	forward.UpdatedAt = copyTime(meta.UpdatedAt)
}

// fullMarker restores the saopanel: prefix the inventory strips from its
// marker field (it keeps only the 16 hex id) so the panel metadata key is
// exact on both sides.
func fullMarker(marker string) string {
	marker = strings.TrimSpace(marker)
	if marker == "" || strings.HasPrefix(marker, firewallstate.MarkerPrefix) {
		return marker
	}
	return firewallstate.MarkerPrefix + marker
}

func commentNote(comment, marker string) string {
	comment = strings.TrimSpace(comment)
	if marker == "" || !strings.HasPrefix(comment, marker) {
		return ""
	}
	return strings.TrimSpace(strings.TrimPrefix(comment, marker))
}

func noteMismatch(comment, marker, metaNote string) bool {
	fromComment := commentNote(comment, marker)
	metaNote = firewallstate.NormalizeNote(metaNote)
	return fromComment != "" && metaNote != "" && fromComment != metaNote
}

func copyTime(value time.Time) *time.Time {
	if value.IsZero() {
		return nil
	}
	utc := value.UTC()
	return &utc
}

func copyTimePtr(value *time.Time) *time.Time {
	if value == nil || value.IsZero() {
		return nil
	}
	utc := value.UTC()
	return &utc
}
