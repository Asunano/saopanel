// Package config loads the panel/agent configuration file.
//
// The file is YAML (gopkg.in/yaml.v3, allowed for configuration only — never
// for manifests or stored data). Unknown keys are rejected through
// KnownFields so a typo fails at startup instead of silently doing nothing.
//
// Precedence: defaults < flags < config file < environment, i.e. -config is
// authoritative when it sets a key that -data/-listen also set, and the
// SAOPANEL_* variables (06 §2) win over both. The container image bakes the
// file in and lets compose adjust it without rewriting it.
package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Config is the resolved configuration. Empty fields mean "not set here", so
// the caller keeps whatever the flag or default provided.
type Config struct {
	Path     string `yaml:"-"`
	DataDir  string `yaml:"data_dir"`
	Listen   string `yaml:"listen"`
	LogLevel string `yaml:"log_level"`
	// MemoryProfile is standard or tiny; empty means standard.
	MemoryProfile string `yaml:"memory_profile"`
	// Token is the node token, read by the agent. The panel ignores it (it
	// owns <data_dir>/agent.token instead).
	Token string `yaml:"token"`
	// Server is the panel's /agent endpoint, used by the agent only. The agent
	// gets its own file (/etc/saopanel/agent.yaml) because data_dir differs: the
	// panel owns the database, the agent only needs a place for its node id.
	Server string `yaml:"server"`
	// Panel is this panel's stable identity. Its id is the writer-lease holder
	// (P8-4): a node has at most one writing panel, and this value, never a
	// node id, names the holder. An empty id resolves to the hostname.
	Panel Panel `yaml:"panel"`
	// Nodes carries the panel's client identity for a node whose data plane is
	// mTLS (P8-5). Routing itself stays in the node row.
	Nodes Nodes `yaml:"nodes"`
	// Agent is the agent's own listener (P1: loopback, read-only HTTP).
	Agent Agent `yaml:"agent"`
	// DisabledModules hides modules from the menu and from invoke. Names must
	// exist: a typo fails startup instead of silently keeping a module on.
	DisabledModules []string `yaml:"disabled_modules"`
	// AI is the optional layer (00 §3.1). enabled=false must leave a panel
	// where every other feature still works, so the switch is folded into the
	// module set at startup instead of being checked at scattered call sites.
	AI AI `yaml:"ai"`
	// HTTP carries the install-time port. It lives here rather than in a flag
	// because a reinstall must reuse it: a new random port on every upgrade
	// would look like the panel moved (06 §3.2.1).
	HTTP HTTP `yaml:"http"`
	// PanelTLS is the optional second listener. It never replaces the HTTP
	// entrance: HTTP stays up as the rescue path if the certificate or the
	// port is broken.
	PanelTLS PanelTLS `yaml:"panel_tls"`
	// Security holds the entrance gate (06 §3.2.1).
	Security Security `yaml:"security"`
	// Site is the nginx surface shared by the panel and the agent. The panel
	// uses the deployment ports and certificate paths; the agent uses the
	// binary and the directories it writes.
	Site Site `yaml:"site"`
	// Docker is the host container-management surface. It is off by default:
	// the Docker socket is effectively root, so enabling it is an explicit
	// deployment decision, not a side effect of installing the panel.
	Docker Docker `yaml:"docker"`
	// LogLifecycle is the in-process rotation policy for the panel's own and
	// site log directories. Empty values keep the documented defaults, so an
	// existing panel.yaml keeps working unchanged.
	LogLifecycle LogLifecycle `yaml:"log_lifecycle"`
	// SelfBackup is the panel's own SQLite backup schedule. It runs in the
	// control plane, not in the agent: VACUUM INTO only needs the open handle.
	SelfBackup SelfBackup `yaml:"self_backup"`
	// Backup is the optional remote copy target. Local-only backups remain the
	// default; enabling this block is what turns on uploads and retention.
	Backup Backup `yaml:"backup"`
	// Update is the signed release-feed policy (06 §5.1). The panel only
	// checks; it never downloads or installs automatically.
	Update Update `yaml:"update"`
	Mirror Mirror `yaml:"mirror"`
}

// HTTP is the persisted listen surface.
type HTTP struct {
	Port int `yaml:"port"`
	// Path is the M0-6b location of the entrance. It is read-only here: the
	// loader moves it to security.entrance.path, and the next write drops it.
	Path string `yaml:"path"`
}

// ACME is the certificate authority configuration. Email is required before
// any certificate is issued; an empty email refuses the operation instead of
// registering an account with a placeholder address. Directory defaults to
// Let's Encrypt production and is overridden for staging or Pebble.
type ACME struct {
	Email     string `yaml:"email"`
	Directory string `yaml:"directory"`
}

// Entrance is the documented shape (06 §3.2.1 后台设置项). Enabled is a
// pointer so "absent" and "explicitly false" are distinguishable: default on.
type Entrance struct {
	Enabled   *bool  `yaml:"enabled"`
	Path      string `yaml:"path"`
	GateTTL   string `yaml:"gate_ttl"`
	PathEpoch int    `yaml:"path_epoch"`
}

// AI is the assistant's own switch (08 §6 ⑥). A pointer so "absent" and
// "explicitly false" stay distinguishable: the default is on, and only an
// operator who writes `ai: {enabled: false}` turns the module off.
type AI struct {
	Enabled *bool  `yaml:"enabled"`
	Exec    AIExec `yaml:"exec"`
}

// AIExec configures controlled command execution. Allow lists the absolute
// binary paths cmd.run may execute; an empty list leaves cmd.run unpublished.
type AIExec struct {
	Allow []string `yaml:"allow"`
}

// AIEnabled reports the effective switch.
func (c Config) AIEnabled() bool { return c.AI.Enabled == nil || *c.AI.Enabled }

// TinyMemoryProfile reports whether the low-memory profile is selected.
func (c Config) TinyMemoryProfile() bool {
	return strings.EqualFold(strings.TrimSpace(c.MemoryProfile), "tiny")
}

// DisabledModuleList is the deployment-level off set: `disabled_modules` plus
// every module a dedicated key switches off (today only ai). It is a copy, so
// a caller cannot append to the config it was handed.
func (c Config) DisabledModuleList() []string {
	out := make([]string, 0, len(c.DisabledModules)+1)
	out = append(out, c.DisabledModules...)
	if !c.AIEnabled() {
		out = append(out, "ai")
	}
	return out
}

// Load reads path. A missing file is not an error: the panel must start on a
// fresh machine with flags only.
func Load(path string) (Config, error) {
	cfg, err := loadFile(path)
	if err != nil {
		return cfg, err
	}
	cfg.applyEnv(os.LookupEnv)
	if err := cfg.ResolvePanelID(); err != nil {
		return cfg, err
	}
	if err := cfg.validate(); err != nil {
		return cfg, err
	}
	return cfg, nil
}

// applyEnv overlays SAOPANEL_ROOT / SAOPANEL_LISTEN / SAOPANEL_LOG_LEVEL.
// SAOPANEL_DATA is the pre-single-root name for the same value and stays as an
// alias; SAOPANEL_ROOT is applied last, so a deployment that sets both gets the
// documented name.
// An empty value counts as unset: an exported-but-blank variable must not blank
// the listen address and make the panel unreachable.
func (c *Config) applyEnv(lookup func(string) (string, bool)) {
	override := func(key string, dst *string) {
		if v, ok := lookup(key); ok {
			if v = strings.TrimSpace(v); v != "" {
				*dst = v
			}
		}
	}
	override("SAOPANEL_DATA", &c.DataDir)
	override("SAOPANEL_ROOT", &c.DataDir)
	override("SAOPANEL_LISTEN", &c.Listen)
	override("SAOPANEL_LOG_LEVEL", &c.LogLevel)
	override(PanelIDEnv, &c.Panel.ID)
	override("SAOPANEL_PANEL_TLS_LISTEN", &c.PanelTLS.Listen)
	override("SAOPANEL_PANEL_TLS_CERT_FILE", &c.PanelTLS.CertFile)
	override("SAOPANEL_PANEL_TLS_KEY_FILE", &c.PanelTLS.KeyFile)
	override("SAOPANEL_NODE_MTLS_CERT_FILE", &c.Nodes.MTLS.CertFile)
	override("SAOPANEL_NODE_MTLS_KEY_FILE", &c.Nodes.MTLS.KeyFile)
	override("SAOPANEL_NODE_MTLS_CA_FILE", &c.Nodes.MTLS.CAFile)
	override("SAOPANEL_ACME_DIRECTORY", &c.Security.ACME.Directory)
	override("SAOPANEL_ACME_EMAIL", &c.Security.ACME.Email)
	override("SAOPANEL_SITE_CERT_DIR", &c.Site.CertDir)
	override("SAOPANEL_SITE_ACME_ROOT", &c.Site.AcmeRoot)
	override("SAOPANEL_DOCKER_SOCKET", &c.Docker.Socket)
	overrideBool(lookup, "SAOPANEL_DOCKER_ENABLED", &c.Docker.Enabled)
	overrideBool(lookup, "SAOPANEL_DOCKER_ALLOW_ALL", &c.Docker.AllowAllContainers)
	c.applyMaintenanceEnv(lookup)
	c.applyBackupEnv(lookup)
	c.applyUpdateEnv(lookup)
	overrideInt(lookup, "SAOPANEL_SITE_HTTP_PORT", &c.Site.HTTPPort)
	overrideInt(lookup, "SAOPANEL_SITE_TLS_PORT", &c.Site.TLSPort)
	overrideBool(lookup, "SAOPANEL_PANEL_TLS_ENABLED", &c.PanelTLS.Enabled)
	overrideBoolPtr(lookup, "SAOPANEL_PANEL_TLS_SELF_SIGNED", &c.PanelTLS.SelfSigned)
	// The container has no install.sh, so the entrance is configured from the
	// environment there. SAOPANEL_ENTRANCE_PATH is the documented name
	// (06 §3.2.1); SAOPANEL_ENTRANCE=off is the reverse-proxy equivalent of
	// install.sh --no-secret.
	override("SAOPANEL_ENTRANCE_PATH", &c.Security.Entrance.Path)
	override("SAOPANEL_ENTRANCE_TTL", &c.Security.Entrance.GateTTL)
	if v, ok := lookup("SAOPANEL_ENTRANCE"); ok {
		switch strings.ToLower(strings.TrimSpace(v)) {
		case "off", "false", "0", "no":
			off := false
			c.Security.Entrance.Enabled = &off
		case "on", "true", "1", "yes":
			on := true
			c.Security.Entrance.Enabled = &on
		}
	}
	if v, ok := lookup("SAOPANEL_REQUIRE_2FA_ON_PUBLIC"); ok {
		switch strings.ToLower(strings.TrimSpace(v)) {
		case "off", "false", "0", "no":
			off := false
			c.Security.RequireTFAOnPublic = &off
		case "on", "true", "1", "yes":
			on := true
			c.Security.RequireTFAOnPublic = &on
		}
	}
}

func (c *Config) validate() error {
	mp, err := normalizeMemoryProfile(c.MemoryProfile)
	if err != nil {
		return err
	}
	c.MemoryProfile = mp
	if err := normalizeExecAllow(&c.AI.Exec); err != nil {
		return err
	}
	if _, err := NewNetworkPolicy(c.Security.AllowedIPs, c.Security.TrustedProxies); err != nil {
		return err
	}
	if n := c.Security.LoginLockMinutes; n < 0 || n > 60 {
		return fmt.Errorf("security.login_lock_minutes must be between 1 and 60")
	}
	if (c.PanelTLS.CertFile == "") != (c.PanelTLS.KeyFile == "") {
		return fmt.Errorf("panel_tls.cert_file and panel_tls.key_file must be set together")
	}
	if err := ValidateAgentAPIBase(c.Agent.API); err != nil {
		return err
	}
	if err := c.Nodes.MTLS.Validate(); err != nil {
		return err
	}
	if c.Docker.Socket != "" {
		if !strings.HasPrefix(c.Docker.Socket, "/") {
			return fmt.Errorf("docker.socket must be an absolute Unix socket path")
		}
		if strings.ContainsAny(c.Docker.Socket, "\x00\r\n") {
			return fmt.Errorf("docker.socket contains invalid characters")
		}
	}
	if err := ValidateLogLifecycleBase(c.LogLifecycle); err != nil {
		return err
	}
	if err := ValidateSelfBackupBase(c.SelfBackup); err != nil {
		return err
	}
	if err := c.Backup.Remote.Validate(c.defaultRemoteLocalDir()); err != nil {
		return err
	}
	if err := ValidateUpdateBase(c.Update); err != nil {
		return err
	}
	if err := c.normalizeMirror(); err != nil {
		return err
	}
	return nil
}

// normalizeExecAllow trims, de-duplicates and rejects non-absolute allow items.
func normalizeExecAllow(e *AIExec) error {
	seen := make(map[string]bool, len(e.Allow))
	var out []string
	for _, raw := range e.Allow {
		p := strings.TrimSpace(raw)
		if p == "" {
			continue
		}
		if err := validateExecAllowPath(p); err != nil {
			return err
		}
		if seen[p] {
			continue
		}
		seen[p] = true
		out = append(out, p)
	}
	e.Allow = out
	return nil
}

func validateExecAllowPath(p string) error {
	if len(p) > 512 {
		return fmt.Errorf("ai.exec.allow entry is longer than 512 bytes")
	}
	if strings.ContainsRune(p, 0) {
		return fmt.Errorf("ai.exec.allow entry contains NUL")
	}
	if !filepath.IsAbs(p) {
		return fmt.Errorf("ai.exec.allow entry %q must be an absolute path", p)
	}
	clean := filepath.Clean(p)
	if strings.Contains(clean, "..") || clean != p {
		return fmt.Errorf("ai.exec.allow entry %q must be a clean absolute path without ..", p)
	}
	return nil
}

// overrideInt applies a positive integer environment override. A blank,
// non-numeric or non-positive value is ignored rather than turning a typo
// into port 0.
func overrideInt(lookup func(string) (string, bool), key string, dst *int) {
	raw, ok := lookup(key)
	if !ok {
		return
	}
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n <= 0 || n > 65535 {
		return
	}
	*dst = n
}

// overrideBool applies an explicit true/false environment override. A blank or
// unrecognized value is ignored, matching the existing boolean switches.
func overrideBool(lookup func(string) (string, bool), key string, dst *bool) {
	raw, ok := lookup(key)
	if !ok {
		return
	}
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "on", "true", "1", "yes":
		*dst = true
	case "off", "false", "0", "no":
		*dst = false
	}
}

// overrideBoolPtr preserves the tri-state used by defaults such as
// panel_tls.self_signed: absent means "use the default", not false.
func overrideBoolPtr(lookup func(string) (string, bool), key string, dst **bool) {
	raw, ok := lookup(key)
	if !ok {
		return
	}
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "on", "true", "1", "yes":
		v := true
		*dst = &v
	case "off", "false", "0", "no":
		v := false
		*dst = &v
	}
}

// migrateEntranceKeys resolves the M0-6b spellings (http.path,
// security.gate_ttl, security.enabled, security.path_epoch) into
// security.entrance.*. The new key always wins; a legacy key is only a
// fallback, so a half-migrated file never loses the entrance.
func (c *Config) migrateEntranceKeys() {
	e := &c.Security.Entrance
	if e.Path == "" {
		e.Path = c.HTTP.Path
	}
	if e.GateTTL == "" {
		e.GateTTL = c.Security.GateTTL
	}
	if e.Enabled == nil {
		e.Enabled = c.Security.Enabled
	}
	if e.PathEpoch == 0 {
		e.PathEpoch = c.Security.PathEpoch
	}
}

// HasLegacyEntrance reports whether the file still carries any M0-6b key.
// `entrance ensure` uses it to force one write even when every value already
// matches, so a reinstall also finishes the migration.
func (c Config) HasLegacyEntrance() bool {
	return c.HTTP.Path != "" || c.Security.Enabled != nil ||
		c.Security.GateTTL != "" || c.Security.PathEpoch != 0
}
