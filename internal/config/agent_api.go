// Agent HTTP listener configuration (docs/design/agent-api.md §2.5, §3.4;
// plan 13 P1-2, plan 20 P8-5).
//
// The default is a loopback-only plain-HTTP API. A non-loopback listener is
// allowed only with transport: mtls, because the agent is a root-equivalent
// surface and an unauthenticated hop to it must never leave the machine. mTLS
// is the backup data-plane path (plan 20 §P8-5): the panel is the TLS client
// and the agent requires a client certificate signed by client_ca_file.
//
// Certificate issuance, rotation and revocation are deployment inputs and are
// deliberately not implemented here. Replacing a certificate requires a restart
// because the server and the panel client load their keypairs once.
package config

import (
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"

	"saopanel/internal/paths"
)

const (
	// DefaultAgentAPIListen is the documented draft default (§2.5). It is a config
	// value, not a constant the panel may assume: the panel learns the real address
	// from Hello/capabilities.
	DefaultAgentAPIListen = "127.0.0.1:7443"

	// AgentAPITransportLoopback is plain HTTP on a loopback address (default).
	AgentAPITransportLoopback = "loopback"
	// AgentAPITransportMTLS is HTTPS with a client certificate required. It is
	// the only transport that may bind a non-loopback address.
	AgentAPITransportMTLS = "mtls"
)

// Agent is the `agent:` block. Only the agent binary reads it; the panel's
// loader accepts the key so one Config type serves both files.
type Agent struct {
	API AgentAPI `yaml:"api"`
}

// AgentAPI is the `agent.api:` block.
//
// Enabled is a pointer so `agent.api: {}` means on while
// `enabled: false` really disables the listener — the same tri-state the
// entrance and AI switches use. TokenFile is the per-node static local-admin
// token (§3.4): a 0600 credential file, never a config value and never a flag.
type AgentAPI struct {
	Enabled   *bool  `yaml:"enabled"`
	Transport string `yaml:"transport"`
	Listen    string `yaml:"listen"`
	// Advertise is the origin Hello reports when it differs from the bound
	// socket: "host:port" or an http(s):// URL. It is required when an mTLS
	// listener binds all interfaces (0.0.0.0/[::]), which is not a dialable
	// target for the panel. Listen stays the actual bind address.
	Advertise string `yaml:"advertise"`
	TokenFile string `yaml:"token_file"`
	// The TLS material is required by transport: mtls and rejected otherwise.
	// Paths are operator-owned: the agent loads them read-only at startup.
	CertFile     string `yaml:"cert_file"`
	KeyFile      string `yaml:"key_file"`
	ClientCAFile string `yaml:"client_ca_file"`
}

// IsEnabled reports the effective switch. Absent means on.
func (a AgentAPI) IsEnabled() bool { return a.Enabled == nil || *a.Enabled }

// ResolvedTransport returns the configured transport, defaulting to loopback.
func (a AgentAPI) ResolvedTransport() string {
	if v := strings.TrimSpace(a.Transport); v != "" {
		return v
	}
	return AgentAPITransportLoopback
}

// ResolvedListen returns the configured address or the documented default.
func (a AgentAPI) ResolvedListen() string {
	if v := strings.TrimSpace(a.Listen); v != "" {
		return v
	}
	return DefaultAgentAPIListen
}

// ResolvedAdvertise returns the configured Hello-facing origin, if any. Empty
// means Hello reports the address the kernel bound.
func (a AgentAPI) ResolvedAdvertise() string { return strings.TrimSpace(a.Advertise) }

// ResolvedTokenFile returns the configured token file or the layout's
// etc/agent/api.token.
//
// It is resolved at call time, not at load time: the caller pins the layout root
// (paths.SetRoot) from data_dir before asking, so a non-default installation
// reads its own tree instead of /opt/saopanel.
func (a AgentAPI) ResolvedTokenFile() string {
	if v := strings.TrimSpace(a.TokenFile); v != "" {
		return v
	}
	return paths.AgentAPIToken()
}

// HasTLSMaterial reports whether any TLS path is set. It lets validation reject
// a half-configured block instead of silently ignoring the unused files.
func (a AgentAPI) HasTLSMaterial() bool {
	return strings.TrimSpace(a.CertFile) != "" ||
		strings.TrimSpace(a.KeyFile) != "" ||
		strings.TrimSpace(a.ClientCAFile) != ""
}

// ValidateAgentAPIBase is the startup check. Defaults are valid by construction;
// an explicit typo must fail the load instead of being silently replaced.
func ValidateAgentAPIBase(a AgentAPI) error {
	transport := a.ResolvedTransport()
	if err := ValidateAgentAPITransport(transport); err != nil {
		return err
	}
	if err := ValidateAgentAPIListenFor(a.ResolvedListen(), transport); err != nil {
		return err
	}
	if err := ValidateAgentAPIAdvertise(a.ResolvedAdvertise(), transport, a.ResolvedListen()); err != nil {
		return err
	}
	return validateAgentAPITLSMaterial(a, transport)
}

// ValidateAgentAPITransport accepts exactly the two implemented data planes.
// A `tls` spelling is refused rather than guessed: this build only implements
// mutual TLS, and a silent alias would start a server with different trust.
func ValidateAgentAPITransport(transport string) error {
	switch strings.TrimSpace(transport) {
	case AgentAPITransportLoopback, AgentAPITransportMTLS:
		return nil
	case "tls":
		return fmt.Errorf("agent.api.transport %q is not supported: use %q (mutual TLS)",
			transport, AgentAPITransportMTLS)
	default:
		return fmt.Errorf("agent.api.transport %q must be %q or %q",
			transport, AgentAPITransportLoopback, AgentAPITransportMTLS)
	}
}

// validateAgentAPITLSMaterial enforces fail-closed TLS configuration: mTLS
// needs all three files, and loopback must not carry dead TLS paths that an
// operator could mistake for protection.
func validateAgentAPITLSMaterial(a AgentAPI, transport string) error {
	if transport != AgentAPITransportMTLS {
		if a.HasTLSMaterial() {
			return fmt.Errorf("agent.api cert_file/key_file/client_ca_file are only valid with transport: %s",
				AgentAPITransportMTLS)
		}
		return nil
	}
	for _, f := range []struct{ name, value string }{
		{"cert_file", a.CertFile},
		{"key_file", a.KeyFile},
		{"client_ca_file", a.ClientCAFile},
	} {
		if strings.TrimSpace(f.value) == "" {
			return fmt.Errorf("agent.api.%s is required when transport: %s", f.name, AgentAPITransportMTLS)
		}
	}
	return nil
}

// ValidateAgentAPIListen is the loopback-transport listener check.
func ValidateAgentAPIListen(raw string) error {
	return ValidateAgentAPIListenFor(raw, AgentAPITransportLoopback)
}

// ValidateAgentAPIListenFor checks the socket shape before it exists. Loopback
// is HTTP-only; mTLS may bind a specific NIC or all interfaces, but still
// requires a real port. A hostname is accepted only for loopback: with mTLS the
// certificate SAN is what authenticates the server to the panel.
func ValidateAgentAPIListenFor(raw, transport string) error {
	addr := strings.TrimSpace(raw)
	if addr == "" {
		return fmt.Errorf("agent.api.listen is empty")
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("agent.api.listen %q: %w", addr, err)
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 1 || n > 65535 {
		return fmt.Errorf("agent.api.listen %q: port must be 1-65535", addr)
	}
	if strings.TrimSpace(transport) != AgentAPITransportMTLS {
		if !isLoopbackHost(host) {
			return fmt.Errorf("agent.api.listen %q must be loopback (127.0.0.1, ::1 or localhost) "+
				"with transport %q; set transport: %s for a routable address",
				addr, AgentAPITransportLoopback, AgentAPITransportMTLS)
		}
	}
	return nil
}

// NormalizeAgentAPIAdvertise returns the Hello-facing origin for advertise.
// Empty means "use the bound address". A bare host:port gets the transport's
// scheme: https for mTLS and http for loopback. User info, path, query and
// fragment are refused because Agent/Hello carries an origin, not a URL.
func NormalizeAgentAPIAdvertise(raw, transport string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	scheme := agentAPIAdvertiseScheme(transport)
	u, err := parseAgentAPIAdvertise(raw, scheme)
	if err != nil {
		return "", err
	}
	if err := checkAgentAPIAdvertiseURL(u, scheme, transport); err != nil {
		return "", err
	}
	return scheme + "://" + u.Host, nil
}

// ValidateAgentAPIAdvertise requires an explicit advertise origin for an mTLS
// wildcard bind and otherwise only checks the shape. A loopback listener never
// needs one: its bound address is already a valid origin.
func ValidateAgentAPIAdvertise(raw, transport, listen string) error {
	raw = strings.TrimSpace(raw)
	if raw != "" {
		_, err := NormalizeAgentAPIAdvertise(raw, transport)
		return err
	}
	if transport == AgentAPITransportMTLS && agentAPIListenIsWildcard(listen) {
		return fmt.Errorf("agent.api.advertise is required when transport: %s with listen %q "+
			"binds all interfaces; set the host:port or https URL the panel should dial",
			AgentAPITransportMTLS, strings.TrimSpace(listen))
	}
	return nil
}

func agentAPIAdvertiseScheme(transport string) string {
	if strings.TrimSpace(transport) == AgentAPITransportMTLS {
		return "https"
	}
	return "http"
}

// parseAgentAPIAdvertise accepts the documented two shapes. The bare form is
// host:port only, so a typo like "node.example.com" fails instead of quietly
// becoming an origin on a default port.
func parseAgentAPIAdvertise(raw, scheme string) (*url.URL, error) {
	if strings.Contains(raw, "://") {
		u, err := url.Parse(raw)
		if err != nil {
			return nil, fmt.Errorf("agent.api.advertise %q: %w", raw, err)
		}
		return u, nil
	}
	host, port, err := net.SplitHostPort(raw)
	if err != nil {
		return nil, fmt.Errorf("agent.api.advertise %q: must be host:port or %s://host[:port]: %w",
			raw, scheme, err)
	}
	if strings.TrimSpace(host) == "" {
		return nil, fmt.Errorf("agent.api.advertise %q: host is empty", raw)
	}
	if err := validateAdvertisePort(port); err != nil {
		return nil, fmt.Errorf("agent.api.advertise %q: %w", raw, err)
	}
	u, err := url.Parse(scheme + "://" + net.JoinHostPort(host, port))
	if err != nil {
		return nil, fmt.Errorf("agent.api.advertise %q: %w", raw, err)
	}
	return u, nil
}

func checkAgentAPIAdvertiseURL(u *url.URL, scheme, transport string) error {
	if !strings.EqualFold(u.Scheme, scheme) {
		return fmt.Errorf("agent.api.advertise %q must use %s for transport %q",
			u.String(), scheme, transport)
	}
	if u.Opaque != "" {
		return fmt.Errorf("agent.api.advertise %q must be a hierarchical URL", u.String())
	}
	if u.User != nil {
		return fmt.Errorf("agent.api.advertise %q must not carry user info", u.String())
	}
	if u.Path != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return fmt.Errorf("agent.api.advertise %q must not carry a path, query or fragment", u.String())
	}
	host := u.Hostname()
	if host == "" {
		return fmt.Errorf("agent.api.advertise %q has no host", u.String())
	}
	if isWildcardHost(host) {
		return fmt.Errorf("agent.api.advertise %q must not use a wildcard address", u.String())
	}
	if port := u.Port(); port != "" {
		if err := validateAdvertisePort(port); err != nil {
			return fmt.Errorf("agent.api.advertise %q: %w", u.String(), err)
		}
	}
	if strings.TrimSpace(transport) != AgentAPITransportMTLS && !isLoopbackHost(host) {
		return fmt.Errorf("agent.api.advertise %q must be loopback with transport %q",
			u.String(), AgentAPITransportLoopback)
	}
	return nil
}

func validateAdvertisePort(port string) error {
	n, err := strconv.Atoi(port)
	if err != nil || n < 1 || n > 65535 {
		return fmt.Errorf("port must be 1-65535")
	}
	return nil
}

// agentAPIListenIsWildcard reports an all-interfaces bind. An empty host in
// "listen" is the same as 0.0.0.0: both need an advertised address.
func agentAPIListenIsWildcard(raw string) bool {
	host, _, err := net.SplitHostPort(strings.TrimSpace(raw))
	if err != nil {
		return false
	}
	return isWildcardHost(host)
}

func isWildcardHost(host string) bool {
	if strings.TrimSpace(host) == "" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsUnspecified()
}

// isLoopbackHost accepts the name and every loopback literal. Empty is not
// loopback: it is "all interfaces".
func isLoopbackHost(host string) bool {
	if host == "" {
		return false
	}
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
