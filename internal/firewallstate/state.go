// Package firewallstate is the panel-owned selection state for the host
// firewall. It is deliberately a pure data package: it validates the mode and
// the last-save record, but never runs a command and never writes a file. The
// privileged store lives in internal/agentcore, next to the other agent state.
//
// The mode only changes which backend the panel writes to. It never enables,
// disables, reloads or takes over a system firewall; a system takeover is a
// separate, higher-risk workflow.
package firewallstate

import (
	"strings"
	"time"
)

// SchemaVersion is the on-disk state version.
const SchemaVersion = 1

// Management modes. ip6tables is a write target of its own, not an alias for
// iptables: a host can manage only the IPv6 ruleset on purpose. firewalld and
// nftables are separate write targets too; selecting one changes only where
// the panel writes, never which firewall is enabled or taken over.
const (
	ModeAuto      = "auto"
	ModeUFW       = "ufw"
	ModeIPTables  = "iptables"
	ModeIP6tables = "ip6tables"
	ModeFirewalld = "firewalld"
	ModeNFTables  = "nftables"
)

var validModes = map[string]bool{
	ModeAuto: true, ModeUFW: true, ModeIPTables: true, ModeIP6tables: true,
	ModeFirewalld: true, ModeNFTables: true,
}

// ValidMode reports whether mode is one of the persisted selections.
func ValidMode(mode string) bool { return validModes[mode] }

// NormalizeMode lower-cases a mode and maps empty or unknown values to auto.
// It is for reading tolerant inputs (a missing state file); API writes must
// use ValidMode and reject anything else.
func NormalizeMode(mode string) string {
	mode = strings.ToLower(strings.TrimSpace(mode))
	if validModes[mode] {
		return mode
	}
	return ModeAuto
}

// SaveRecord is the last explicit or implicit persistence attempt. Saved=false
// means the rule is live but may vanish on reboot; it is never success.
type SaveRecord struct {
	Backend   string    `json:"backend"`
	Attempted bool      `json:"attempted"`
	Saved     bool      `json:"saved"`
	Tool      string    `json:"tool,omitempty"`
	Path      string    `json:"path,omitempty"`
	Detail    string    `json:"detail,omitempty"`
	At        time.Time `json:"at"`
}

// State is the persisted document. LastSave is a pointer so "never attempted"
// and "attempted and failed" stay distinguishable.
type State struct {
	SchemaVersion int         `json:"schema_version"`
	Mode          string      `json:"mode"`
	UpdatedAt     time.Time   `json:"updated_at"`
	LastSave      *SaveRecord `json:"last_save,omitempty"`
}

// Default returns the fail-safe state: auto mode, no save history.
func Default(now time.Time) State {
	return State{SchemaVersion: SchemaVersion, Mode: ModeAuto, UpdatedAt: now.UTC()}
}

// Normalize repairs a state read from disk without inventing history. An
// unknown schema or mode becomes the safe default; a save record survives only
// when it names a backend and a timestamp.
func Normalize(in State, now time.Time) State {
	out := Default(now)
	if in.SchemaVersion == SchemaVersion {
		out.SchemaVersion = SchemaVersion
	}
	if ValidMode(in.Mode) {
		out.Mode = strings.ToLower(strings.TrimSpace(in.Mode))
	}
	if !in.UpdatedAt.IsZero() {
		out.UpdatedAt = in.UpdatedAt.UTC()
	}
	if in.LastSave != nil && strings.TrimSpace(in.LastSave.Backend) != "" &&
		!in.LastSave.At.IsZero() {
		record := *in.LastSave
		record.At = record.At.UTC()
		out.LastSave = &record
	}
	return out
}
