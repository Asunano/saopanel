package firewallinventory

// P13-4 sync. Without a panel rule database the host marker is the only source
// of truth, so "sync" is a fresh, read-only reconciliation report: it groups the
// managed markers, names malformed or multi-backend markers, and never rewrites
// an unmanaged rule. The UI can use it to prove the table matches the host.

import (
	"context"
	"sort"
	"strings"
	"time"
)

// SyncSchemaVersion is the report version.
const SyncSchemaVersion = 1

// SyncReport answers POST /v1/firewall/sync.
type SyncReport struct {
	SchemaVersion     int             `json:"schema_version"`
	GeneratedAt       time.Time       `json:"generated_at"`
	ManagementBackend string          `json:"management_backend,omitempty"`
	ConfiguredMode    string          `json:"configured_mode"`
	Markers           []ManagedMarker `json:"markers"`
	Issues            []SyncIssue     `json:"issues"`
	Warnings          []string        `json:"warnings"`
}

// ManagedMarker is one marker group found on the host.
type ManagedMarker struct {
	Marker      string   `json:"marker"`
	Backends    []string `json:"backends"`
	Count       int      `json:"count"`
	RuleRefs    []string `json:"rule_refs"`
	ForwardRefs []string `json:"forward_refs,omitempty"`
}

// SyncIssue is one ambiguity the operator must resolve.
type SyncIssue struct {
	Code   string `json:"code"`
	Marker string `json:"marker,omitempty"`
	Ref    string `json:"ref,omitempty"`
	Detail string `json:"detail"`
}

// Sync answers POST /v1/firewall/sync. It changes nothing on the host.
func (m *Manager) Sync(ctx context.Context) (SyncReport, error) {
	inv, err := m.Inspect(ctx)
	if err != nil {
		return SyncReport{}, err
	}
	out := SyncReport{
		SchemaVersion: SyncSchemaVersion, GeneratedAt: m.opts.Now().UTC(),
		ManagementBackend: inv.Selected, ConfiguredMode: inv.ConfiguredMode,
		Markers: []ManagedMarker{}, Issues: []SyncIssue{},
		Warnings: append([]string{}, inv.Warnings...),
	}
	if out.ConfiguredMode == "" {
		out.ConfiguredMode = ModeAuto
	}
	groups := collectManagedMarkers(inv, &out)
	appendMarkerIssues(&out, groups)
	sort.Slice(out.Markers, func(i, j int) bool {
		return out.Markers[i].Marker < out.Markers[j].Marker
	})
	sort.Slice(out.Issues, func(i, j int) bool {
		if out.Issues[i].Code != out.Issues[j].Code {
			return out.Issues[i].Code < out.Issues[j].Code
		}
		return out.Issues[i].Marker < out.Issues[j].Marker
	})
	out.warnOutsideSelection()
	return out, nil
}

// collectManagedMarkers groups every marked rule/forward and records malformed
// comments as issues. The caller keeps the response assembly and sorting.
func collectManagedMarkers(inv Inventory, out *SyncReport) map[string]*ManagedMarker {
	groups := map[string]*ManagedMarker{}
	for _, rule := range inv.Rules {
		if rule.Managed && rule.Marker != "" {
			addManagedMarker(groups, rule.Marker, rule.Backend, rule.Ref, false)
			continue
		}
		if strings.Contains(strings.ToLower(rule.Comment), "saopanel:") {
			out.Issues = append(out.Issues, SyncIssue{Code: "malformed_marker",
				Ref: rule.Ref, Detail: "注释含 saopanel: 但不含合法 16 位标识，按只读处理"})
		}
	}
	for _, fwd := range inv.Forwards {
		if fwd.Managed && fwd.Marker != "" {
			addManagedMarker(groups, fwd.Marker, fwd.Backend, fwd.Ref, true)
		}
	}
	return groups
}

func addManagedMarker(groups map[string]*ManagedMarker, marker, backend, ref string, forward bool) {
	group := groups[marker]
	if group == nil {
		group = &ManagedMarker{Marker: marker, Backends: []string{}, RuleRefs: []string{}}
		groups[marker] = group
	}
	group.Count++
	group.Backends = appendUnique(group.Backends, backend)
	if forward {
		group.ForwardRefs = appendUnique(group.ForwardRefs, ref)
		return
	}
	group.RuleRefs = appendUnique(group.RuleRefs, ref)
}

func appendMarkerIssues(out *SyncReport, groups map[string]*ManagedMarker) {
	for _, group := range groups {
		out.Markers = append(out.Markers, *group)
		if logical := logicalBackends(group.Backends); len(logical) > 1 {
			out.Issues = append(out.Issues, SyncIssue{Code: "marker_multi_backend",
				Marker: group.Marker,
				Detail: "同一 marker 出现在多个逻辑后端：" + strings.Join(logical, ", ")})
		}
	}
}

// logicalBackends collapses ip6tables into iptables: a family=both group is two
// rows of one logical backend, not a conflict.
func logicalBackends(backends []string) []string {
	out := []string{}
	for _, backend := range backends {
		if backend == "ip6tables" {
			backend = "iptables"
		}
		out = appendUnique(out, backend)
	}
	return out
}

func appendUnique(list []string, value string) []string {
	for _, item := range list {
		if item == value {
			return list
		}
	}
	return append(list, value)
}

// warnOutsideSelection flags managed markers outside an explicit management
// backend. They are not errors: a switch only changes the write target, and the
// old backend's rules stay live and visible.
func (r *SyncReport) warnOutsideSelection() {
	if r.ConfiguredMode == ModeAuto {
		return
	}
	for _, group := range r.Markers {
		for _, backend := range group.Backends {
			if backend == r.ConfiguredMode ||
				(r.ConfiguredMode == ModeIP6T && backend == "iptables") ||
				(r.ConfiguredMode == ModeIPT && backend == "ip6tables") {
				continue
			}
			r.Warnings = append(r.Warnings,
				"受管标记 "+group.Marker+" 位于 "+backend+"，不在当前管理后端 "+r.ConfiguredMode)
		}
	}
}
