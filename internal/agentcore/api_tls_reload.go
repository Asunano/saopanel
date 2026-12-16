package agentcore

// Live mTLS identity for the agent API listener (P8-5 rotation). The listener
// keeps one base tls.Config whose GetConfigForClient answers every handshake
// with the material tlsreload currently has. cert_file, key_file and
// client_ca_file are read as one set: a rotation that only replaced the
// certificate fails as a whole instead of serving a mismatched pair.

import (
	"crypto/tls"
	"fmt"

	"saopanel/internal/core/tlsreload"
)

// apiTLSConfig unpacks the optional mTLS material the constructor received.
func apiTLSConfig(m *apiTLS) (*tls.Config, *tlsreload.Reloader) {
	if m == nil {
		return nil, nil
	}
	return m.config, m.loader
}

// wireTLSReload installs the per-handshake hook on the listener's base config.
func wireTLSReload(cfg *tls.Config, s *APIServer) {
	if cfg != nil {
		cfg.GetConfigForClient = s.getConfigForClient
	}
}

// getConfigForClient is the handshake hook. It stats the three files on every
// handshake (the cache is the (mtime, size) signature, not a timer), and a
// failed reload returns the previous identity so a botched rotation cannot take
// the listener down. When no identity ever loaded the handshake is refused:
// there is no plaintext path to fall back to.
func (s *APIServer) getConfigForClient(*tls.ClientHelloInfo) (*tls.Config, error) {
	material, err := s.tlsLoader.Get(false)
	if err != nil {
		if material == nil {
			return nil, fmt.Errorf("agent api: no usable TLS material: %w", err)
		}
		s.log.Warn("agent API TLS reload failed; keeping the previous certificate and client CA", "err", err)
	}
	return serverTLSConfig(material), nil
}

// HasTLS reports whether the listener serves mTLS and therefore has material
// SIGHUP can reload. Loopback has none.
func (s *APIServer) HasTLS() bool { return s.tlsLoader != nil }

// ReloadTLS forces cert_file, key_file and client_ca_file to be re-read instead
// of waiting for a handshake to notice the signature. SIGHUP in cmd/agent calls
// it; tests rotate the same way without sending a signal.
//
// Bad files fail the rotation, not the listener: the error is returned for the
// operator, the previous identity remains active, and the next handshake or
// SIGHUP retries once the files parse together. A listener that never had a
// usable identity refuses handshakes rather than serving without ClientAuth.
// Loopback has no TLS material, so ReloadTLS is a no-op there.
func (s *APIServer) ReloadTLS() error {
	if s.tlsLoader == nil {
		return nil
	}
	material, err := s.tlsLoader.Get(true)
	if err != nil {
		if material == nil {
			return fmt.Errorf("agent api: reload TLS material: %w", err)
		}
		return fmt.Errorf("agent api: reload TLS material; keeping the previous certificate: %w", err)
	}
	s.log.Info("agent API TLS material reloaded")
	return nil
}
