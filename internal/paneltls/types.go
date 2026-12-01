// Package paneltls owns the optional panel HTTPS listener. It is deliberately
// separate from the HTTP server lifecycle: a broken certificate or port must
// not take the HTTP rescue path down with it.
package paneltls

import (
	"net"
	"time"
)

const (
	// DefaultListen is used when panel_tls.enabled is true but no address was
	// written. The HTTP listener keeps its own address.
	DefaultListen = ":8443"

	// CertFileName and KeyFileName are the generated fallback pair under
	// <data_dir>/state/certs. They are never overwritten.
	CertFileName = "panel-tls.crt"
	KeyFileName  = "panel-tls.key"

	// SourceExternal and SourceSelfSigned are the values shown to the
	// administrator. They describe provenance, not trust.
	SourceExternal   = "external"
	SourceSelfSigned = "self-signed"

	// SelfSignedValidity is deliberately longer than one year so a generated
	// endpoint does not expire immediately after an installation.
	SelfSignedValidity = 2 * 365 * 24 * time.Hour
)

// Options is the resolved panel_tls configuration plus the generated-cert
// directory. Hostname is optional; the certificate also derives SANs from the
// listen address and the local machine.
type Options struct {
	Enabled    bool
	Listen     string
	CertFile   string
	KeyFile    string
	SelfSigned bool
	CertDir    string
	Hostname   string
	// WrapListener lets the process share one connection limiter between the
	// HTTP rescue listener and this HTTPS listener. Nil keeps the raw socket.
	WrapListener func(net.Listener) net.Listener
}

// Status is a point-in-time, JSON-safe view of the listener. It never contains
// private-key material or the key path.
type Status struct {
	Enabled    bool   `json:"enabled"`
	Running    bool   `json:"running"`
	Listen     string `json:"listen,omitempty"`
	CertSource string `json:"cert_source,omitempty"`
	SelfSigned bool   `json:"self_signed"`
	CertFile   string `json:"cert_file,omitempty"`
	Warning    string `json:"warning,omitempty"`
	Error      string `json:"error,omitempty"`
}
