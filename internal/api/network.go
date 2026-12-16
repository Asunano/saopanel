package api

import (
	"context"
	"net/http"
	"net/netip"
	"strings"

	"saopanel/internal/config"
)

type trustedProxyKey struct{}

// ipExemptPaths are reachable from any source even with a non-empty
// security.allowed_ips: the liveness probes keep a monitor honest, and /agent
// plus /agent/tunnel are the node's outbound channels.
func ipExemptPath(path string) bool {
	switch path {
	case "/healthz", "/api/health", "/agent", "/agent/tunnel":
		return true
	default:
		return false
	}
}

// ipAllowlist is a source-address gate in front of the entrance. It is not an
// authentication mechanism; it is the "only these networks may see the panel"
// control from panel.yaml.
func (o Options) ipAllowlist(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// isHTTPS needs the same proxy decision as the source allowlist. Attach
		// it once per request so every cookie issuer (session, gate, phpMyAdmin)
		// applies the same trusted_proxies policy without re-parsing it.
		trusted := o.isTrustedProxy(r.RemoteAddr)
		r = r.WithContext(context.WithValue(r.Context(), trustedProxyKey{}, trusted))

		if ipExemptPath(r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}
		if o.networkErr != nil {
			writeError(w, http.StatusServiceUnavailable, "config_invalid",
				"panel network policy is invalid; fix security.allowed_ips and restart")
			return
		}
		if o.network != nil && o.network.Restricted() && !o.network.Allowed(o.clientAddr(r)) {
			writeError(w, http.StatusForbidden, "ip_not_allowed", "source address is not allowed")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// isTrustedProxy reports whether remoteAddr is in the effective
// security.trusted_proxies set. NormalizeIPList keeps the parsing and default
// semantics in lockstep with config.NewNetworkPolicy: nil means loopback only,
// an explicit empty list trusts nobody, and malformed entries fail closed.
func (o Options) isTrustedProxy(remoteAddr string) bool {
	if o.networkErr != nil {
		return false
	}
	remote, ok := parseRemoteIP(remoteAddr)
	if !ok {
		return false
	}
	trusted := o.TrustedProxies
	if trusted == nil {
		trusted = config.DefaultTrustedProxies()
	}
	normalized, err := config.NormalizeIPList("security.trusted_proxies", trusted)
	if err != nil {
		return false
	}
	for _, raw := range normalized {
		prefix, err := netip.ParsePrefix(raw)
		if err != nil {
			return false
		}
		if prefix.Contains(remote) {
			return true
		}
	}
	return false
}

func parseRemoteIP(raw string) (netip.Addr, bool) {
	raw = strings.TrimSpace(raw)
	if addrPort, err := netip.ParseAddrPort(raw); err == nil {
		return addrPort.Addr().Unmap(), true
	}
	if addr, err := netip.ParseAddr(strings.Trim(raw, "[]")); err == nil {
		return addr.Unmap(), true
	}
	return netip.Addr{}, false
}

func isLoopbackRemote(remoteAddr string) bool {
	addr, ok := parseRemoteIP(remoteAddr)
	return ok && addr.IsLoopback()
}

func (o Options) clientAddr(r *http.Request) netip.Addr {
	if o.network != nil {
		return o.network.ClientAddr(r.RemoteAddr, r.Header.Values("X-Forwarded-For"))
	}
	addr, _ := netip.ParseAddrPort(r.RemoteAddr)
	return addr.Addr().Unmap()
}

func (o Options) clientIP(r *http.Request) string {
	addr := o.clientAddr(r)
	if !addr.IsValid() {
		return ""
	}
	return addr.String()
}
