package config

// Panel-side node data-plane configuration (P8-5).
//
// A node row decides routing (nodes.api_transport = loopback|tunnel|mtls); this
// block only supplies the panel's machine identity for the mTLS path. The
// panel presents one client certificate to every mTLS node; the agent verifies
// it against its client_ca_file. Per-node client certificates and certificate
// rotation/revocation are deployment work and are out of scope for P8-5: a
// replaced certificate is loaded on the next panel restart.
//
// All three paths must be set together or none of them. The transport is
// constructed with file paths only; the certificate is not read until the first
// call to an api_transport=mtls node, so a panel with no mTLS nodes needs no
// client certificate on disk.

import (
	"fmt"
	"strings"
)

// Nodes is the `nodes:` block (panel only).
type Nodes struct {
	MTLS NodeMTLS `yaml:"mtls"`
}

// NodeMTLS is the panel's TLS client identity for direct agent calls.
type NodeMTLS struct {
	CertFile string `yaml:"cert_file"`
	KeyFile  string `yaml:"key_file"`
	CAFile   string `yaml:"ca_file"`
}

// Configured reports whether any mTLS material is set. A partial block is a
// configuration error, never "disabled": silently ignoring half a certificate
// would leave an operator believing the path works.
func (m NodeMTLS) Configured() bool {
	return strings.TrimSpace(m.CertFile) != "" ||
		strings.TrimSpace(m.KeyFile) != "" ||
		strings.TrimSpace(m.CAFile) != ""
}

// Validate requires the three files together. It does not stat them: a panel
// that never calls an mTLS node must start without the certificate, and the
// lazy loader reports a missing file as a 503 on the first such call.
func (m NodeMTLS) Validate() error {
	cert := strings.TrimSpace(m.CertFile)
	key := strings.TrimSpace(m.KeyFile)
	ca := strings.TrimSpace(m.CAFile)
	switch {
	case cert == "" && key == "" && ca == "":
		return nil
	case cert == "" || key == "" || ca == "":
		return fmt.Errorf("nodes.mtls.cert_file, key_file and ca_file must be set together")
	default:
		return nil
	}
}
