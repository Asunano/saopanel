// Package firewallrules is the privileged P13-2 write surface for the host
// firewall. It adds and deletes only rules carrying a saopanel:<16 hex> marker
// through fixed argv; it never runs a shell, never flushes a table, never
// deletes a chain, never changes a default policy and never touches the Docker
// chains. UFW and iptables use a comment marker; firewalld uses a dedicated
// policy name because rich rules have no comment field; nftables uses its own
// inet saopanel table and a per-rule comment.
//
// One accepted add request becomes a group of host rules that share one
// marker. Delete removes every rule of that marker, so a partially expanded
// group cannot survive as an unmanageable orphan. A note is appended to the
// marker comment as "saopanel:<id> <note>"; the backend remains the only
// source of truth in this slice (there is no panel database yet).
package firewallrules

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"sync"
	"time"

	"saopanel/internal/firewallinventory"
	"saopanel/internal/firewallstate"
)

const (
	// SchemaVersion is the DTO version of every result.
	SchemaVersion = 1
	// MaxExpansion caps one request after ports, sources and families expand.
	MaxExpansion = 128
	// MaxNoteRunes bounds the human note kept in the backend comment.
	MaxNoteRunes = 200
	// MarkerPrefix is the one managed-rule marker the panel owns.
	MarkerPrefix = "saopanel:"
)

// Stable failure codes. The agent maps them onto HTTP statuses; the panel must
// not guess from the message.
const (
	CodeUnavailable   = "firewall_unavailable"
	CodeArgsInvalid   = "firewall_args_invalid"
	CodeUnsupported   = "firewall_backend_unsupported"
	CodeExists        = "firewall_rule_exists"
	CodeNotFound      = "firewall_rule_not_found"
	CodeApplyFailed   = "firewall_apply_failed"
	CodeInspectFailed = "firewall_inspect_failed"
	CodePersistFailed = "firewall_persist_failed"
	CodeGuardFailed   = "firewall_guard_failed"
	CodeImportInvalid = "firewall_import_invalid"
	CodeStateFailed   = "firewall_state_failed"
)

// Error is a coded failure; the agent forwards Code as the API code.
type Error struct {
	CodeName string
	Msg      string
}

func (e *Error) Error() string { return e.Msg }
func (e *Error) Code() string  { return e.CodeName }

func coded(code, msg string) error { return &Error{CodeName: code, Msg: msg} }
func codedf(code, format string, args ...any) error {
	return &Error{CodeName: code, Msg: fmt.Sprintf(format, args...)}
}

// ExecResult is one fixed-argv process run. A non-zero ExitCode is a result,
// not a transport error.
type ExecResult struct {
	Stdout   string
	Stderr   string
	ExitCode int
}

// Host is the agent's privileged adapter. Every exec and every file write
// lives in internal/agentcore; this package only names fixed argv and fixed
// persistence files.
type Host interface {
	LookPath(name string) (string, error)
	Run(ctx context.Context, argv []string) (ExecResult, error)
	ReadFile(path string) ([]byte, error)
	// WritePersistence writes a fixed rules file and returns the path used.
	// name is "rules.v4" or "rules.v6"; the host owns the path and mode.
	WritePersistence(name string, data []byte) (string, error)
	// WriteSysctlFile replaces the one fixed /etc/sysctl.d drop-in and returns
	// the path used. It cannot write any other path.
	WriteSysctlFile(data []byte) (string, error)
	// WriteNFTPersistence writes the one fixed nftables fragment. It never
	// writes /etc/nftables.conf and returns the path used.
	WriteNFTPersistence(data []byte) (string, error)
}

// Options configures a Manager. Tests inject a fake host.
type Options struct {
	Host     Host
	Now      func() time.Time
	Hostname string
	// Mode returns the persisted management mode (auto|ufw|iptables|ip6tables).
	// Nil means auto, which never resolves a write target on its own.
	Mode func() string
	// SetMode persists a new selection. Nil makes the switch route 503.
	SetMode func(mode string) (string, error)
	// RecordPersist stores the last save attempt. Nil keeps no history.
	RecordPersist func(record firewallstate.SaveRecord) error
	// SaveSnapshot stores an operator-readable snapshot. Nil skips the file
	// but the snapshot text is still returned to the caller.
	SaveSnapshot func(kind string, data []byte) (string, error)
	// LastSave returns the last recorded persistence attempt.
	LastSave func() *firewallstate.SaveRecord
	// RecordRuleMeta stores the panel-owned metadata (note, created/updated
	// time, group, status) after a successful host write. Nil keeps no panel
	// metadata; a failure is a warning, never a rolled-back host change.
	RecordRuleMeta func(firewallstate.RuleMeta) error
	// DeleteRuleMeta drops that metadata after a successful host delete. Nil
	// keeps no panel metadata.
	DeleteRuleMeta func(marker string) error
	// Inspect reads the host firewall inventory. Nil makes preview and apply
	// answer firewall_unavailable; a takeover never infers its own target from
	// a missing inspection.
	Inspect func(context.Context) (firewallinventory.Inventory, error)
}

// Manager serialises every host mutation. The firewall is one global resource;
// two overlapping writes make a partial rollback impossible to reason about.
type Manager struct {
	opts Options
	mu   sync.Mutex
}

// New builds a manager. It touches no host state until a method is called.
func New(o Options) *Manager {
	if o.Now == nil {
		o.Now = time.Now
	}
	return &Manager{opts: o}
}

func (m *Manager) now() time.Time { return m.opts.Now().UTC() }

// AddRuleRequest is the closed shape of POST /v1/firewall/rules.
type AddRuleRequest struct {
	Backend   string   `json:"backend"`
	Family    string   `json:"family"`
	Direction string   `json:"direction"`
	Action    string   `json:"action"`
	Protocol  string   `json:"protocol"`
	Ports     string   `json:"ports"`
	Sources   []string `json:"sources"`
	Note      string   `json:"note"`
}

// AddForwardRequest is the closed shape of POST /v1/firewall/forwards.
type AddForwardRequest struct {
	Backend         string `json:"backend"`
	Family          string `json:"family"`
	Protocol        string `json:"protocol"`
	PublicPort      int    `json:"public_port"`
	DestinationIP   string `json:"destination_ip"`
	DestinationPort int    `json:"destination_port"`
	ForwardRule     bool   `json:"forward_rule"`
	Note            string `json:"note"`
}

// PersistRequest is the closed shape of POST /v1/firewall/persist.
type PersistRequest struct {
	Backend string `json:"backend"`
}

// RuleTarget is one expanded host rule.
type RuleTarget struct {
	Family    string `json:"family"`
	Direction string `json:"direction"`
	Action    string `json:"action"`
	Protocol  string `json:"protocol"`
	Port      string `json:"port,omitempty"`
	Source    string `json:"source"`
	Chain     string `json:"chain"`
}

// PersistResult is the honest persistence outcome. Saved=false means the rule
// is live but may vanish on reboot; it is never rendered as success.
type PersistResult struct {
	Attempted bool   `json:"attempted"`
	Saved     bool   `json:"saved"`
	Tool      string `json:"tool,omitempty"`
	Path      string `json:"path,omitempty"`
	Detail    string `json:"detail,omitempty"`
}

// AddRuleResult answers the add call for the whole expanded group.
type AddRuleResult struct {
	SchemaVersion int           `json:"schema_version"`
	ID            string        `json:"id"`
	Marker        string        `json:"marker"`
	Backend       string        `json:"backend"`
	Family        string        `json:"family"`
	Direction     string        `json:"direction"`
	Action        string        `json:"action"`
	Protocol      string        `json:"protocol"`
	Ports         string        `json:"ports"`
	Sources       []string      `json:"sources"`
	Note          string        `json:"note"`
	Count         int           `json:"count"`
	Rules         []RuleTarget  `json:"rules"`
	Native        string        `json:"native,omitempty"`
	Persist       PersistResult `json:"persist"`
	Warnings      []string      `json:"warnings"`
}

// DeleteResult answers both delete calls.
type DeleteResult struct {
	SchemaVersion int           `json:"schema_version"`
	ID            string        `json:"id"`
	Marker        string        `json:"marker"`
	Backend       string        `json:"backend"`
	Backends      []string      `json:"backends"`
	Deleted       int           `json:"deleted"`
	Persist       PersistResult `json:"persist"`
	Warnings      []string      `json:"warnings"`
}

// AddForwardResult answers the DNAT add call.
type AddForwardResult struct {
	SchemaVersion   int           `json:"schema_version"`
	ID              string        `json:"id"`
	Marker          string        `json:"marker"`
	Backend         string        `json:"backend"`
	Family          string        `json:"family"`
	Protocol        string        `json:"protocol"`
	PublicPort      int           `json:"public_port"`
	DestinationIP   string        `json:"destination_ip"`
	DestinationPort int           `json:"destination_port"`
	ForwardRule     bool          `json:"forward_rule"`
	IPForward       bool          `json:"ip_forward"`
	Count           int           `json:"count"`
	Rules           []RuleTarget  `json:"rules"`
	Native          string        `json:"native,omitempty"`
	Persist         PersistResult `json:"persist"`
	Warnings        []string      `json:"warnings"`
}

// PersistResponse answers the explicit save call.
type PersistResponse struct {
	SchemaVersion int           `json:"schema_version"`
	Backend       string        `json:"backend"`
	Persist       PersistResult `json:"persist"`
	Warnings      []string      `json:"warnings"`
}

// Capabilities is the static, read-only write signal of this build. A P13-1
// agent answers 404 on it, which is how the panel hides write buttons.
type Capabilities struct {
	SchemaVersion     int               `json:"schema_version"`
	Reads             map[string]bool   `json:"reads"`
	Writes            map[string]bool   `json:"writes"`
	Backends          []string          `json:"backends"`
	Families          []string          `json:"families"`
	Directions        []string          `json:"directions"`
	Actions           []string          `json:"actions"`
	Protocols         []string          `json:"protocols"`
	Modes             []string          `json:"management_modes"`
	ConfiguredMode    string            `json:"configured_mode"`
	ManagementBackend string            `json:"management_backend,omitempty"`
	Confirms          map[string]string `json:"confirms"`
	TakeoverTargets   []string          `json:"takeover_targets"`
	MaxExpansion      int               `json:"max_expansion"`
	MaxImportGroups   int               `json:"max_import_groups"`
	MaxImportRules    int               `json:"max_import_rules"`
}

// BuildCapabilities returns the static signal for an auto selection.
func BuildCapabilities() Capabilities {
	return BuildCapabilitiesFor(firewallstate.ModeAuto)
}

// BuildCapabilitiesFor returns the signal with the persisted selection. The
// write map names only routes that exist in this build; every listed backend
// has a real writer.
func BuildCapabilitiesFor(mode string) Capabilities {
	mode = firewallstate.NormalizeMode(mode)
	management := ""
	if mode != firewallstate.ModeAuto {
		management = mode
	}
	return Capabilities{
		SchemaVersion: SchemaVersion,
		Reads: map[string]bool{
			"inventory": true, "capabilities": true, "persist.status": true,
			"export": true, "scan": true, "sync": true, "import.preview": true,
			"takeover.preview": true,
		},
		Writes: map[string]bool{
			"rules": true, "forwards": true, "persist": true,
			"enable": true, "disable": true, "ping": true,
			"import": true, "backend.switch": true, "takeover": true,
		},
		Backends:          []string{"ufw", "iptables", "ip6tables", "firewalld", "nftables"},
		Families:          []string{"ipv4", "ipv6", "both"},
		Directions:        []string{"in", "out"},
		Actions:           []string{"allow", "deny"},
		Protocols:         []string{"tcp", "udp", "icmp", "all"},
		Modes:             []string{"auto", "ufw", "iptables", "ip6tables", "firewalld", "nftables"},
		ConfiguredMode:    mode,
		ManagementBackend: management,
		Confirms: map[string]string{
			"enable": ConfirmEnable, "disable": ConfirmDisable, "import": ConfirmImport,
			"takeover": "TAKE OVER <target>",
		},
		TakeoverTargets: TakeoverTargets(),
		MaxExpansion:    MaxExpansion,
		MaxImportGroups: MaxImportGroups,
		MaxImportRules:  MaxImportRules,
	}
}

// NewID returns one 16 lowercase hex id.
func NewID() (string, error) {
	var buf [8]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf[:]), nil
}
