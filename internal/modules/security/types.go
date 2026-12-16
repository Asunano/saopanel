package security

import "time"

// Severity is the four-level vocabulary the page and the baseline share.
const (
	SeverityHigh   = "high"
	SeverityMedium = "medium"
	SeverityLow    = "low"
	SeverityInfo   = "info"
)

// Overall values for the baseline and each section.
const (
	OverallOK        = "ok"
	OverallAttention = "attention"
	OverallRisk      = "risk"
	OverallUnknown   = "unknown"
)

// Finding is one actionable observation. Code is stable; title/detail are for
// humans. A finding never implies an automatic repair.
type Finding struct {
	Code     string `json:"code"`
	Title    string `json:"title"`
	Detail   string `json:"detail"`
	Severity string `json:"severity"`
	Source   string `json:"source"`
}

// PortListener is one socket bound on this host.
type PortListener struct {
	Protocol     string `json:"protocol"`
	Family       string `json:"family"`
	Address      string `json:"address"`
	Port         int    `json:"port"`
	State        string `json:"state"`
	PID          int    `json:"pid,omitempty"`
	Process      string `json:"process,omitempty"`
	ProcessKnown bool   `json:"process_known"`
	Inode        uint64 `json:"inode,omitempty"`
}

// PortsResult is the sec.ports answer.
type PortsResult struct {
	Available bool           `json:"available"`
	Reason    string         `json:"reason,omitempty"`
	Listeners []PortListener `json:"listeners"`
	Count     int            `json:"count"`
	ScannedAt string         `json:"scanned_at"`
}

// SSHCheck is one audited directive, including its effective source file.
type SSHCheck struct {
	Key      string `json:"key"`
	Value    string `json:"value"`
	Source   string `json:"source"`
	Expected string `json:"expected"`
	Status   string `json:"status"` // pass|warning|fail|info
	Severity string `json:"severity"`
	Message  string `json:"message"`
}

// SSHSettings is the effective global configuration after Includes and the
// first-value-wins rule have been applied.
type SSHSettings struct {
	Ports                  []int    `json:"ports"`
	PermitRootLogin        string   `json:"permit_root_login"`
	PasswordAuthentication string   `json:"password_authentication"`
	PubkeyAuthentication   string   `json:"pubkey_authentication"`
	AllowUsers             []string `json:"allow_users"`
	Includes               []string `json:"includes"`
	MatchBlocks            int      `json:"match_blocks"`
}

// SSHAudit is the sec.ssh.audit answer.
type SSHAudit struct {
	Available  bool        `json:"available"`
	Reason     string      `json:"reason,omitempty"`
	ConfigPath string      `json:"config_path"`
	Files      []string    `json:"files"`
	Settings   SSHSettings `json:"settings"`
	Checks     []SSHCheck  `json:"checks"`
	Overall    string      `json:"overall"`
}

// FirewallBackend is one detected firewall implementation.
type FirewallBackend struct {
	Name      string `json:"name"`
	Installed bool   `json:"installed"`
	Enabled   bool   `json:"enabled"`
	Active    string `json:"active"` // active|inactive|unknown
	Binary    string `json:"binary,omitempty"`
	Detail    string `json:"detail,omitempty"`
}

// FirewallStatus is the sec.firewall.status answer. It is read from files only:
// this milestone does not run ufw, firewall-cmd, nft or iptables.
type FirewallStatus struct {
	Available     bool              `json:"available"`
	Reason        string            `json:"reason,omitempty"`
	Backends      []FirewallBackend `json:"backends"`
	ActiveBackend string            `json:"active_backend,omitempty"`
	Protection    string            `json:"protection"` // active|inactive|unknown
}

// CertificateInfo is the certificate wire shape. The panel no longer stores
// these rows (P7-5); the node API owns the certificate catalog and this section
// reports unavailable until a BFF call fills it.
type CertificateInfo struct {
	SiteID   string `json:"site_id"`
	Domain   string `json:"domain"`
	Status   string `json:"status"`
	NotAfter string `json:"not_after,omitempty"`
	DaysLeft int    `json:"days_left"`
	Severity string `json:"severity"`
}

// CertificatesStatus is the certificate half of the baseline.
type CertificatesStatus struct {
	Available bool              `json:"available"`
	Reason    string            `json:"reason,omitempty"`
	Items     []CertificateInfo `json:"items"`
	Expired   int               `json:"expired"`
	Expiring  int               `json:"expiring"`
}

// DiskStatus is the data-directory water level.
type DiskStatus struct {
	Available bool    `json:"available"`
	Reason    string  `json:"reason,omitempty"`
	Path      string  `json:"path,omitempty"`
	Total     uint64  `json:"total_bytes"`
	Used      uint64  `json:"used_bytes"`
	Free      uint64  `json:"free_bytes"`
	UsedPct   float64 `json:"used_pct"`
	Severity  string  `json:"severity"`
}

// PanelStatus is how the panel itself listens.
type PanelStatus struct {
	Listen   string `json:"listen"`
	Address  string `json:"address"`
	Port     int    `json:"port"`
	Exposure string `json:"exposure"` // loopback|public|specific|unknown
}

// TwoFactorStatus is a forward-compatible read of the auth schema. This
// milestone does not implement 2FA; it only reports whether the database
// already carries a recognised switch.
type TwoFactorStatus struct {
	Available bool   `json:"available"`
	State     string `json:"state"` // enabled|disabled|not_enabled|unknown
	Enabled   bool   `json:"enabled"`
	UsersOn   int    `json:"users_enabled"`
	Reason    string `json:"reason,omitempty"`
}

// LoginRecord is one authenticated session row, ordered newest first. It
// deliberately carries no token and no hash.
type LoginRecord struct {
	SessionID  string    `json:"session_id"`
	Username   string    `json:"username"`
	IP         string    `json:"ip,omitempty"`
	UserAgent  string    `json:"user_agent,omitempty"`
	CreatedAt  time.Time `json:"created_at"`
	LastSeen   time.Time `json:"last_seen"`
	Restricted bool      `json:"restricted"`
}

// LoginList is the sec.logins answer.
type LoginList struct {
	Entries []LoginRecord `json:"entries"`
	Count   int           `json:"count"`
}

// Baseline is the sec.baseline answer: the whole read-only picture in one
// object so the page paints consistently from one snapshot.
type Baseline struct {
	GeneratedAt  string             `json:"generated_at"`
	Overall      string             `json:"overall"`
	Findings     []Finding          `json:"findings"`
	Panel        PanelStatus        `json:"panel"`
	SSH          SSHAudit           `json:"ssh"`
	Ports        PortsResult        `json:"ports"`
	Firewall     FirewallStatus     `json:"firewall"`
	Certificates CertificatesStatus `json:"certificates"`
	Disk         DiskStatus         `json:"disk"`
	TwoFactor    TwoFactorStatus    `json:"two_factor"`
}
