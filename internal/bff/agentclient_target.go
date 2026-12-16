package bff

// The target contract of one agent call: validateProxyPath keeps the path
// inside the versioned API, validateAddr allows exactly one address shape, and
// isLoopbackHost is the host rule both share. They live here rather than in
// agentclient.go so that file stays inside the architecture budget.
//
// Every refusal is a panel-side error before the wire: no credential is read
// for a target that cannot be called, so a malformed request never learns
// whether a token exists.

import (
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
)

// validateProxyPath keeps the agent target inside the versioned API: an
// absolute /v1/ path with no traversal, no backslash, no control byte and no
// query or fragment (that is RawQuery's job).
func validateProxyPath(p string) (string, error) {
	switch {
	case p == "" || !strings.HasPrefix(p, "/v1/"):
		return "", fmt.Errorf("%w: agent api path must start with /v1/", ErrRequestInvalid)
	case strings.Contains(p, ".."), strings.Contains(p, "//"), strings.Contains(p, "\\"):
		return "", fmt.Errorf("%w: agent api path %q is not canonical", ErrRequestInvalid, p)
	case strings.ContainsAny(p, "?#"):
		return "", fmt.Errorf("%w: agent api path %q must not carry a query or fragment", ErrRequestInvalid, p)
	}
	for i := 0; i < len(p); i++ {
		if b := p[i]; b < 0x20 || b == 0x7f {
			return "", fmt.Errorf("%w: agent api path contains a control byte", ErrRequestInvalid)
		}
	}
	return p, nil
}

// proxyCallTarget applies the parts of the proxy contract that are about the
// request rather than the wire: the read-only mode's method and node rule, the
// method whitelist, and the path shape. Both transports run it before any
// credential is read, so they refuse the same requests for the same reason.
func proxyCallTarget(cr *credentials, nodeID string, pr ProxyRequest) (string, string, error) {
	method := strings.TrimSpace(pr.Method)
	if method == "" {
		method = http.MethodGet
	}
	if cr.readOnly {
		if err := cr.checkReadOnly(method, nodeID); err != nil {
			return "", "", err
		}
	}
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodPut, http.MethodPost, http.MethodDelete, http.MethodPatch:
	default:
		return "", "", fmt.Errorf("%w: method %q is not proxied", ErrRequestInvalid, method)
	}
	agentPath, err := validateProxyPath(pr.Path)
	if err != nil {
		return "", "", err
	}
	return method, agentPath, nil
}

// The agent data-plane transports known to the BFF. Tunnel routing is decided
// by live connection state in tunnel.go; these two are persisted per node in
// nodes.api_transport and select an HTTP transport.
const (
	APITransportLoopback = "loopback"
	APITransportMTLS     = "mtls"
)

// validateAddr enforces the target shape for one transport: plain HTTP on a
// loopback host, or HTTPS for mTLS with no loopback restriction. Both reject a
// path, query, fragment or user info. A tunnel transport does not call it: its
// target is fixed by the NodeID.
func validateAddr(addr, transport string) (string, error) {
	raw := strings.TrimSpace(addr)
	if raw == "" {
		return "", fmt.Errorf("%w: agent api address is empty", ErrAgentAPIUnavailable)
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("%w: agent api address is invalid", ErrAgentAPIUnavailable)
	}
	scheme := "http"
	loopbackOnly := true
	switch strings.TrimSpace(transport) {
	case "", APITransportLoopback:
	case APITransportMTLS:
		scheme = "https"
		loopbackOnly = false
	default:
		return "", fmt.Errorf("%w: unknown agent api transport %q", ErrAgentAPIUnavailable, transport)
	}
	if u.Scheme != scheme {
		return "", fmt.Errorf("%w: agent api address must use %s for transport %q",
			ErrAgentAPIUnavailable, scheme, transport)
	}
	if u.Opaque != "" {
		return "", fmt.Errorf("%w: agent api address must be hierarchical", ErrAgentAPIUnavailable)
	}
	if u.User != nil {
		return "", fmt.Errorf("%w: agent api address must not carry user info", ErrAgentAPIUnavailable)
	}
	if u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return "", fmt.Errorf("%w: agent api address must not carry a query or fragment", ErrAgentAPIUnavailable)
	}
	if p := u.EscapedPath(); p != "" {
		return "", fmt.Errorf("%w: agent api address must not carry a path", ErrAgentAPIUnavailable)
	}
	host := u.Hostname()
	if host == "" {
		return "", fmt.Errorf("%w: agent api address has no host", ErrAgentAPIUnavailable)
	}
	if loopbackOnly && !isLoopbackHost(host) {
		return "", fmt.Errorf("%w: agent api address %q is not loopback", ErrAgentAPIUnavailable, host)
	}
	return scheme + "://" + u.Host, nil
}

// isLoopbackHost accepts exactly the forms the agent can bind without TLS:
// localhost, IPv4 loopback (127/8) and IPv6 loopback. A DNS name is never
// resolved: it could point elsewhere tomorrow.
func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
