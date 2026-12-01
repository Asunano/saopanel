package protocol

import "time"

// SSH hardening codes cross the panel/agent link. They are protocol constants
// rather than module constants so both sides can name the same failure without
// importing each other.
const (
	CodeSSHUnavailable            = "ssh_hardening_unavailable"
	CodeSSHConfigInvalid          = "ssh_config_invalid"
	CodeSSHConfigMissing          = "ssh_config_missing"
	CodeSSHSshdMissing            = "ssh_sshd_missing"
	CodeSSHSystemdMissing         = "ssh_systemd_missing"
	CodeSSHUnitMissing            = "ssh_unit_missing"
	CodeSSHUserInvalid            = "ssh_user_invalid"
	CodeSSHPortInvalid            = "ssh_port_invalid"
	CodeSSHNoChanges              = "ssh_no_changes"
	CodeSSHIncludePortUnsupported = "ssh_include_port_unsupported"
	CodeSSHPublicKeyMissing       = "ssh_public_key_missing"
	CodeSSHPublicKeyInvalid       = "ssh_public_key_invalid"
	CodeSSHValidateFailed         = "ssh_validate_failed"
	CodeSSHReloadFailed           = "ssh_reload_failed"
	CodeSSHWriteFailed            = "ssh_write_failed"
	CodeSSHRollbackFailed         = "ssh_rollback_failed"
	CodeSSHBusy                   = "ssh_busy"
)

// SSHHardenRequest is the fixed request shape for sec.ssh.harden. It carries no
// shell, no path and no key material: the agent owns the config paths and only
// accepts the three hardening decisions plus the non-root account whose
// authorized_keys must already be usable.
type SSHHardenRequest struct {
	DryRun          bool   `json:"dry_run"`
	Port            int    `json:"port"`
	DisableRoot     bool   `json:"disable_root"`
	DisablePassword bool   `json:"disable_password"`
	AdminUser       string `json:"admin_user,omitempty"`
}

// SSHPublicKey is the public-key precondition result. Only the path, key count
// and validation reason leave the agent; authorized_keys content never does.
type SSHPublicKey struct {
	User   string `json:"user,omitempty"`
	Path   string `json:"path,omitempty"`
	Found  bool   `json:"found"`
	Valid  bool   `json:"valid"`
	Keys   int    `json:"keys"`
	Reason string `json:"reason,omitempty"`
}

// SSHHardenResult is the dry-run and apply answer. BackupFiles are paths for
// the operator to use from the host; no file contents are returned.
type SSHHardenResult struct {
	Available    bool         `json:"available"`
	Reason       string       `json:"reason,omitempty"`
	NodeID       string       `json:"node_id,omitempty"`
	DryRun       bool         `json:"dry_run"`
	Hostname     string       `json:"hostname"`
	ConfigPath   string       `json:"config_path"`
	ManagedPath  string       `json:"managed_path"`
	Unit         string       `json:"unit"`
	CurrentPorts []int        `json:"current_ports"`
	TargetPorts  []int        `json:"target_ports"`
	EscapePorts  []int        `json:"escape_ports"`
	EscapeUntil  time.Time    `json:"escape_until,omitempty"`
	PublicKey    SSHPublicKey `json:"public_key"`
	BackupDir    string       `json:"backup_dir,omitempty"`
	BackupFiles  []string     `json:"backup_files,omitempty"`
	Changed      bool         `json:"changed"`
	Reloaded     bool         `json:"reloaded"`
	RolledBack   bool         `json:"rolled_back"`
	Steps        []string     `json:"steps"`
	Warnings     []string     `json:"warnings,omitempty"`
}
