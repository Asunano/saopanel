package config

import "time"

// Security is the entrance gate plus the panel-wide source and proxy policy.
// The flat M0-6b keys exist only so an upgrade parses; every read goes through
// Entrance and every write goes to security.entrance.*.
type Security struct {
	Entrance Entrance `yaml:"entrance"`
	ACME     ACME     `yaml:"acme"`
	// AllowedIPs is the panel-wide source allowlist. An empty list is the
	// default and does not restrict access; loopback is always allowed so a
	// portal mistake cannot delete the rescue path. Entries are IPs or CIDRs.
	AllowedIPs []string `yaml:"allowed_ips"`
	// TrustedProxies is the reverse-proxy chain trusted for X-Forwarded-For.
	// Absent means loopback only. An explicit empty list disables proxy-header
	// handling.
	TrustedProxies []string `yaml:"trusted_proxies"`
	// RequireTFAOnPublic refuses full sessions on a non-loopback listener
	// until the administrator has enabled TOTP. It is a pointer so "absent"
	// keeps the secure default: true.
	RequireTFAOnPublic *bool `yaml:"require_2fa_on_public"`
	// LoginLockMinutes is how long five failed logins lock one source IP.
	// Zero means the documented default (5 minutes).
	LoginLockMinutes int    `yaml:"login_lock_minutes"`
	Enabled          *bool  `yaml:"enabled"`
	GateTTL          string `yaml:"gate_ttl"`
	PathEpoch        int    `yaml:"path_epoch"`
}

// RequireTFAOnPublic reports the effective public-bind policy. 2FA is
// optional by default: TOTP stays available per user, but a public bind no
// longer blocks a password session until it is enabled. Operators can opt back
// in with security.require_2fa_on_public: true (or the env override).
func (c Config) RequireTFAOnPublic() bool {
	return c.Security.RequireTFAOnPublic != nil && *c.Security.RequireTFAOnPublic
}

// LoginLockDuration returns the effective lockout for auth.NewLimiter. The
// config validator rejects values outside 1–60; zero keeps the default.
func (c Config) LoginLockDuration() time.Duration {
	minutes := c.Security.LoginLockMinutes
	if minutes <= 0 {
		minutes = 5
	}
	return time.Duration(minutes) * time.Minute
}
