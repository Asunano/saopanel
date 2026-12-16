package firewallstate

// Per-rule metadata: the note, timestamps, group and last observed status the
// panel keeps for a managed marker. The host marker keeps owning the rule; this
// document only describes it, so losing the file degrades the table to
// "note/time unknown" and never changes a host rule.
//
// The package stays pure: it validates and normalizes the document, but the
// privileged file lives under the agent's state directory (internal/agentcore).

import (
	"strings"
	"time"
	"unicode"
)

const (
	// RuleSchemaVersion is the on-disk rules-metadata version.
	RuleSchemaVersion = 1
	// MaxRuleNoteRunes bounds the note, matching the backend comment limit.
	MaxRuleNoteRunes = 200
	// RuleDocMaxEntries bounds one document so a broken file cannot grow the
	// response without limit.
	RuleDocMaxEntries = 4096
)

// Rule status values. normal and unused come from a local port scan, docker
// means a published container port overlaps the rule, unknown means no scan
// could decide.
const (
	StatusNormal  = "normal"
	StatusUnused  = "unused"
	StatusDocker  = "docker"
	StatusUnknown = "unknown"
)

var validStatuses = map[string]bool{
	StatusNormal: true, StatusUnused: true, StatusDocker: true, StatusUnknown: true,
}

var validRuleBackends = map[string]bool{
	"ufw": true, "iptables": true, "ip6tables": true,
	"firewalld": true, "nftables": true,
}

// RuleMeta is one managed marker's panel-owned metadata. CreatedAt is the
// first time the panel wrote the marker; StatusAt is when Status was last
// observed on the host.
type RuleMeta struct {
	Marker    string     `json:"marker"`
	GroupID   string     `json:"group_id,omitempty"`
	Backend   string     `json:"backend"`
	Note      string     `json:"note,omitempty"`
	Status    string     `json:"status"`
	CreatedAt time.Time  `json:"created_at"`
	UpdatedAt time.Time  `json:"updated_at"`
	StatusAt  *time.Time `json:"status_at,omitempty"`
}

// RuleDoc is the persisted document. Rules is always non-nil on the wire.
type RuleDoc struct {
	SchemaVersion int        `json:"schema_version"`
	UpdatedAt     time.Time  `json:"updated_at"`
	Rules         []RuleMeta `json:"rules"`
}

// DefaultRuleDoc returns an empty, valid document.
func DefaultRuleDoc(now time.Time) RuleDoc {
	return RuleDoc{SchemaVersion: RuleSchemaVersion, UpdatedAt: now.UTC(),
		Rules: []RuleMeta{}}
}

// ValidRuleStatus reports whether status is one of the four known values.
func ValidRuleStatus(status string) bool { return validStatuses[status] }

// NormalizeRuleStatus maps anything unknown to unknown; it never guesses.
func NormalizeRuleStatus(status string) string {
	status = strings.ToLower(strings.TrimSpace(status))
	if validStatuses[status] {
		return status
	}
	return StatusUnknown
}

// ValidMarker reports whether marker is exactly saopanel:<16 lowercase hex>.
func ValidMarker(marker string) bool {
	id, ok := strings.CutPrefix(strings.TrimSpace(marker), MarkerPrefix)
	return ok && validID(id)
}

// MarkerID returns the 16 hex id of a valid marker.
func MarkerID(marker string) (string, bool) {
	id, ok := strings.CutPrefix(strings.TrimSpace(marker), MarkerPrefix)
	if !ok || !validID(id) {
		return "", false
	}
	return id, true
}

// MarkerPrefix is the one managed-rule marker prefix, duplicated here so this
// package does not import the writer.
const MarkerPrefix = "saopanel:"

func validID(id string) bool {
	if len(id) != 16 {
		return false
	}
	for _, r := range id {
		if !strings.ContainsRune("0123456789abcdef", r) {
			return false
		}
	}
	return true
}

// NormalizeNote trims control characters and bounds the length. It never
// changes the meaning of a note that is already valid.
func NormalizeNote(note string) string {
	note = strings.TrimSpace(note)
	if note == "" {
		return ""
	}
	cleaned := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, note)
	cleaned = strings.TrimSpace(cleaned)
	runes := []rune(cleaned)
	if len(runes) > MaxRuleNoteRunes {
		cleaned = strings.TrimSpace(string(runes[:MaxRuleNoteRunes]))
	}
	return cleaned
}

// NewRuleMeta builds a fresh record. The caller always passes the panel clock.
func NewRuleMeta(marker, groupID, backend, note string, now time.Time) RuleMeta {
	now = now.UTC()
	statusAt := now
	return RuleMeta{
		Marker: strings.TrimSpace(marker), GroupID: strings.TrimSpace(groupID),
		Backend: strings.ToLower(strings.TrimSpace(backend)),
		Note:    NormalizeNote(note), Status: StatusUnknown,
		CreatedAt: now, UpdatedAt: now, StatusAt: &statusAt,
	}
}

// NormalizeRuleDoc repairs a document read from disk without inventing facts:
// an unknown schema becomes the current one, invalid markers and records
// without a timestamp are dropped, duplicates keep the last record.
func NormalizeRuleDoc(in RuleDoc, now time.Time) RuleDoc {
	out := DefaultRuleDoc(now)
	if in.SchemaVersion == RuleSchemaVersion {
		out.SchemaVersion = RuleSchemaVersion
	}
	if !in.UpdatedAt.IsZero() {
		out.UpdatedAt = in.UpdatedAt.UTC()
	}
	position := map[string]int{}
	for _, rule := range in.Rules {
		meta, ok := normalizeRuleMeta(rule)
		if !ok {
			continue
		}
		if at, seen := position[meta.Marker]; seen {
			out.Rules[at] = meta
			continue
		}
		if len(out.Rules) >= RuleDocMaxEntries {
			break
		}
		position[meta.Marker] = len(out.Rules)
		out.Rules = append(out.Rules, meta)
	}
	return out
}

func normalizeRuleMeta(in RuleMeta) (RuleMeta, bool) {
	marker := strings.ToLower(strings.TrimSpace(in.Marker))
	if !ValidMarker(marker) {
		return RuleMeta{}, false
	}
	out := RuleMeta{
		Marker: marker, GroupID: strings.TrimSpace(in.GroupID),
		Backend: strings.ToLower(strings.TrimSpace(in.Backend)),
		Note:    NormalizeNote(in.Note), Status: NormalizeRuleStatus(in.Status),
	}
	if !validRuleBackends[out.Backend] {
		out.Backend = ""
	}
	switch {
	case !in.CreatedAt.IsZero():
		out.CreatedAt = in.CreatedAt.UTC()
	case !in.UpdatedAt.IsZero():
		out.CreatedAt = in.UpdatedAt.UTC()
	default:
		return RuleMeta{}, false
	}
	if !in.UpdatedAt.IsZero() && !in.UpdatedAt.Before(out.CreatedAt) {
		out.UpdatedAt = in.UpdatedAt.UTC()
	} else {
		out.UpdatedAt = out.CreatedAt
	}
	if in.StatusAt != nil && !in.StatusAt.IsZero() {
		at := in.StatusAt.UTC()
		out.StatusAt = &at
	}
	return out, true
}

// Index projects the document into a marker lookup.
func (d RuleDoc) Index() map[string]RuleMeta {
	out := make(map[string]RuleMeta, len(d.Rules))
	for _, rule := range d.Rules {
		out[rule.Marker] = rule
	}
	return out
}

// UpsertRule inserts or updates one record. Updating keeps the original
// CreatedAt; a new record uses meta.CreatedAt when the caller restored it, else
// now. UpdatedAt is always now: this write is the update.
func UpsertRule(d *RuleDoc, meta RuleMeta, now time.Time) bool {
	meta, ok := normalizeRuleMeta(meta)
	if !ok {
		return false
	}
	now = now.UTC()
	meta.UpdatedAt = now
	for i := range d.Rules {
		if d.Rules[i].Marker != meta.Marker {
			continue
		}
		meta.CreatedAt = d.Rules[i].CreatedAt
		meta.GroupID = firstNonEmpty(meta.GroupID, d.Rules[i].GroupID)
		meta.Note = firstNonEmpty(meta.Note, d.Rules[i].Note)
		if meta.StatusAt == nil {
			meta.StatusAt = d.Rules[i].StatusAt
		}
		d.Rules[i] = meta
		d.UpdatedAt = now
		return true
	}
	if meta.CreatedAt.IsZero() {
		meta.CreatedAt = now
	}
	if meta.CreatedAt.After(now) {
		meta.CreatedAt = now
	}
	d.Rules = append(d.Rules, meta)
	d.UpdatedAt = now
	return true
}

// RemoveRule drops one marker. It reports whether the record existed.
func RemoveRule(d *RuleDoc, marker string) bool {
	marker = strings.ToLower(strings.TrimSpace(marker))
	for i := range d.Rules {
		if d.Rules[i].Marker != marker {
			continue
		}
		d.Rules = append(d.Rules[:i], d.Rules[i+1:]...)
		return true
	}
	return false
}

// SetRuleStatus records one observed status. It reports whether anything
// changed, so a reader can skip the file write when the table is stable.
func SetRuleStatus(d *RuleDoc, marker, status string, at time.Time) bool {
	marker = strings.ToLower(strings.TrimSpace(marker))
	status = NormalizeRuleStatus(status)
	at = at.UTC()
	for i := range d.Rules {
		if d.Rules[i].Marker != marker {
			continue
		}
		if d.Rules[i].Status == status && d.Rules[i].StatusAt != nil {
			return false
		}
		d.Rules[i].Status = status
		statusAt := at
		d.Rules[i].StatusAt = &statusAt
		d.UpdatedAt = at
		return true
	}
	return false
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
