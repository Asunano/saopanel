package nodehub

// The agent API address is self-reported in a Hello, so it is validated before
// the panel will ever proxy to it.

import (
	"net"
	"net/url"
	"strings"
)

// isLoopbackAPIHost accepts localhost and every loopback literal. A DNS name is
// not resolved: it could point elsewhere tomorrow.
func isLoopbackAPIHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// isWildcardAPIHost rejects 0.0.0.0/[::]. A wildcard bind is not a dialable
// origin; the agent must advertise a concrete address instead.
func isWildcardAPIHost(host string) bool {
	ip := net.ParseIP(host)
	return ip != nil && ip.IsUnspecified()
}

// NormalizeAPIAddr validates the self-reported agent API origin. Two shapes are
// accepted, both without userinfo, path, query or fragment:
//
//   - http:// on a loopback host: the only unencrypted transport, and local by
//     construction;
//   - https:// on any host: the P8-5 mTLS data plane. The address is still not
//     trusted beyond being an origin; authentication is the client certificate
//     plus the agent's bearer token.
//
// Plain http:// to a routable host is refused: a Hello field must never make
// the panel send a credential in clear text.
func NormalizeAPIAddr(raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", false
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "", false
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return "", false
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", false
	}
	if u.Path != "" && u.Path != "/" {
		return "", false
	}
	host := u.Hostname()
	if host == "" || isWildcardAPIHost(host) {
		return "", false
	}
	if u.Scheme == "http" && !isLoopbackAPIHost(host) {
		return "", false
	}
	return u.Scheme + "://" + u.Host, true
}
