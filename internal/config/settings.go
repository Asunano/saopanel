package config

import (
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// PanelSettingsView is the safe, editable subset of panel.yaml shown by the
// settings module. It never carries a token, password, private key or any
// other secret; certificate fields are paths only.
type PanelSettingsView struct {
	LogLevel           string           `json:"log_level"`
	MemoryProfile      string           `json:"memory_profile"`
	HTTPPort           int              `json:"http_port"`
	AllowedIPs         []string         `json:"allowed_ips"`
	TrustedProxies     []string         `json:"trusted_proxies"`
	RequireTFAOnPublic bool             `json:"require_2fa_on_public"`
	PanelTLS           PanelTLSSettings `json:"panel_tls"`
	Docker             DockerSettings   `json:"docker"`
}

// PanelTLSSettings is the non-secret half of panel_tls.
type PanelTLSSettings struct {
	Enabled    bool   `json:"enabled"`
	Listen     string `json:"listen"`
	SelfSigned bool   `json:"self_signed"`
	CertFile   string `json:"cert_file"`
	KeyFile    string `json:"key_file"`
}

// DockerSettings is the part of docker.* an administrator may edit. The socket
// stays deployment-owned: it is read by the root agent, not the panel.
type DockerSettings struct {
	Enabled            bool     `json:"enabled"`
	AllowedContainers  []string `json:"allowed_containers"`
	AllowAllContainers bool     `json:"allow_all_containers"`
}

// PanelSettingsUpdate is a validated replacement of the editable subset.
type PanelSettingsUpdate struct {
	LogLevel           string
	MemoryProfile      string
	HTTPPort           int
	AllowedIPs         []string
	TrustedProxies     []string
	RequireTFAOnPublic bool
	PanelTLS           PanelTLSSettings
	Docker             DockerSettings
}

// DefaultHTTPPort mirrors the panel's documented listen default. It is only a
// display fallback when the YAML omits http.port; saving always writes a real
// port.
const DefaultHTTPPort = 8080

// ReadPanelSettings returns the persisted (not environment-overlaid) values
// from path. The settings page edits panel.yaml, so showing environment
// overrides here would persist those values into the file by accident.
func ReadPanelSettings(path string) (PanelSettingsView, error) {
	cfg, err := loadFile(path)
	if err != nil {
		return PanelSettingsView{}, err
	}
	logLevel := strings.ToLower(strings.TrimSpace(cfg.LogLevel))
	if logLevel == "" {
		logLevel = "info"
	}
	memoryProfile, err := normalizeMemoryProfile(cfg.MemoryProfile)
	if err != nil {
		return PanelSettingsView{}, err
	}
	httpPort := cfg.HTTP.Port
	if httpPort <= 0 {
		httpPort = DefaultHTTPPort
	}
	trusted := cfg.Security.TrustedProxies
	if trusted == nil {
		trusted = DefaultTrustedProxies()
	}
	return PanelSettingsView{
		LogLevel:           logLevel,
		MemoryProfile:      memoryProfile,
		HTTPPort:           httpPort,
		AllowedIPs:         append([]string{}, cfg.Security.AllowedIPs...),
		TrustedProxies:     append([]string{}, trusted...),
		RequireTFAOnPublic: cfg.RequireTFAOnPublic(),
		PanelTLS: PanelTLSSettings{
			Enabled:    cfg.PanelTLS.Enabled,
			Listen:     cfg.PanelTLS.Listen,
			SelfSigned: cfg.PanelTLS.SelfSignedEnabled(),
			CertFile:   cfg.PanelTLS.CertFile,
			KeyFile:    cfg.PanelTLS.KeyFile,
		},
		Docker: DockerSettings{
			Enabled:            cfg.Docker.Enabled,
			AllowedContainers:  append([]string{}, cfg.Docker.AllowedContainers...),
			AllowAllContainers: cfg.Docker.AllowAllContainers,
		},
	}, nil
}

// SavePanelSettings validates and writes the editable subset. It edits the
// YAML node tree, not a Config struct, so comments and unknown keys survive.
// Nothing here is hot-applied; the caller must tell the operator to restart.
func SavePanelSettings(path string, in PanelSettingsUpdate) error {
	u, err := normalizePanelSettings(in)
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

	setNested(root, []string{"log_level"}, strNode(u.LogLevel))
	setNested(root, []string{"memory_profile"}, strNode(u.MemoryProfile))
	setNested(root, []string{"http", "port"}, intNode(u.HTTPPort))
	setNested(root, []string{"security", "allowed_ips"}, strListNode(u.AllowedIPs))
	setNested(root, []string{"security", "trusted_proxies"}, strListNode(u.TrustedProxies))
	setNested(root, []string{"security", "require_2fa_on_public"}, boolNode(u.RequireTFAOnPublic))
	setNested(root, []string{"panel_tls", "enabled"}, boolNode(u.PanelTLS.Enabled))
	setNested(root, []string{"panel_tls", "listen"}, strNode(u.PanelTLS.Listen))
	setNested(root, []string{"panel_tls", "self_signed"}, boolNode(u.PanelTLS.SelfSigned))
	setNested(root, []string{"panel_tls", "cert_file"}, strNode(u.PanelTLS.CertFile))
	setNested(root, []string{"panel_tls", "key_file"}, strNode(u.PanelTLS.KeyFile))
	setNested(root, []string{"docker", "enabled"}, boolNode(u.Docker.Enabled))
	setNested(root, []string{"docker", "allowed_containers"}, strListNode(u.Docker.AllowedContainers))
	setNested(root, []string{"docker", "allow_all_containers"}, boolNode(u.Docker.AllowAllContainers))

	return writeYAMLDocument(path, &doc)
}

// ValidatePanelSettings performs the same checks SavePanelSettings applies,
// without touching the file. The HTTP layer calls it first so an invalid form
// is a 422, not a generic save failure.
func ValidatePanelSettings(in PanelSettingsUpdate) error {
	_, err := normalizePanelSettings(in)
	return err
}

func normalizePanelSettings(in PanelSettingsUpdate) (PanelSettingsUpdate, error) {
	level := strings.ToLower(strings.TrimSpace(in.LogLevel))
	switch level {
	case "debug", "info", "warn", "error":
	default:
		return PanelSettingsUpdate{}, fmt.Errorf("log_level must be one of debug, info, warn, error")
	}
	memoryProfile, err := normalizeMemoryProfile(in.MemoryProfile)
	if err != nil {
		return PanelSettingsUpdate{}, err
	}
	if in.HTTPPort < 1 || in.HTTPPort > 65535 {
		return PanelSettingsUpdate{}, fmt.Errorf("http.port must be between 1 and 65535")
	}
	allowed, err := NormalizeIPList("security.allowed_ips", in.AllowedIPs)
	if err != nil {
		return PanelSettingsUpdate{}, err
	}
	trusted, err := NormalizeIPList("security.trusted_proxies", in.TrustedProxies)
	if err != nil {
		return PanelSettingsUpdate{}, err
	}
	if err := validatePanelTLSSettings(in.PanelTLS); err != nil {
		return PanelSettingsUpdate{}, err
	}
	containers, err := normalizeContainerList(in.Docker.AllowedContainers)
	if err != nil {
		return PanelSettingsUpdate{}, err
	}
	return PanelSettingsUpdate{
		LogLevel:           level,
		MemoryProfile:      memoryProfile,
		HTTPPort:           in.HTTPPort,
		AllowedIPs:         allowed,
		TrustedProxies:     trusted,
		RequireTFAOnPublic: in.RequireTFAOnPublic,
		PanelTLS: PanelTLSSettings{
			Enabled:    in.PanelTLS.Enabled,
			Listen:     strings.TrimSpace(in.PanelTLS.Listen),
			SelfSigned: in.PanelTLS.SelfSigned,
			CertFile:   strings.TrimSpace(in.PanelTLS.CertFile),
			KeyFile:    strings.TrimSpace(in.PanelTLS.KeyFile),
		},
		Docker: DockerSettings{
			Enabled:            in.Docker.Enabled,
			AllowedContainers:  containers,
			AllowAllContainers: in.Docker.AllowAllContainers,
		},
	}, nil
}

func validatePanelTLSSettings(in PanelTLSSettings) error {
	if (in.CertFile == "") != (in.KeyFile == "") {
		return fmt.Errorf("panel_tls.cert_file and panel_tls.key_file must be set together")
	}
	for field, value := range map[string]string{
		"panel_tls.listen":    in.Listen,
		"panel_tls.cert_file": in.CertFile,
		"panel_tls.key_file":  in.KeyFile,
	} {
		if strings.ContainsAny(value, "\x00\r\n") {
			return fmt.Errorf("%s contains invalid control characters", field)
		}
	}
	listen := strings.TrimSpace(in.Listen)
	if listen == "" {
		return nil
	}
	_, port, err := net.SplitHostPort(listen)
	if err != nil {
		return fmt.Errorf("panel_tls.listen must be host:port: %w", err)
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 1 || n > 65535 {
		return fmt.Errorf("panel_tls.listen port must be between 1 and 65535")
	}
	return nil
}

func normalizeContainerList(in []string) ([]string, error) {
	if in == nil {
		return []string{}, nil
	}
	out := make([]string, 0, len(in))
	for _, raw := range in {
		value := strings.TrimSpace(raw)
		if value == "" {
			return nil, fmt.Errorf("docker.allowed_containers contains an empty entry")
		}
		if strings.ContainsAny(value, "\x00\r\n\t /") {
			return nil, fmt.Errorf("docker.allowed_containers entry %q contains whitespace, a slash or a control character", value)
		}
		out = append(out, value)
	}
	return out, nil
}
