package bff

// P8-5 backup data plane: the panel is an mTLS client of a node agent that was
// configured with agent.api.transport: mtls. The node row's api_transport picks
// this path; a node that says mtls never falls back to loopback or to its
// tunnel, because its api_addr belongs to the node's own network and a failed
// handshake must be visible instead of silently reaching another machine.
//
// The panel client certificate is loaded lazily on the first mTLS call, so a
// panel whose nodes are all loopback/tunnel needs no client key on disk: those
// nodes never touch the files (the route never reaches this transport). A
// missing or unreadable file becomes the documented 503 at the call, not a
// startup failure.
//
// Rotation no longer needs a restart: every mTLS call stats the three files and
// rebuilds the client when cert_file, key_file or ca_file changed, and SIGHUP
// forces the same read through Client.ReloadMTLS. A failed reload fails the
// call (the old identity is not silently reused) and is retried by the next
// call once the files parse together.

import (
	"context"
	"crypto/tls"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"

	"saopanel/internal/core/tlsreload"
)

// MTLSOptions is the panel's client identity for direct agent calls. All three
// files are required together; paths are first read on the first mTLS call and
// re-read when their (mtime, size) changes or on SIGHUP.
type MTLSOptions struct {
	CertFile string
	KeyFile  string
	CAFile   string
	Logger   *slog.Logger
}

// Configured reports whether the operator supplied any mTLS material.
func (o MTLSOptions) Configured() bool {
	return strings.TrimSpace(o.CertFile) != "" ||
		strings.TrimSpace(o.KeyFile) != "" ||
		strings.TrimSpace(o.CAFile) != ""
}

// Validate refuses a half-configured client. It does not touch the files:
// config.Load has already checked presence, and the lazy loader keeps a panel
// with no mTLS nodes startup-independent of the certificate.
func (o MTLSOptions) Validate() error {
	cert, key, ca := strings.TrimSpace(o.CertFile), strings.TrimSpace(o.KeyFile), strings.TrimSpace(o.CAFile)
	if cert == "" && key == "" && ca == "" {
		return nil
	}
	if cert == "" || key == "" || ca == "" {
		return fmt.Errorf("mtls client: cert_file, key_file and ca_file must be set together")
	}
	return nil
}

// MTLSTransport calls an agent over HTTPS with the panel client certificate.
// It has no fallback of any kind and is safe for concurrent use.
type MTLSTransport struct {
	creds  *credentials
	logger *slog.Logger
	// reload notices a replaced cert/key/CA on the next call and parses the
	// three files as one set.
	reload *tlsreload.Reloader

	// mu guards the client built from material. A new material pointer means
	// a new client; the old one's idle connections are closed, in-flight
	// requests keep their already-negotiated certificate.
	mu       sync.Mutex
	client   *http.Client
	material *tlsreload.Material
}

var _ Transport = (*MTLSTransport)(nil)

// newMTLSTransport builds the transport without reading any certificate. The
// logger is shared with the client so both data planes log the same way.
func newMTLSTransport(creds *credentials, logger *slog.Logger, o MTLSOptions) *MTLSTransport {
	if logger == nil {
		logger = slog.Default()
	}
	o.CertFile = strings.TrimSpace(o.CertFile)
	o.KeyFile = strings.TrimSpace(o.KeyFile)
	o.CAFile = strings.TrimSpace(o.CAFile)
	return &MTLSTransport{
		creds: creds, logger: logger,
		reload: tlsreload.New(tlsreload.Files{
			CertFile: o.CertFile, KeyFile: o.KeyFile, CAFile: o.CAFile,
			CertName: "cert_file", KeyName: "key_file", CAName: "ca_file",
		}),
	}
}

// UseMTLS installs per-node transport routing. Nodes with api_transport=mtls
// use the mTLS transport; every other node keeps the transport already
// installed (tunnel with its restricted loopback fallback). With no client
// certificate configured, an mtls node answers 503 instead of falling back.
func (c *Client) UseMTLS(source NodeTransportSource, o MTLSOptions) {
	if source == nil {
		return
	}
	var mtls *MTLSTransport
	if err := o.Validate(); err != nil {
		// Keep the route installed with no client: the node fails closed on
		// every call and the error is visible, never a silent downgrade.
		c.log.Error("node mTLS client configuration is invalid; mtls nodes will answer 503", "err", err)
	} else if o.Configured() {
		mtls = newMTLSTransport(c.creds, c.log, o)
	}
	c.mtls = mtls
	var wire Transport
	if mtls != nil {
		wire = mtls
	}
	c.installTransport(newRouteTransport(source, wire, c.transport))
}

// ReloadMTLS forces the panel's client cert_file, key_file and ca_file to be
// re-read and rebuilds the client they authenticate. SIGHUP in cmd/saopanel
// calls it; a replaced file is also noticed by the next mTLS call without it.
// It is a no-op when no mTLS client is configured. A failed forced reload
// leaves the previous client in memory for a later successful read, but mTLS
// calls fail closed until the three on-disk files parse together again: a
// broken replacement never silently keeps authenticating with the old
// certificate.
func (c *Client) ReloadMTLS() error {
	if c.mtls == nil {
		return nil
	}
	return c.mtls.Reload()
}

// HasMTLS reports whether a client identity is installed. cmd/saopanel uses it
// to describe a SIGHUP that had nothing to reload instead of implying success.
func (c *Client) HasMTLS() bool { return c.mtls != nil }

// Do proxies one agent call over mTLS and returns the agent's answer verbatim.
func (t *MTLSTransport) Do(ctx context.Context, nodeID, addr string, pr ProxyRequest) (Response, error) {
	ctx, cancel := requestContext(ctx, pr.Timeout)
	defer cancel()

	req, base, rid, err := buildAgentCall(ctx, t.creds, nodeID, addr, pr, APITransportMTLS)
	if err != nil {
		return Response{}, err
	}
	client, err := t.httpClient()
	if err != nil {
		return Response{}, err
	}
	resp, err := client.Do(req)
	if err != nil {
		t.logger.Debug("agent mtls request failed", "addr", base, "request_id", rid, "err", err)
		return Response{}, classifyTransportError(err)
	}
	defer resp.Body.Close()

	body, err := readLimitedBody(resp.Body)
	if err != nil {
		t.logger.Debug("agent mtls body read failed", "addr", base, "request_id", rid, "err", err)
		return Response{}, classifyTransportError(err)
	}
	if len(body) > MaxResponseBytes {
		t.logger.Warn("agent mtls response too large", "addr", base, "request_id", rid, "limit", MaxResponseBytes)
		return Response{}, fmt.Errorf("%w: limit %d bytes", ErrResponseTooLarge, MaxResponseBytes)
	}
	t.logger.Debug("agent mtls response", "addr", base, "request_id", rid, "status", resp.StatusCode)
	return Response{
		Status:      resp.StatusCode,
		Body:        body,
		ETag:        resp.Header.Get("ETag"),
		ContentType: resp.Header.Get("Content-Type"),
		RetryAfter:  resp.Header.Get("Retry-After"),
	}, nil
}

// Stream opens one long-lived mTLS call and returns the body unread, matching
// the loopback/tunnel stream contract (the caller's context is the only
// deadline).
func (t *MTLSTransport) Stream(ctx context.Context, nodeID, addr string, pr ProxyRequest) (*http.Response, error) {
	req, base, rid, err := buildAgentCall(ctx, t.creds, nodeID, addr, pr, APITransportMTLS)
	if err != nil {
		return nil, err
	}
	client, err := t.httpClient()
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		t.logger.Debug("agent mtls stream failed", "addr", base, "request_id", rid, "err", err)
		return nil, classifyTransportError(err)
	}
	t.logger.Debug("agent mtls stream opened", "addr", base, "request_id", rid, "status", resp.StatusCode)
	return resp, nil
}

// httpClient returns the client for the files' current version. A failed
// reload is the transport-unavailable class, so the panel answers 503 for this
// call; the next call retries the same files, and nothing ever falls back to
// clear text.
func (t *MTLSTransport) httpClient() (*http.Client, error) {
	material, err := t.reload.Get(false)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrAgentAPIUnavailable, err)
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.client != nil && t.material == material {
		return t.client, nil
	}
	t.swapClientLocked(buildMTLSClient(material), material)
	return t.client, nil
}

// Reload re-reads the files even when their signature did not move. The
// previous client stays installed when the read fails so the next successful
// read can swap it; calls in between fail closed on the broken files instead
// of reusing the stale certificate.
func (t *MTLSTransport) Reload() error {
	material, err := t.reload.Get(true)
	if err != nil {
		return fmt.Errorf("panel mTLS client reload: %w", err)
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.swapClientLocked(buildMTLSClient(material), material)
	return nil
}

// swapClientLocked installs the client for material and closes the idle
// connections of the replaced one. Already-open requests finish on the old
// certificate; every new connection offers the new one.
func (t *MTLSTransport) swapClientLocked(next *http.Client, material *tlsreload.Material) {
	old := t.client
	t.client, t.material = next, material
	if old != nil {
		old.CloseIdleConnections()
	}
}

// buildMTLSClient constructs the client both Do and Stream use. RootCAs is
// always set and InsecureSkipVerify is never set: a certificate that does not
// chain to the configured CA stops the call.
func buildMTLSClient(m *tlsreload.Material) *http.Client {
	cfg := &tls.Config{
		Certificates: []tls.Certificate{m.Cert},
		RootCAs:      m.Pool,
		MinVersion:   tls.VersionTLS12,
	}
	return &http.Client{Transport: &http.Transport{TLSClientConfig: cfg}}
}
