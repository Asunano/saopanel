package api

// Host-based Relay-Panel (P8-4b2b). The master does not proxy a path prefix:
// each Relay-Panel is served on an independent Host/subdomain whose DNS and TLS
// are deployment input. An inbound request whose Host matches a node's
// relay_host is forwarded, whole path unchanged, to that node's public_url, so
// the secondary panel keeps its own origin root, SPA base path, cookies, CSRF
// policy, SSE and WebSocket semantics.
//
// Two consequences are deliberate:
//   - there is no /relay/{id} prefix and no master administrator gate. The
//     secondary panel runs its own login/2FA/RBAC; the master does not sit in
//     front of it as a second login.
//   - only configured relay_hosts are proxied. The target always comes from the
//     node row, never from the request, so an unknown Host cannot turn the
//     master into an open forward proxy.
//
// The Host and scheme the secondary panel sees are the relay Host and the
// master's transport, because that is the origin the browser is on. It must be
// configured with the relay Host as its canonical public URL, otherwise the
// absolute links it generates would point at its internal target instead.

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httputil"
	"net/url"
	"path"
	"strings"

	"saopanel/internal/core/nodehub"
)

// relayHostLookup resolves an inbound Host to a node. Kept separate from
// NodeLister so a lister-only fake still serves the master and simply owns no
// relay Host.
type relayHostLookup interface {
	RelayHostNode(host string) (nodehub.RelayHostNode, bool)
}

// relayHostRoute is one resolved proxy request. target is never taken from the
// request: it comes from the node row.
type relayHostRoute struct {
	nodeID     string
	relayHost  string
	target     *url.URL
	targetBase string
	secure     bool
}

type relayHostRouteKey struct{}

func relayHostRouteFrom(ctx context.Context) (*relayHostRoute, bool) {
	route, ok := ctx.Value(relayHostRouteKey{}).(*relayHostRoute)
	return route, ok
}

// relayHostFailure is a typed refusal for a Host that is configured but cannot
// be served. An unknown Host returns nil and falls through to normal routing.
type relayHostFailure struct {
	status  int
	code    string
	message string
}

type relayHostProxy struct {
	nodes    NodeLister
	logger   *slog.Logger
	clientIP func(*http.Request) string
	proxy    *httputil.ReverseProxy
}

func newRelayHostProxy(o Options) *relayHostProxy {
	logger := o.Logger
	if logger == nil {
		logger = slog.Default()
	}
	p := &relayHostProxy{nodes: o.Nodes, logger: logger, clientIP: o.clientIP}
	p.proxy = &httputil.ReverseProxy{
		Rewrite:      p.rewrite,
		ErrorHandler: p.proxyError,
		// Stream every write straight through: an SSE log tail must not wait
		// for a buffer to fill, and a proxied WebSocket is hijacked regardless.
		FlushInterval: -1,
	}
	return p
}

// relayHostMiddleware dispatches on Host before the master's own middleware
// chain, so an anonymous visitor to a Relay-Panel never meets the master's
// entrance gate, CSRF check, security headers or admin session gate. RequestID
// and Recoverer still wrap it (they are installed first in New).
func (o Options) relayHostMiddleware() func(http.Handler) http.Handler {
	p := newRelayHostProxy(o)
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if _, ok := p.nodes.(relayHostLookup); !ok || p.nodes == nil {
				next.ServeHTTP(w, r)
				return
			}
			route, failure := p.resolve(r)
			if failure != nil {
				writeError(w, failure.status, failure.code, failure.message)
				return
			}
			if route == nil {
				next.ServeHTTP(w, r)
				return
			}
			p.proxy.ServeHTTP(w, r.WithContext(context.WithValue(
				r.Context(), relayHostRouteKey{}, route)))
		})
	}
}

// resolve matches the inbound Host to a relay row and validates that the row is
// still a usable Relay-Panel. Every failure is neutral JSON; a Host that is not
// configured by any node is not an error and returns (nil, nil).
func (p *relayHostProxy) resolve(r *http.Request) (*relayHostRoute, *relayHostFailure) {
	lookup := p.nodes.(relayHostLookup)
	key := nodehub.RelayHostMatchKey(r.Host)
	if key == "" {
		return nil, nil
	}
	entry, ok := lookup.RelayHostNode(key)
	if !ok {
		return nil, nil
	}
	if !relayEntryMode(entry.EntryMode) {
		return nil, &relayHostFailure{
			http.StatusNotFound, "relay_panel_unavailable",
			"this node's entry mode is direct",
		}
	}
	target, code, message := relayPublicURL(entry.PublicURL)
	if code != "" {
		return nil, &relayHostFailure{relayFailureStatus(code), code, message}
	}
	return &relayHostRoute{
		nodeID:     entry.NodeID,
		relayHost:  entry.RelayHost,
		target:     target,
		targetBase: relayTargetBase(target),
		secure:     isHTTPS(r),
	}, nil
}

// relayFailureStatus maps a URL policy code to the HTTP status. An unusable
// configured URL is a server-side row problem (422), a missing one is simply
// not configured (404).
func relayFailureStatus(code string) int {
	if code == "invalid_public_url" {
		return http.StatusUnprocessableEntity
	}
	return http.StatusNotFound
}

// relayEntryMode treats the column default (empty) as relay, matching the
// database default and the UI's rendering rule.
func relayEntryMode(mode string) bool {
	return mode == "" || mode == nodehub.EntryModeRelay
}

// relayTargetBase is the public URL's path prefix, cleaned and without a
// trailing slash. "" means the secondary panel is served at its origin root,
// which is the expected deployment for a Host-based relay.
func relayTargetBase(u *url.URL) string {
	return strings.TrimSuffix(path.Clean("/"+u.Path), "/")
}

// relayUpstreamPath maps the inbound path onto the target's base path. Both
// sides are cleaned first, so /../x cannot escape a secondary panel that is
// deployed under a path prefix; no /relay prefix is added or removed.
func relayUpstreamPath(targetBase, inbound string) string {
	cleaned := path.Clean("/" + inbound)
	if cleaned == "/" {
		if targetBase == "" {
			return "/"
		}
		return targetBase + "/"
	}
	return targetBase + cleaned
}

func (p *relayHostProxy) rewrite(pr *httputil.ProxyRequest) {
	route, ok := relayHostRouteFrom(pr.In.Context())
	if !ok {
		return
	}
	pr.Out.URL.Scheme = route.target.Scheme
	pr.Out.URL.Host = route.target.Host
	pr.Out.URL.Path = relayUpstreamPath(route.targetBase, pr.In.URL.Path)
	pr.Out.URL.RawPath = ""
	// Unparsable query strings are dropped before Rewrite; copy the original
	// so the secondary panel sees exactly the query the browser sent.
	pr.Out.URL.RawQuery = pr.In.URL.RawQuery

	// The browser's origin is the relay Host, so that is the authority the
	// secondary panel must see: it builds its CSRF/cookie/SPA URLs from it.
	pr.Out.Host = pr.In.Host
	pr.Out.Header.Set("X-Forwarded-For", p.clientIP(pr.In))
	pr.Out.Header.Set("X-Forwarded-Host", pr.In.Host)
	pr.Out.Header.Set("X-Forwarded-Proto", relayProto(route.secure))
	pr.Out.Header.Del("X-Forwarded-Prefix")
	// Authorization and every cookie travel unchanged: they belong to the
	// secondary panel's own origin, and the master is not their destination.
}

func relayProto(secure bool) string {
	if secure {
		return "https"
	}
	return "http"
}

func (p *relayHostProxy) proxyError(w http.ResponseWriter, r *http.Request, err error) {
	node := ""
	if route, ok := relayHostRouteFrom(r.Context()); ok {
		node = route.nodeID
	}
	p.logger.Warn("relay-panel: upstream failed", "node", node,
		"host", r.Host, "path", r.URL.Path, "err", err)
	writeError(w, http.StatusBadGateway, "relay_panel_unreachable",
		"the secondary panel did not answer")
}
