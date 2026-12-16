// Package firewallinventory is the read-only firewall inventory for the host.
//
// It detects UFW, iptables/ip6tables, firewalld and nftables without changing
// any of them. Every command is fixed argv, runs through a Host adapter that
// rejects anything else, and no path in this package writes a file or changes a
// policy. The result is a versioned DTO the agent serves at
// GET /v1/firewall/inventory.
package firewallinventory

import "time"

// SchemaVersion is the inventory wire schema. Adding an optional field keeps
// it; removing or changing a field's meaning moves it.
const SchemaVersion = 1

// Mode values. The inventory never writes, so this is the selection mode the
// panel should use for a later management backend, not a runtime firewall mode.
const (
	ModeAuto  = "auto"
	ModeNone  = "none"
	ModeUFW   = "ufw"
	ModeIPT   = "iptables"
	ModeIP6T  = "ip6tables"
	ModeFWLD  = "firewalld"
	ModeNFT   = "nftables"
	ModeConfl = "conflict"
)

// Inventory is the whole read-only answer. Every collection is non-nil on the
// wire so a client can render an empty section instead of treating null as an
// unknown shape.
type Inventory struct {
	SchemaVersion  int          `json:"schema_version"`
	GeneratedAt    time.Time    `json:"generated_at"`
	Hostname       string       `json:"hostname,omitempty"`
	Available      bool         `json:"available"`
	Mode           string       `json:"mode"`
	Selected       string       `json:"selected_backend,omitempty"`
	Suggested      string       `json:"suggested_backend,omitempty"`
	ConfiguredMode string       `json:"configured_mode"`
	Conflict       bool         `json:"conflict"`
	Conflicts      []Conflict   `json:"conflicts"`
	Backends       []Backend    `json:"backends"`
	Defaults       []Default    `json:"defaults"`
	Rules          []Rule       `json:"rules"`
	Forwards       []Forward    `json:"forwards"`
	DockerPorts    []DockerPort `json:"docker_ports"`
	// Scan is the same local listener snapshot the status column is derived
	// from. It is present only on an inventory that asked for it; the scan
	// route reuses it instead of running ss twice.
	Scan     *PortScan `json:"scan,omitempty"`
	Warnings []string  `json:"warnings"`
}

// Backend is one detection result. Installed is only "the binary exists";
// Active means the backend has runtime rules or an active service, which is
// deliberately possible with neither binary nor service (a preloaded nft
// ruleset is the usual example).
type Backend struct {
	Name           string `json:"name"`
	Family         string `json:"family"`
	Installed      bool   `json:"installed"`
	Version        string `json:"version,omitempty"`
	Implementation string `json:"implementation,omitempty"`
	Service        string `json:"service,omitempty"`
	ServiceActive  bool   `json:"service_active"`
	ServiceEnabled bool   `json:"service_enabled"`
	Persistence    string `json:"persistence"`
	RuntimeRules   bool   `json:"runtime_rules"`
	Active         bool   `json:"active"`
	RuleCount      int    `json:"rule_count"`
	Reason         string `json:"reason,omitempty"`
}

// Default is one default-policy row: an iptables policy, an nft chain policy,
// a firewalld zone target or a UFW default direction.
type Default struct {
	Backend string `json:"backend"`
	Family  string `json:"family"`
	Table   string `json:"table"`
	Chain   string `json:"chain"`
	Policy  string `json:"policy"`
	Zone    string `json:"zone,omitempty"`
	Default bool   `json:"default_zone,omitempty"`
}

// Rule is one read-only rule. Ref is stable for the lifetime of the rule
// within its backend (a ufw number, an iptables line position or an nft
// handle); Managed means the rule carries a saopanel:<16 hex> marker.
type Rule struct {
	Ref          string `json:"ref"`
	Backend      string `json:"backend"`
	Family       string `json:"family"`
	Table        string `json:"table"`
	Chain        string `json:"chain"`
	Direction    string `json:"direction"`
	Action       string `json:"action"`
	Protocol     string `json:"protocol"`
	Ports        string `json:"ports,omitempty"`
	Source       string `json:"source,omitempty"`
	Destination  string `json:"destination,omitempty"`
	InInterface  string `json:"in_interface,omitempty"`
	OutInterface string `json:"out_interface,omitempty"`
	Comment      string `json:"comment,omitempty"`
	Marker       string `json:"marker,omitempty"`
	Managed      bool   `json:"managed"`
	Docker       bool   `json:"docker,omitempty"`
	Zone         string `json:"zone,omitempty"`
	DefaultZone  bool   `json:"default_zone,omitempty"`
	Raw          string `json:"raw,omitempty"`
	// Panel metadata, only for a managed marker. Unmanaged rules never get a
	// fabricated time or note.
	Note      string     `json:"note,omitempty"`
	GroupID   string     `json:"group_id,omitempty"`
	CreatedAt *time.Time `json:"created_at,omitempty"`
	UpdatedAt *time.Time `json:"updated_at,omitempty"`
	// Status is normal/unused/docker/unknown. A live scan wins; the value
	// survives a restart through the panel metadata file.
	Status   string     `json:"status,omitempty"`
	StatusAt *time.Time `json:"status_at,omitempty"`
}

// Forward is one read-only DNAT/forward row. This version never adds or
// removes one.
type Forward struct {
	Ref             string     `json:"ref"`
	Marker          string     `json:"marker,omitempty"`
	Backend         string     `json:"backend"`
	Family          string     `json:"family"`
	Table           string     `json:"table"`
	Chain           string     `json:"chain"`
	Protocol        string     `json:"protocol"`
	PublicPort      string     `json:"public_port,omitempty"`
	Source          string     `json:"source,omitempty"`
	DestinationIP   string     `json:"destination_ip,omitempty"`
	DestinationPort string     `json:"destination_port,omitempty"`
	Comment         string     `json:"comment,omitempty"`
	Managed         bool       `json:"managed"`
	Docker          bool       `json:"docker,omitempty"`
	Raw             string     `json:"raw,omitempty"`
	Note            string     `json:"note,omitempty"`
	GroupID         string     `json:"group_id,omitempty"`
	CreatedAt       *time.Time `json:"created_at,omitempty"`
	UpdatedAt       *time.Time `json:"updated_at,omitempty"`
}

// DockerPort is one published (or merely exposed) container port. Conflict is
// true when a host firewall rule names the same host port and protocol; that
// is a warning, never an automatic rule change.
type DockerPort struct {
	Container     string   `json:"container"`
	HostIP        string   `json:"host_ip,omitempty"`
	HostPort      string   `json:"host_port,omitempty"`
	ContainerPort string   `json:"container_port"`
	Protocol      string   `json:"protocol"`
	Published     bool     `json:"published"`
	Conflict      bool     `json:"conflict"`
	RuleRefs      []string `json:"rule_refs,omitempty"`
	Warnings      []string `json:"warnings,omitempty"`
}

// Conflict names one detected ambiguity. The current detector emits only
// multiple_active_backends; an empty Selected plus conflict=true is the
// deliberate "do not guess" answer.
type Conflict struct {
	Code     string   `json:"code"`
	Backends []string `json:"backends"`
	Message  string   `json:"message"`
}

// NewInventory returns an empty inventory with non-nil collections.
func NewInventory(now time.Time, hostname string) Inventory {
	return Inventory{
		SchemaVersion:  SchemaVersion,
		GeneratedAt:    now.UTC(),
		Hostname:       hostname,
		Mode:           ModeAuto,
		ConfiguredMode: ModeAuto,
		Conflicts:      []Conflict{},
		Backends:       []Backend{},
		Defaults:       []Default{},
		Rules:          []Rule{},
		Forwards:       []Forward{},
		DockerPorts:    []DockerPort{},
		Warnings:       []string{},
	}
}

// AddWarning appends one human-readable warning, capped to keep a broken host
// from growing the response without bound.
func (inv *Inventory) AddWarning(message string) {
	if message == "" || len(inv.Warnings) >= 32 {
		return
	}
	inv.Warnings = append(inv.Warnings, message)
}
