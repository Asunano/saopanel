package agentcore

// Agent API transport and listener rules (plan 20 P8-5).
//
// Loopback HTTP is the default and the only unencrypted transport. mTLS binds
// the same handler on a TLS listener, requires a client certificate signed by
// the configured CA and reports an https:// base URL to Hello. There is no
// downgrade: a partially configured mTLS block stops startup instead of
// serving plaintext or a server with ClientAuth off.
//
// The mTLS identity is reloadable (api_tls_reload.go): every handshake asks
// tlsreload whether cert_file, key_file or client_ca_file moved, and SIGHUP
// forces the same read. A bad rotation keeps the previous identity and is
// reported; it never turns into a plaintext listener.

import (
	"crypto/tls"
	"fmt"
	"net"
	"strings"

	"saopanel/internal/config"
	"saopanel/internal/core/tlsreload"
)

// apiTransport resolves the option's transport and refuses an unknown value.
// Empty means loopback so a directly constructed APIServer keeps P1 behaviour.
func apiTransport(raw string) (string, error) {
	if strings.TrimSpace(raw) == "" {
		return config.AgentAPITransportLoopback, nil
	}
	if err := config.ValidateAgentAPITransport(raw); err != nil {
		return "", err
	}
	return strings.TrimSpace(raw), nil
}

// apiServerTransport validates the configured data plane and loads its TLS
// material. Keeping it out of NewAPIServer leaves that constructor readable and
// under the architecture function budget.
func apiServerTransport(listen string, o APIOptions) (string, string, *apiTLS, error) {
	transport, err := apiTransport(o.Transport)
	if err != nil {
		return "", "", nil, err
	}
	if err := checkAPIListen(listen, transport); err != nil {
		return "", "", nil, err
	}
	// The config loader checks this first; repeating it here keeps a directly
	// constructed APIServer from advertising an un-dialable wildcard or a
	// scheme that contradicts its transport.
	if err := config.ValidateAgentAPIAdvertise(o.Advertise, transport, listen); err != nil {
		return "", "", nil, fmt.Errorf("agent api: %w", err)
	}
	advertise, err := config.NormalizeAgentAPIAdvertise(o.Advertise, transport)
	if err != nil {
		return "", "", nil, fmt.Errorf("agent api: %w", err)
	}
	tlsMat, err := newAPIServerTLS(transport, o.CertFile, o.KeyFile, o.ClientCAFile)
	if err != nil {
		return "", "", nil, err
	}
	return transport, advertise, tlsMat, nil
}

// apiTLS is the mTLS listener's live identity: the base config handed to the
// listener and the reloader every handshake consults.
type apiTLS struct {
	config *tls.Config
	loader *tlsreload.Reloader
}

// newAPIServerTLS loads the server keypair and client CA as one atomic set. A
// non-loopback transport is not enough on its own: every required file must be
// present and parse, because a server that starts without a client CA would
// accept any caller that reached the port.
func newAPIServerTLS(transport, certFile, keyFile, clientCAFile string) (*apiTLS, error) {
	certFile = strings.TrimSpace(certFile)
	keyFile = strings.TrimSpace(keyFile)
	clientCAFile = strings.TrimSpace(clientCAFile)
	if transport != config.AgentAPITransportMTLS {
		if certFile != "" || keyFile != "" || clientCAFile != "" {
			return nil, fmt.Errorf("agent api: TLS files are only valid with transport %q",
				config.AgentAPITransportMTLS)
		}
		return nil, nil
	}
	if certFile == "" || keyFile == "" || clientCAFile == "" {
		return nil, fmt.Errorf("agent api: transport %q requires cert_file, key_file and client_ca_file",
			config.AgentAPITransportMTLS)
	}
	loader := tlsreload.New(tlsreload.Files{
		CertFile: certFile, KeyFile: keyFile, CAFile: clientCAFile,
		CertName: "cert_file", KeyName: "key_file", CAName: "client_ca_file",
	})
	material, err := loader.Get(true)
	if err != nil {
		return nil, fmt.Errorf("agent api: %w", err)
	}
	return &apiTLS{config: serverTLSConfig(material), loader: loader}, nil
}

// serverTLSConfig is one complete identity, rebuilt whenever the reloader
// swapped material. ClientAuth is set here, not inherited: a returned config
// that forgot it would accept any caller that reached the port.
func serverTLSConfig(m *tlsreload.Material) *tls.Config {
	return &tls.Config{
		Certificates: []tls.Certificate{m.Cert},
		ClientCAs:    m.Pool,
		// The certificate is the machine identity, the bearer token remains the
		// application identity: both are required for every /v1 call.
		ClientAuth: tls.RequireAndVerifyClientCert,
		MinVersion: tls.VersionTLS12,
	}
}

// BaseURL is the origin Hello advertises: the configured advertise origin when
// present, otherwise the bound address with the transport's scheme (http for
// loopback, https for mTLS). It is empty before Start, exactly like Addr.
func (s *APIServer) BaseURL() string {
	if s.advertise != "" {
		if s.Addr() == "" {
			return ""
		}
		return s.advertise
	}
	return s.LocalURL()
}

// LocalURL is the actual bound listener origin. The tunnel and any in-process
// caller use this, never the advertised address: advertise may name a NAT/DNS
// endpoint that is not reachable from the node itself.
func (s *APIServer) LocalURL() string {
	addr := s.Addr()
	if addr == "" {
		return ""
	}
	scheme := "http"
	if s.transport == config.AgentAPITransportMTLS {
		scheme = "https"
	}
	return scheme + "://" + addr
}

// checkAPIListen rejects a routable HTTP listener before a socket exists. mTLS
// may bind any host, including all interfaces; loopback remains the default.
func checkAPIListen(addr, transport string) error {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("agent api listen %q: %w", addr, err)
	}
	if port == "" {
		return fmt.Errorf("agent api listen %q: missing port", addr)
	}
	if transport == config.AgentAPITransportMTLS {
		return nil
	}
	if strings.EqualFold(host, "localhost") {
		return nil
	}
	ip := net.ParseIP(host)
	if ip == nil || !ip.IsLoopback() {
		return fmt.Errorf("agent api listen %q must be loopback with transport %q; use transport %q",
			addr, config.AgentAPITransportLoopback, config.AgentAPITransportMTLS)
	}
	return nil
}

// checkAPIAddr is the post-bind check: the kernel's answer, not the config
// string, decides whether this API is local. mTLS may have bound a routable
// address on purpose.
func checkAPIAddr(a net.Addr, transport string) error {
	tcp, ok := a.(*net.TCPAddr)
	if !ok {
		return fmt.Errorf("agent api: unexpected listener %T", a)
	}
	if transport == config.AgentAPITransportMTLS {
		return nil
	}
	if !tcp.IP.IsLoopback() {
		return fmt.Errorf("agent api: %s is not a loopback address", a)
	}
	return nil
}

// wrapListener turns the bound socket into a TLS listener when mTLS is on.
// Kept here so api_server.go does not import crypto/tls for one call.
func (s *APIServer) wrapListener(ln net.Listener) net.Listener {
	if s.tls == nil {
		return ln
	}
	return tls.NewListener(ln, s.tls)
}
