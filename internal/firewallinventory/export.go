package firewallinventory

// P13-4 export. It is a pure projection of one fresh inventory: managed rows by
// default, unmanaged rows only when include_all is set. It never writes a host
// rule and never carries a secret or an environment value.

import (
	"context"
	"strings"
	"time"
)

// ExportFormat is the stable document format. Import refuses anything else.
const ExportFormat = "saopanel-firewall/v1"

// ExportDoc is the downloaded JSON.
type ExportDoc struct {
	Format         string          `json:"format"`
	SchemaVersion  int             `json:"schema_version"`
	Backend        string          `json:"backend,omitempty"`
	ConfiguredMode string          `json:"configured_mode"`
	ExportedAt     time.Time       `json:"exported_at"`
	IncludeAll     bool            `json:"include_all"`
	Rules          []ExportRule    `json:"rules"`
	Forwards       []ExportForward `json:"forwards"`
	Settings       ExportSettings  `json:"settings"`
	Warnings       []string        `json:"warnings"`
}

// ExportRule is one host rule row. The importer regroups rows by marker.
type ExportRule struct {
	Marker      string     `json:"marker,omitempty"`
	Managed     bool       `json:"managed"`
	Backend     string     `json:"backend"`
	Family      string     `json:"family"`
	Table       string     `json:"table,omitempty"`
	Chain       string     `json:"chain,omitempty"`
	Direction   string     `json:"direction"`
	Action      string     `json:"action"`
	Protocol    string     `json:"protocol"`
	Ports       string     `json:"ports,omitempty"`
	Source      string     `json:"source,omitempty"`
	Destination string     `json:"destination,omitempty"`
	Comment     string     `json:"comment,omitempty"`
	Note        string     `json:"note,omitempty"`
	Ref         string     `json:"ref,omitempty"`
	GroupID     string     `json:"group_id,omitempty"`
	CreatedAt   *time.Time `json:"created_at,omitempty"`
	UpdatedAt   *time.Time `json:"updated_at,omitempty"`
	Status      string     `json:"status,omitempty"`
}

// ExportForward is one read-only forward row. Import currently reports these as
// unsupported rather than silently dropping them.
type ExportForward struct {
	Marker          string `json:"marker,omitempty"`
	Managed         bool   `json:"managed"`
	Backend         string `json:"backend"`
	Family          string `json:"family"`
	Table           string `json:"table,omitempty"`
	Chain           string `json:"chain,omitempty"`
	Protocol        string `json:"protocol"`
	PublicPort      string `json:"public_port,omitempty"`
	Source          string `json:"source,omitempty"`
	DestinationIP   string `json:"destination_ip,omitempty"`
	DestinationPort string `json:"destination_port,omitempty"`
	Comment         string `json:"comment,omitempty"`
	Note            string `json:"note,omitempty"`
	Ref             string `json:"ref,omitempty"`
	// ForwardRule records whether the matching filter FORWARD accept exists, so
	// a round trip restores the same DNAT pair.
	ForwardRule bool       `json:"forward_rule,omitempty"`
	GroupID     string     `json:"group_id,omitempty"`
	CreatedAt   *time.Time `json:"created_at,omitempty"`
	UpdatedAt   *time.Time `json:"updated_at,omitempty"`
}

// ExportSettings is host state the document can round-trip informationally.
type ExportSettings struct {
	Ping     *bool `json:"ping,omitempty"`
	PingIPv6 *bool `json:"ping_ipv6,omitempty"`
}

// Export answers GET /v1/firewall/export.
func (m *Manager) Export(ctx context.Context, includeAll bool) (ExportDoc, error) {
	inv, err := m.Inspect(ctx)
	if err != nil {
		return ExportDoc{}, err
	}
	doc := ExportDoc{
		Format: ExportFormat, SchemaVersion: SchemaVersion,
		Backend: inv.Selected, ConfiguredMode: inv.ConfiguredMode,
		ExportedAt: m.opts.Now().UTC(), IncludeAll: includeAll,
		Rules: []ExportRule{}, Forwards: []ExportForward{},
		Settings: ExportSettings{}, Warnings: append([]string{}, inv.Warnings...),
	}
	if doc.ConfiguredMode == "" {
		doc.ConfiguredMode = ModeAuto
	}
	if doc.Backend == "" {
		doc.Backend = doc.ConfiguredMode
	}
	for _, rule := range inv.Rules {
		if !rule.Managed && !includeAll {
			continue
		}
		doc.Rules = append(doc.Rules, exportRule(rule))
	}
	for _, fwd := range inv.Forwards {
		if !fwd.Managed && !includeAll {
			continue
		}
		doc.Forwards = append(doc.Forwards, exportForward(fwd,
			hasForwardAccept(inv.Rules, fwd.Marker)))
	}
	doc.Settings.Ping = m.pingAllowed("/proc/sys/net/ipv4/icmp_echo_ignore_all")
	doc.Settings.PingIPv6 = m.pingAllowed("/proc/sys/net/ipv6/icmp_echo_ignore_all")
	return doc, nil
}

func exportMarker(marker string) string {
	if marker == "" || strings.HasPrefix(marker, "saopanel:") {
		return marker
	}
	return "saopanel:" + marker
}

func exportRule(rule Rule) ExportRule {
	source := rule.Source
	if rule.Direction == "out" && (source == "" || source == "any") {
		source = rule.Destination
	}
	return ExportRule{
		Marker: exportMarker(rule.Marker), Managed: rule.Managed, Backend: rule.Backend,
		Family: rule.Family, Table: rule.Table, Chain: rule.Chain,
		Direction: rule.Direction, Action: rule.Action, Protocol: rule.Protocol,
		Ports: rule.Ports, Source: source, Destination: rule.Destination,
		Comment: rule.Comment, Note: exportNote(rule), Ref: rule.Ref,
		GroupID: rule.GroupID, CreatedAt: rule.CreatedAt,
		UpdatedAt: rule.UpdatedAt, Status: rule.Status,
	}
}

// hasForwardAccept finds the companion FORWARD accept a DNAT group wrote. The
// importer uses it to restore forward_rule instead of dropping it.
func hasForwardAccept(rules []Rule, marker string) bool {
	if marker == "" {
		return false
	}
	for _, rule := range rules {
		if rule.Marker == marker && strings.EqualFold(rule.Chain, "FORWARD") &&
			rule.Action == "allow" {
			return true
		}
	}
	return false
}

func exportNote(rule Rule) string {
	marker := exportMarker(rule.Marker)
	if marker == "" {
		return strings.TrimSpace(rule.Comment)
	}
	tail := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(rule.Comment), marker))
	if tail != "" {
		return tail
	}
	return strings.TrimSpace(rule.Note)
}

func exportForward(fwd Forward, forwardRule bool) ExportForward {
	return ExportForward{
		Marker: exportMarker(fwd.Marker), Managed: fwd.Managed, Backend: fwd.Backend,
		Family: fwd.Family, Table: fwd.Table, Chain: fwd.Chain,
		Protocol: fwd.Protocol, PublicPort: fwd.PublicPort, Source: fwd.Source,
		DestinationIP: fwd.DestinationIP, DestinationPort: fwd.DestinationPort,
		Comment: fwd.Comment, Note: fwd.Note, Ref: fwd.Ref,
		ForwardRule: forwardRule, GroupID: fwd.GroupID,
		CreatedAt: fwd.CreatedAt, UpdatedAt: fwd.UpdatedAt,
	}
}

// pingAllowed maps the kernel's ignore flag to "echo replies allowed". A
// missing file is unknown, not false.
func (m *Manager) pingAllowed(path string) *bool {
	value := strings.TrimSpace(m.readFile(path))
	if value != "0" && value != "1" {
		return nil
	}
	allowed := value == "0"
	return &allowed
}
