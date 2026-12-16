package firewallrules

// P13-3/P13-4 wire shapes: the firewall switch, ping, persistence status, the
// management-backend selection and import/export. Every request is a closed
// JSON object. None of them accepts argv, a chain, a shell or a file path.

import "time"

// Confirms are the typed phrases the approval gate requires before a
// high-impact operation spends its token. They are published in capabilities so
// the UI never guesses.
const (
	ConfirmEnable   = "ENABLE FIREWALL"
	ConfirmDisable  = "DISABLE FIREWALL"
	ConfirmImport   = "IMPORT FIREWALL RULES"
	ImportFormat    = "saopanel-firewall/v1"
	MaxImportGroups = 256
	MaxImportRules  = 1024
)

// ToggleRequest is POST /v1/firewall/{enable,disable}. Backend may be empty or
// auto to use the persisted management mode; anything else must be a supported
// backend. Confirm is the typed phrase checked before the token is spent.
type ToggleRequest struct {
	Backend    string `json:"backend"`
	Confirm    string `json:"confirm"`
	GuardPorts []int  `json:"guard_ports,omitempty"`
}

// Rollback is the honest outcome of an attempted inverse command.
type Rollback struct {
	Attempted bool   `json:"attempted"`
	OK        bool   `json:"ok"`
	Detail    string `json:"detail,omitempty"`
}

// ToggleResult answers enable/disable.
type ToggleResult struct {
	SchemaVersion int      `json:"schema_version"`
	Backend       string   `json:"backend"`
	Action        string   `json:"action"`
	WasEnabled    bool     `json:"was_enabled"`
	Enabled       bool     `json:"enabled"`
	Changed       bool     `json:"changed"`
	GuardPorts    []int    `json:"guard_ports"`
	Snapshot      string   `json:"snapshot,omitempty"`
	SnapshotPath  string   `json:"snapshot_path,omitempty"`
	Rollback      Rollback `json:"rollback"`
	Warnings      []string `json:"warnings"`
}

// PingRequest is POST /v1/firewall/ping. Enabled is a pointer so a missing
// field is a validation error rather than a silent "disable".
type PingRequest struct {
	Enabled *bool `json:"enabled"`
}

// PingFamily is one sysctl key's before/after value.
type PingFamily struct {
	Path    string `json:"path"`
	Before  string `json:"before"`
	After   string `json:"after"`
	Changed bool   `json:"changed"`
}

// SysctlPersist is the /etc/sysctl.d/99-saopanel.conf outcome.
type SysctlPersist struct {
	Attempted bool   `json:"attempted"`
	Saved     bool   `json:"saved"`
	Path      string `json:"path,omitempty"`
	Detail    string `json:"detail,omitempty"`
}

// PingResult answers the ping toggle.
type PingResult struct {
	SchemaVersion int           `json:"schema_version"`
	Enabled       bool          `json:"enabled"`
	IPv4          PingFamily    `json:"ipv4"`
	IPv6          *PingFamily   `json:"ipv6,omitempty"`
	Persist       SysctlPersist `json:"persist"`
	Warnings      []string      `json:"warnings"`
}

// BackendSwitchRequest is POST /v1/firewall/backend/switch. It changes only
// which backend the panel writes to; no host firewall is enabled or disabled.
type BackendSwitchRequest struct {
	Mode string `json:"mode"`
}

// BackendSwitchResult answers the selection change.
type BackendSwitchResult struct {
	SchemaVersion int      `json:"schema_version"`
	Previous      string   `json:"previous"`
	Mode          string   `json:"mode"`
	HostChanged   bool     `json:"host_changed"`
	Warnings      []string `json:"warnings"`
}

// PersistStatusResponse answers GET /v1/firewall/persist.
type PersistStatusResponse struct {
	SchemaVersion int              `json:"schema_version"`
	LastSave      *PersistStatus   `json:"last_save,omitempty"`
	Backends      []PersistBackend `json:"backends"`
	Warnings      []string         `json:"warnings"`
}

// PersistStatus is one recorded attempt.
type PersistStatus struct {
	Backend   string    `json:"backend"`
	Attempted bool      `json:"attempted"`
	Saved     bool      `json:"saved"`
	Tool      string    `json:"tool,omitempty"`
	Path      string    `json:"path,omitempty"`
	Detail    string    `json:"detail,omitempty"`
	At        time.Time `json:"at"`
}

// PersistBackend is the static save path a backend would use. Available=false
// means no tool is installed; this build never installs one.
type PersistBackend struct {
	Backend   string `json:"backend"`
	Installed bool   `json:"installed"`
	Available bool   `json:"available"`
	Tool      string `json:"tool,omitempty"`
	Path      string `json:"path,omitempty"`
	Detail    string `json:"detail,omitempty"`
}

// ImportRule is one exported managed rule row. The importer accepts both the
// expanded per-host row shape (one port, one source) and an already grouped row
// (multiple ports, multiple sources): rows that share a marker are regrouped
// before validation.
type ImportRule struct {
	Marker      string     `json:"marker"`
	Backend     string     `json:"backend"`
	Family      string     `json:"family"`
	Table       string     `json:"table,omitempty"`
	Chain       string     `json:"chain,omitempty"`
	Direction   string     `json:"direction"`
	Action      string     `json:"action"`
	Protocol    string     `json:"protocol"`
	Ports       string     `json:"ports,omitempty"`
	Source      string     `json:"source,omitempty"`
	Sources     []string   `json:"sources,omitempty"`
	Destination string     `json:"destination,omitempty"`
	Note        string     `json:"note,omitempty"`
	Comment     string     `json:"comment,omitempty"`
	Ref         string     `json:"ref,omitempty"`
	Managed     *bool      `json:"managed,omitempty"`
	GroupID     string     `json:"group_id,omitempty"`
	CreatedAt   *time.Time `json:"created_at,omitempty"`
	UpdatedAt   *time.Time `json:"updated_at,omitempty"`
}

// ImportForward is an exported forward row. This build reads and exports
// forwards but does not import them; preview names that as unsupported instead
// of silently dropping the row.
type ImportForward struct {
	Marker          string     `json:"marker,omitempty"`
	Backend         string     `json:"backend"`
	Family          string     `json:"family"`
	Protocol        string     `json:"protocol"`
	PublicPort      string     `json:"public_port,omitempty"`
	DestinationIP   string     `json:"destination_ip,omitempty"`
	DestinationPort string     `json:"destination_port,omitempty"`
	Comment         string     `json:"comment,omitempty"`
	Note            string     `json:"note,omitempty"`
	ForwardRule     *bool      `json:"forward_rule,omitempty"`
	Managed         *bool      `json:"managed,omitempty"`
	Ref             string     `json:"ref,omitempty"`
	GroupID         string     `json:"group_id,omitempty"`
	CreatedAt       *time.Time `json:"created_at,omitempty"`
	UpdatedAt       *time.Time `json:"updated_at,omitempty"`
}

// ImportSettings is the exported ping state. It is informational for import.
type ImportSettings struct {
	Ping     *bool `json:"ping,omitempty"`
	PingIPv6 *bool `json:"ping_ipv6,omitempty"`
}

// ImportRequest is POST /v1/firewall/import (apply) and .../import/preview.
type ImportRequest struct {
	Format           string          `json:"format"`
	Backend          string          `json:"backend,omitempty"`
	Confirm          string          `json:"confirm,omitempty"`
	IncludeUnmanaged bool            `json:"include_unmanaged,omitempty"`
	IncludeAll       bool            `json:"include_all,omitempty"`
	AdoptUnmanaged   bool            `json:"adopt_unmanaged,omitempty"`
	ConfiguredMode   string          `json:"configured_mode,omitempty"`
	ExportedAt       *time.Time      `json:"exported_at,omitempty"`
	Rules            []ImportRule    `json:"rules"`
	Forwards         []ImportForward `json:"forwards,omitempty"`
	Settings         *ImportSettings `json:"settings,omitempty"`
}

// ImportGroupPreview is one marker group's planned outcome.
type ImportGroupPreview struct {
	Marker    string   `json:"marker"`
	Backend   string   `json:"backend"`
	Family    string   `json:"family"`
	Direction string   `json:"direction"`
	Action    string   `json:"action"`
	Protocol  string   `json:"protocol"`
	Ports     string   `json:"ports"`
	Sources   []string `json:"sources"`
	Note      string   `json:"note,omitempty"`
	Count     int      `json:"count"`
	Outcome   string   `json:"outcome"`
	Reason    string   `json:"reason,omitempty"`
	// Kind is "rule" (default) or "forward"; a forward group carries the DNAT
	// destination instead of a source list.
	Kind            string     `json:"kind,omitempty"`
	GroupID         string     `json:"group_id,omitempty"`
	CreatedAt       *time.Time `json:"created_at,omitempty"`
	DestinationIP   string     `json:"destination_ip,omitempty"`
	DestinationPort string     `json:"destination_port,omitempty"`
}

// AdoptPreview is one unmanaged filter row and whether the importer can turn
// it into a managed panel rule. A non-empty Reason is the exact boundary.
type AdoptPreview struct {
	Ref       string `json:"ref,omitempty"`
	Backend   string `json:"backend"`
	Family    string `json:"family"`
	Direction string `json:"direction"`
	Action    string `json:"action"`
	Protocol  string `json:"protocol"`
	Ports     string `json:"ports,omitempty"`
	Source    string `json:"source,omitempty"`
	Adoptable bool   `json:"adoptable"`
	Reason    string `json:"reason,omitempty"`
}

// ImportSkip is one row the importer will not apply. It is read-only evidence,
// never a silent drop.
type ImportSkip struct {
	Marker  string `json:"marker,omitempty"`
	Backend string `json:"backend,omitempty"`
	Ref     string `json:"ref,omitempty"`
	Reason  string `json:"reason"`
}

// ImportSummary is the preview/apply count set.
type ImportSummary struct {
	Groups      int `json:"groups"`
	Create      int `json:"create"`
	SkipExists  int `json:"skip_exists"`
	Unmanaged   int `json:"unmanaged"`
	Unsupported int `json:"unsupported"`
	Invalid     int `json:"invalid"`
	Created     int `json:"created,omitempty"`
	Skipped     int `json:"skipped,omitempty"`
	Failed      int `json:"failed,omitempty"`
	Forwards    int `json:"forwards,omitempty"`
	ForwardsOut int `json:"forwards_out,omitempty"`
	Adopt       int `json:"adopt,omitempty"`
	Adopted     int `json:"adopted,omitempty"`
	Companion   int `json:"companion,omitempty"`
}

// ImportPreviewResult is the dry-run answer.
type ImportPreviewResult struct {
	SchemaVersion int                  `json:"schema_version"`
	Format        string               `json:"format"`
	Backend       string               `json:"backend,omitempty"`
	Valid         bool                 `json:"valid"`
	Groups        []ImportGroupPreview `json:"groups"`
	Skipped       []ImportSkip         `json:"skipped,omitempty"`
	Adoptions     []AdoptPreview       `json:"adoptions,omitempty"`
	Summary       ImportSummary        `json:"summary"`
	Warnings      []string             `json:"warnings"`
}

// ImportResult is the applied answer.
type ImportResult struct {
	SchemaVersion int                  `json:"schema_version"`
	Format        string               `json:"format"`
	Backend       string               `json:"backend,omitempty"`
	Groups        []ImportGroupPreview `json:"groups"`
	Skipped       []ImportSkip         `json:"skipped,omitempty"`
	Summary       ImportSummary        `json:"summary"`
	Persist       PersistResult        `json:"persist"`
	Warnings      []string             `json:"warnings"`
}
