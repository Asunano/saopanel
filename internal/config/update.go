package config

// Update channel settings (06 §5.1).
//
// The panel only checks; it never downloads or installs. These keys therefore
// live in panel.yaml next to the other deployment policy, not in the database:
// restoring a database must not change which signed feed this host trusts.

import (
	"crypto/ed25519"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/url"
	"os"
	"strings"

	"gopkg.in/yaml.v3"
)

const (
	// DefaultUpdateURL is the signed feed published with every GitHub release.
	// {channel} is still substituted for custom feeds; the default has no
	// channel directory because GitHub assets are flat. An explicit empty url
	// disables checking.
	DefaultUpdateURL = "https://github.com/Asunano/saopanel/releases/latest/download/versions.json"
	// DefaultUpdateIntervalHours is the documented daily check.
	DefaultUpdateIntervalHours = 24
)

// Update is the YAML shape. URL is a pointer so absent (use the official
// default) and an explicit empty string (do not check) stay distinguishable.
type Update struct {
	Enabled       *bool   `yaml:"enabled"`
	AutoInstall   *bool   `yaml:"auto_install"`
	Channel       string  `yaml:"channel"`
	URL           *string `yaml:"url"`
	PubKey        string  `yaml:"pubkey"`
	IntervalHours int     `yaml:"interval_hours"`
}

// UpdateSettings is the resolved, concrete policy used by the checker and the
// settings API. Every field is printable; PubKey is public key material.
type UpdateSettings struct {
	Enabled       bool   `json:"enabled"`
	AutoInstall   bool   `json:"auto_install"`
	Channel       string `json:"channel"`
	URL           string `json:"url"`
	PubKey        string `json:"pubkey"`
	IntervalHours int    `json:"interval_hours"`
}

// ResolvedUpdate applies the documented defaults.
func (c Config) ResolvedUpdate() UpdateSettings {
	out := UpdateSettings{
		Enabled:       c.Update.Enabled == nil || *c.Update.Enabled,
		AutoInstall:   c.Update.AutoInstall != nil && *c.Update.AutoInstall,
		Channel:       strings.ToLower(strings.TrimSpace(c.Update.Channel)),
		URL:           DefaultUpdateURL,
		PubKey:        strings.TrimSpace(c.Update.PubKey),
		IntervalHours: c.Update.IntervalHours,
	}
	if out.Channel == "" {
		out.Channel = "stable"
	}
	if c.Update.URL != nil {
		out.URL = strings.TrimSpace(*c.Update.URL)
	}
	if out.IntervalHours <= 0 {
		out.IntervalHours = DefaultUpdateIntervalHours
	}
	return out
}

// ResolveUpdateURL substitutes {channel}. It is exported so the settings page
// can show the exact URL the next check will request.
func (s UpdateSettings) ResolveUpdateURL() string {
	return strings.ReplaceAll(s.URL, "{channel}", s.Channel)
}

// applyUpdateEnv is the SAOPANEL_UPDATE_* overlay. SAOPANEL_RELEASE_PUBKEY is
// honoured as a fallback so an install that already pinned the release key does
// not need to duplicate it in panel.yaml.
func (c *Config) applyUpdateEnv(lookup func(string) (string, bool)) {
	override := func(key string, dst *string) {
		if v, ok := lookup(key); ok {
			if v = strings.TrimSpace(v); v != "" {
				*dst = v
			}
		}
	}
	overrideBoolPtr(lookup, "SAOPANEL_UPDATE_ENABLED", &c.Update.Enabled)
	overrideBoolPtr(lookup, "SAOPANEL_UPDATE_AUTO_INSTALL", &c.Update.AutoInstall)
	override("SAOPANEL_UPDATE_CHANNEL", &c.Update.Channel)
	override("SAOPANEL_UPDATE_PUBKEY", &c.Update.PubKey)
	if c.Update.PubKey == "" {
		override("SAOPANEL_RELEASE_PUBKEY", &c.Update.PubKey)
	}
	if v, ok := lookup("SAOPANEL_UPDATE_URL"); ok {
		v = strings.TrimSpace(v)
		c.Update.URL = &v
	}
	overrideInt(lookup, "SAOPANEL_UPDATE_INTERVAL_HOURS", &c.Update.IntervalHours)
}

// ReadUpdateSettings returns the persisted policy (not environment-overlaid),
// so the settings page edits panel.yaml rather than a runtime override.
func ReadUpdateSettings(path string) (UpdateSettings, error) {
	cfg, err := loadFile(path)
	if err != nil {
		return UpdateSettings{}, err
	}
	return cfg.ResolvedUpdate(), nil
}

// SaveUpdateSettings validates and writes only the update.* keys. It edits the
// YAML node tree so comments and unrelated keys survive.
func SaveUpdateSettings(path string, in UpdateSettings) error {
	u, err := normalizeUpdateSettings(in)
	if err != nil {
		return err
	}
	raw, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	var doc yaml.Node
	if len(raw) > 0 {
		if err := yaml.Unmarshal(raw, &doc); err != nil {
			return fmt.Errorf("parse %s: %w", path, err)
		}
	}
	if doc.Kind == 0 {
		doc.Kind = yaml.DocumentNode
		doc.Content = []*yaml.Node{{Kind: yaml.MappingNode, Tag: "!!map"}}
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) == 0 {
		return fmt.Errorf("%s: unexpected YAML document shape", path)
	}
	root := doc.Content[0]
	if root.Kind != yaml.MappingNode {
		return fmt.Errorf("%s: top level must be a mapping", path)
	}
	setNested(root, []string{"update", "enabled"}, boolNode(u.Enabled))
	setNested(root, []string{"update", "auto_install"}, boolNode(u.AutoInstall))
	setNested(root, []string{"update", "channel"}, strNode(u.Channel))
	setNested(root, []string{"update", "url"}, strNode(u.URL))
	setNested(root, []string{"update", "pubkey"}, strNode(u.PubKey))
	setNested(root, []string{"update", "interval_hours"}, intNode(u.IntervalHours))
	return writeYAMLDocument(path, &doc)
}

// ValidateUpdateSettings performs the same checks as SaveUpdateSettings
// without touching the file.
func ValidateUpdateSettings(in UpdateSettings) error {
	_, err := normalizeUpdateSettings(in)
	return err
}

// ValidateUpdateBase is the startup check; defaults are valid by construction,
// but an explicit typo must fail instead of being silently ignored.
func ValidateUpdateBase(u Update) error {
	_, err := normalizeUpdateSettings(Config{Update: u}.ResolvedUpdate())
	return err
}

func normalizeUpdateSettings(in UpdateSettings) (UpdateSettings, error) {
	out := in
	out.Channel = strings.ToLower(strings.TrimSpace(out.Channel))
	if out.Channel == "" {
		out.Channel = "stable"
	}
	switch out.Channel {
	case "stable", "beta":
	default:
		return UpdateSettings{}, fmt.Errorf("update.channel must be stable or beta")
	}
	out.URL = strings.TrimSpace(out.URL)
	if err := validateUpdateURL(out.URL); err != nil {
		return UpdateSettings{}, err
	}
	out.PubKey = strings.TrimSpace(out.PubKey)
	if err := validateUpdatePubKey(out.PubKey); err != nil {
		return UpdateSettings{}, err
	}
	if out.IntervalHours <= 0 || out.IntervalHours > 168 {
		return UpdateSettings{}, fmt.Errorf("update.interval_hours must be between 1 and 168")
	}
	return out, nil
}

func validateUpdateURL(raw string) error {
	if raw == "" {
		return nil
	}
	if strings.ContainsAny(raw, "\x00\r\n\t ") {
		return fmt.Errorf("update.url must not contain whitespace or control characters")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("update.url: %w", err)
	}
	if u.User != nil || u.Fragment != "" {
		return fmt.Errorf("update.url must not contain credentials or a fragment")
	}
	if u.Host == "" || !strings.HasSuffix(u.Path, "/versions.json") {
		return fmt.Errorf("update.url must point at a signed versions.json")
	}
	switch u.Scheme {
	case "https":
		return nil
	case "http":
		host := u.Hostname()
		if host == "localhost" {
			return nil
		}
		if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
			return nil
		}
		return fmt.Errorf("update.url must use https (http is allowed only for loopback tests)")
	default:
		return fmt.Errorf("update.url must use https")
	}
}

// validateUpdatePubKey accepts the same encodings as the release tooling:
// base64 raw 32-byte Ed25519, base64 SPKI DER, or PEM SPKI.
func validateUpdatePubKey(raw string) error {
	if raw == "" {
		return nil
	}
	block, _ := pem.Decode([]byte(raw))
	if block != nil {
		return checkEd25519SPKI(block.Bytes)
	}
	compact := strings.Join(strings.Fields(raw), "")
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding} {
		decoded, err := enc.DecodeString(compact)
		if err != nil {
			continue
		}
		if len(decoded) == ed25519.PublicKeySize {
			return nil
		}
		if err := checkEd25519SPKI(decoded); err == nil {
			return nil
		}
		if block, _ := pem.Decode(decoded); block != nil {
			if err := checkEd25519SPKI(block.Bytes); err == nil {
				return nil
			}
		}
	}
	return fmt.Errorf("update.pubkey must be base64 raw Ed25519, DER SPKI or PEM")
}

func checkEd25519SPKI(der []byte) error {
	key, err := x509.ParsePKIXPublicKey(der)
	if err != nil {
		return err
	}
	if _, ok := key.(ed25519.PublicKey); !ok {
		return fmt.Errorf("public key is not Ed25519")
	}
	return nil
}
