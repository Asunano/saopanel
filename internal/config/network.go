package config

import (
	"fmt"
	"net/netip"
	"strings"
)

var defaultTrustedProxies = []string{"127.0.0.1/32", "::1/128"}

// DefaultTrustedProxies returns the proxy set used when
// security.trusted_proxies is absent. A loopback reverse proxy is the only
// peer the panel trusts by default; an explicit empty list disables
// X-Forwarded-For handling entirely.
func DefaultTrustedProxies() []string {
	return append([]string{}, defaultTrustedProxies...)
}

// NetworkPolicy is the parsed form of security.allowed_ips and
// security.trusted_proxies. It is immutable after construction and safe for
// concurrent use.
type NetworkPolicy struct {
	allowed  []netip.Prefix
	trusted  []netip.Prefix
	restrict bool
}

// NewNetworkPolicy validates and canonicalises both lists.
//
// An empty allowed list means "do not restrict" (the default). A nil trusted
// list means "trust loopback" (the documented default); an explicitly empty
// trusted list means "trust no proxy", which makes every X-Forwarded-For
// header untrusted.
func NewNetworkPolicy(allowed, trusted []string) (*NetworkPolicy, error) {
	allowedPrefixes, err := parseIPList("security.allowed_ips", allowed, false)
	if err != nil {
		return nil, err
	}
	trustedPrefixes, err := parseIPList("security.trusted_proxies", trusted, true)
	if err != nil {
		return nil, err
	}
	return &NetworkPolicy{
		allowed:  allowedPrefixes,
		trusted:  trustedPrefixes,
		restrict: len(allowedPrefixes) > 0,
	}, nil
}

// Allowed reports whether addr may reach the panel. Loopback is always
// allowed, even when an operator mistakenly removes it from allowed_ips; that
// is the rescue path that keeps a broken remote address from locking everyone
// out.
func (p *NetworkPolicy) Allowed(addr netip.Addr) bool {
	if p == nil {
		return true
	}
	if !addr.IsValid() {
		return !p.restrict
	}
	addr = addr.Unmap()
	if addr.IsLoopback() || !p.restrict {
		return true
	}
	for _, prefix := range p.allowed {
		if prefix.Contains(addr) {
			return true
		}
	}
	return false
}

// Restricted reports whether the allowed list is non-empty.
func (p *NetworkPolicy) Restricted() bool { return p != nil && p.restrict }

// ClientAddr resolves the request source. The socket address wins unless it is
// a trusted proxy and X-Forwarded-For is present; the header is then walked
// right-to-left so an attacker cannot prepend a fake address.
//
// A malformed forwarded chain returns the zero Addr. Callers must treat that
// as "unknown": the allowlist denies it, and the login limiter groups it under
// one bucket rather than silently trusting the socket address of a proxy.
func (p *NetworkPolicy) ClientAddr(remoteAddr string, forwarded []string) netip.Addr {
	remote := parseRemoteAddr(remoteAddr)
	if p == nil || !p.isTrusted(remote) {
		return remote
	}
	hops, ok := parseForwarded(forwarded)
	if !ok {
		return netip.Addr{}
	}
	if len(hops) == 0 {
		return remote
	}
	for i := len(hops) - 1; i >= 0; i-- {
		if !p.isTrusted(hops[i]) {
			return hops[i]
		}
	}
	// Every hop was a trusted proxy. The leftmost value is the original
	// client as reported by the first trusted hop.
	return hops[0]
}

// ClientIP is the string form used by audit records and login throttling.
func (p *NetworkPolicy) ClientIP(remoteAddr string, forwarded []string) string {
	addr := p.ClientAddr(remoteAddr, forwarded)
	if !addr.IsValid() {
		return ""
	}
	return addr.String()
}

func (p *NetworkPolicy) isTrusted(addr netip.Addr) bool {
	if !addr.IsValid() {
		return false
	}
	addr = addr.Unmap()
	for _, prefix := range p.trusted {
		if prefix.Contains(addr) {
			return true
		}
	}
	return false
}

// NormalizeIPList trims and canonicalises an IP/CIDR list. A nil input stays
// nil so the caller can preserve "absent means default"; an empty non-nil list
// stays an explicit empty list.
func NormalizeIPList(field string, in []string) ([]string, error) {
	if in == nil {
		return nil, nil
	}
	out := make([]string, 0, len(in))
	for _, raw := range in {
		prefix, err := parseIPOrCIDR(strings.TrimSpace(raw))
		if err != nil {
			return nil, fmt.Errorf("%s: %w", field, err)
		}
		out = append(out, prefix.String())
	}
	return out, nil
}

func parseIPList(field string, in []string, nilMeansDefault bool) ([]netip.Prefix, error) {
	if in == nil {
		if nilMeansDefault {
			in = defaultTrustedProxies
		} else {
			return nil, nil
		}
	}
	out := make([]netip.Prefix, 0, len(in))
	for _, raw := range in {
		prefix, err := parseIPOrCIDR(strings.TrimSpace(raw))
		if err != nil {
			return nil, fmt.Errorf("%s: %w", field, err)
		}
		out = append(out, prefix)
	}
	return out, nil
}

func parseIPOrCIDR(raw string) (netip.Prefix, error) {
	if raw == "" {
		return netip.Prefix{}, fmt.Errorf("empty IP or CIDR")
	}
	if strings.HasPrefix(raw, "[") && strings.HasSuffix(raw, "]") {
		raw = strings.TrimSuffix(strings.TrimPrefix(raw, "["), "]")
	}
	if strings.Contains(raw, "/") {
		prefix, err := netip.ParsePrefix(raw)
		if err != nil {
			return netip.Prefix{}, fmt.Errorf("invalid CIDR %q", raw)
		}
		if prefix.Addr().Zone() != "" {
			return netip.Prefix{}, fmt.Errorf("zone scopes are not supported in %q", raw)
		}
		return prefix.Masked(), nil
	}
	addr, err := netip.ParseAddr(raw)
	if err != nil {
		return netip.Prefix{}, fmt.Errorf("invalid IP %q", raw)
	}
	if addr.Zone() != "" {
		return netip.Prefix{}, fmt.Errorf("zone scopes are not supported in %q", raw)
	}
	addr = addr.Unmap()
	return netip.PrefixFrom(addr, addr.BitLen()), nil
}

func parseRemoteAddr(raw string) netip.Addr {
	raw = strings.TrimSpace(raw)
	if addrPort, err := netip.ParseAddrPort(raw); err == nil {
		return addrPort.Addr().Unmap()
	}
	if addr, err := netip.ParseAddr(strings.Trim(raw, "[]")); err == nil {
		return addr.Unmap()
	}
	return netip.Addr{}
}

func parseForwarded(values []string) ([]netip.Addr, bool) {
	if len(values) == 0 {
		return nil, true
	}
	raw := strings.Join(values, ",")
	parts := strings.Split(raw, ",")
	hops := make([]netip.Addr, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		addr, err := netip.ParseAddr(strings.Trim(part, "[]"))
		if err != nil {
			return nil, false
		}
		hops = append(hops, addr.Unmap())
	}
	return hops, true
}
