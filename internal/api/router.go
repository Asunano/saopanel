// Package api is the transport layer: authentication, request parsing,
// response envelopes, SSE. It carries no business logic and must never import
// internal/modules — every call goes through the registry/invoke path.
package api

import (
	"context"
	"log/slog"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"saopanel/internal/auth"
	"saopanel/internal/config"
	"saopanel/internal/core/approval"
	"saopanel/internal/core/dbpassword"
	"saopanel/internal/core/dockerregistry"
	"saopanel/internal/core/invoke"
	"saopanel/internal/core/sse"
	"saopanel/internal/core/sshtargets"
	"saopanel/pkg/tool"
)

// Pinger is the minimal store surface /api/health needs.
type Pinger interface {
	Ping(ctx context.Context) error
}

// Invoker executes a tool call. Implemented by invoke.Dispatcher; kept as an
// interface so the transport never depends on the dispatcher's internals.
type Invoker interface {
	Invoke(ctx context.Context, req invoke.Request) (invoke.Envelope, int)
}

// Options is the fixed dependency set of the HTTP layer.
type Options struct {
	Logger  *slog.Logger
	Version string
	Commit  string
	DataDir string
	DB      Pinger
	// DBPasswords is the panel's encrypted store of database passwords it
	// created. Nil answers 503 on reveal; writes still work and simply cannot be
	// revealed later.
	DBPasswords *dbpassword.Store
	Invoker     Invoker
	Nodes       NodeLister
	Modules     ModuleLister
	Auth        Auth
	Limiter     *auth.Limiter
	// Require2FAOnPublic is the effective public-bind policy: a non-loopback
	// listener with security.require_2fa_on_public (the default) turned on.
	// It is computed at startup so the transport never re-implements the
	// address rules.
	Require2FAOnPublic bool
	// AllowedIPs restricts panel access. Empty means no restriction; loopback
	// is always allowed. TrustedProxies controls whether X-Forwarded-For may
	// name the client. Both are raw config strings, parsed once in New.
	AllowedIPs     []string
	TrustedProxies []string
	// DevMode disables authentication. Only a `-tags dev` build can set it.
	DevMode bool
	// Agent handles the /agent WebSocket upgrade (the node hub).
	Agent http.Handler
	// Tunnel handles the /agent/tunnel WebSocket upgrade (P8-3 data plane).
	// Nil answers 503; no caller reaches it without an authenticated nct_.
	Tunnel http.Handler
	// Gate is the one-time entrance (06 §3.2.1). Nil disables it entirely,
	// which is what the router tests and `-dev` builds want.
	ClientKeys ClientKeySource
	Gate       Entrance
	// Streams bounds the SSE connections (01 §1.7).
	Streams *sse.Hub
	// Approvals is the human gate for write tools; nil answers 503.
	Approvals ApprovalService
	// BFF proxies node-scoped reads to the agent's loopback API. Nil answers
	// 503: a panel without it must not pretend the node is offline.
	BFF InventoryBFF
	// Docker is the panel policy the v1 Docker routes must resolve, copied from
	// the module's configuration at startup. Nil is treated as disabled, so a
	// wiring mistake closes the surface instead of opening it.
	Docker *DockerPolicy
	// Registries is the panel-owned private registry catalogue (P10 T3). It is
	// panel state, not agent state: nil answers 503 without touching a node.
	Registries *dockerregistry.Store
	// SSH serves external SSH targets. They are not nodes: the panel dials
	// them itself, so the service lives in the panel process. Nil answers 503.
	SSH *sshtargets.Service
	// PHPMyAdminURL overrides the loopback phpMyAdmin vhost. An empty value
	// uses the app package's 127.0.0.1:8081; tests point it at an httptest
	// server. Only loopback targets are accepted.
	PHPMyAdminURL string
	// SPA serves the embedded UI (index.html fallback included).
	SPA     http.Handler
	Started time.Time
	// Activity, when non-nil, receives the unix-nano time of the last request
	// that is not a health probe. The Tiny profile uses it for the idle heap
	// release in 01 §1.2 row 9; liveness probes must not count as activity or
	// a monitored box would never be idle.
	Activity *atomic.Int64
	// PanelTLS reports the optional HTTPS listener. A nil provider omits the
	// field; startup passes a live snapshot even when the feature is off.
	PanelTLS PanelTLSStatusFunc
	// PanelListen is the configured host:port the panel serves on. The firewall
	// BFF reads only its port to guard the panel itself across a scheduled
	// change; an unparsable or empty value falls back to 22/80/443.
	PanelListen string
	// PanelID is the configured panel.id (P8-4). A forced writer-lease takeover
	// names this identity as the new holder, never a client-supplied one. An
	// empty value is a wiring bug: the force handler refuses it instead of
	// leasing under an empty holder.
	PanelID string
	// OverviewTimeout bounds the master's read-only pull from a direct node's
	// secondary panel. Zero keeps the 5s default; tests shorten it to prove the
	// timeout mapping without a slow case.
	OverviewTimeout time.Duration
	// network is built from AllowedIPs/TrustedProxies. networkErr is a
	// fail-closed state: startup config validation should make it impossible,
	// but a directly constructed Options must not silently become unrestricted.
	network    *config.NetworkPolicy
	networkErr error
	// requestLimits is the panel-wide per-IP token bucket. It is created in
	// New; tests may inject one to make refill timing deterministic.
	requestLimits *requestLimiter
}

// New builds the root handler. M0-3 exposes /api/health, /api/nodes,
// /api/invoke and the /agent WebSocket; module pages are mounted from the
// registry in M0-4.
func New(o Options) http.Handler {
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	if o.Started.IsZero() {
		o.Started = time.Now()
	}
	o.network, o.networkErr = config.NewNetworkPolicy(o.AllowedIPs, o.TrustedProxies)
	if o.networkErr != nil {
		o.Logger.Error("invalid panel network policy", "err", o.networkErr)
	}
	if o.requestLimits == nil {
		o.requestLimits = newRequestLimiter()
	}

	r := chi.NewRouter()
	// RequestID/Recoverer wrap everything. Host-based Relay-Panel sits before
	// every master middleware: a visitor to a secondary panel's subdomain must
	// get that panel's own login page, not the master entrance gate/CSRF/
	// security headers. Unknown Hosts fall through unchanged.
	r.Use(middleware.RequestID, middleware.Recoverer, o.relayHostMiddleware())
	r.Use(securityHeaders)
	// The access log sits outside the gate so a 404 at the door is recorded
	// (with the entrance segment scrubbed); activity sits inside it so a
	// scanner hammering "/" cannot keep the Tiny heap from being released.
	r.Use(requestLogger(o.Logger, o.Gate))
	r.Use(o.ipAllowlist)
	r.Use(o.rateLimitMiddleware)
	r.Use(o.gateMiddleware)
	r.Use(o.csrfMiddleware)
	if o.Activity != nil {
		r.Use(trackActivity(o.Activity))
	}

	// 06 §3.3 step 9 polls /healthz: a liveness probe must not need a gate
	// cookie, a session, or a login.
	r.Get("/healthz", o.handleHealth)
	mountAPI(r, o)
	// External MCP clients use the top-level endpoint; it shares the AI
	// module's JSON-RPC handler and approval service, but the router never
	// imports modules.
	r.HandleFunc("/mcp", o.handleRootMCP)

	// Agents dial out to these endpoints; the token is the only credential.
	// /agent is the control link and /agent/tunnel the data plane (P8-3).
	r.Get("/agent", o.handleAgent)
	r.Get("/agent/tunnel", o.handleTunnel)

	mountFrontProxies(r, o)

	// Everything else is the SPA. A path under /api never falls through to it:
	// an unknown endpoint must be a JSON 404, not an HTML page.
	if o.SPA != nil {
		r.Handle("/*", spaOrJSON(o.SPA))
	} else {
		r.NotFound(notFound)
	}
	return r
}

// mountFrontProxies registers the forwarder that is neither the API nor the
// SPA. phpMyAdmin is a loopback-only vhost from the app store: the panel is its
// authenticated front door and strips /phpmyadmin before proxying, so the
// database login page is never exposed directly.
//
// Relay-Panel is not here: P8-4b2b dispatches it on Host before the master's
// middleware chain (relayHostMiddleware), because a subdomain entry must not
// carry the master's session/CSRF/gate semantics. The old /relay/{nodeID}/
// path proxy is retired and answers 404.
func mountFrontProxies(r chi.Router, o Options) {
	mountPHPMyAdmin(r, o)
	mountRelayPathRetired(r)
	mountRetiredPageRoutes(r)
}

// mountRelayPathRetired keeps a stale bookmark from falling through to the SPA
// with a confusing HTML page. It never proxies: Host-based Relay-Panel is the
// only relay entry.
func mountRelayPathRetired(r chi.Router) {
	h := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		writeError(w, http.StatusNotFound, "relay_path_proxy_removed",
			"Relay-Panel now uses an independent Host; use https://<relay_host>/")
	})
	r.Handle("/relay", h)
	r.Handle("/relay/*", h)
}

// mountRetiredPageRoutes answers 404 for a page the panel no longer has. Without
// this the SPA fallback returns index.html and the client-side catch-all
// redirects to the home page, which hides the removal instead of reporting it.
func mountRetiredPageRoutes(r chi.Router) {
	h := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		writeError(w, http.StatusNotFound, "page_removed",
			"this page has been removed; use the sidebar")
	})
	r.Handle("/takeover", h)
	r.Handle("/takeover/*", h)
}

// withApprovalActor carries the authenticated principal (name, role, and the
// API-key scopes) into a module handler. Approval rows and module-level role
// gates read it; it is never filled from a request body.
func withApprovalActor(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if u, ok := UserFrom(r.Context()); ok && u.Username != "" {
			ctx := approval.WithPrincipal(r.Context(), approval.Principal{
				Actor: u.Username, Role: u.Role, APIKey: u.APIKey, Scopes: u.Scopes,
			})
			r = r.WithContext(ctx)
		}
		h.ServeHTTP(w, r)
	})
}

// mountAPI keeps the route table in one place, separate from the middleware
// chain: a reader can answer "what does /api expose" without scrolling.
func mountAPI(r chi.Router, o Options) {
	r.Route("/api", func(r chi.Router) {
		// Public: liveness and the three auth entry points. Everything else
		// needs a session.
		r.Get("/health", o.handleHealth)
		r.Get("/auth/session", o.handleSession)
		r.Post("/auth/setup", o.handleSetup)
		r.Post("/auth/login", o.handleLogin)
		r.Post("/auth/login/2fa", o.handleLoginSecondFactor)
		r.Post("/auth/logout", o.handleLogout)
		// Token reset is intentionally outside requireAuth (the user cannot log
		// in) and outside CSRF: the token in the body is the credential, not a
		// cookie. The entrance form is the second, gate-native path.
		r.Post("/auth/password/reset", o.handleResetWithToken)

		r.Group(func(r chi.Router) {
			r.Use(o.requireAuth)
			mountNodes(r, o)
			r.Get("/modules", o.handleModules)
			r.Post("/invoke", o.handleInvoke)
			r.Post("/nodes/{id}/invoke", o.handleNodeInvoke)
			r.Get("/nodes/{id}/inventory", o.handleNodeInventory)
			mountAgentUploadRoutes(r, o)
			mountAgentReadRoutes(r, o)      // P2a node file/log reads proxy to the agent
			mountInstallTasks(r, o)         // panel installer/upgrader history (state/install-tasks)
			mountSSHTargetRoutes(r, o)      // P9-4 external SSH targets and their terminal
			mountDockerRegistryRoutes(r, o) // P10 T3 panel-owned registry catalogue
			mountApprovals(r, o)
			mountModuleHandlers(r, o)
			r.Get("/stream/metrics", o.handleStreamMetrics)

			// Entrance settings (06 §3.2.1). The path is read-only here; only
			// reset changes it, and that is the one call that bumps the epoch.
			r.With(o.requireAdminSession).Get("/security/entrance", o.handleEntranceGet)
			r.With(o.requireAdminSession).Put("/security/entrance", o.handleEntrancePut)
			r.With(o.requireAdminSession).Post("/security/entrance/reset", o.handleEntranceReset)

			mountAccountRoutes(r, o)

			// Multi-user accounts and script API keys (v1.x). Every route is
			// administrator-only: an operator cannot mint a stronger identity.
			r.With(o.requireAdminSession).Get("/auth/users", o.handleListUsers)
			r.With(o.requireAdminSession).Post("/auth/users", o.handleCreateUser)
			r.With(o.requireAdminSession).Patch("/auth/users/{id}", o.handleUpdateUser)
			r.With(o.requireAdminSession).Delete("/auth/users/{id}", o.handleDeleteUser)
			r.With(o.requireAdminSession).Post("/auth/users/{id}/password", o.handleResetUserPassword)
			r.With(o.requireAdminSession).Post("/auth/users/{id}/password-reset-token", o.handleIssuePasswordResetToken)
			r.With(o.requireAdminSession).Get("/auth/api-keys", o.handleListAPIKeys)
			r.With(o.requireAdminSession).Post("/auth/api-keys", o.handleCreateAPIKey)
			r.With(o.requireAdminSession).Delete("/auth/api-keys/{id}", o.handleRevokeAPIKey)
		})

		r.NotFound(notFound)
		r.MethodNotAllowed(methodNotAllowed)
	})
}

// mountModuleHandlers mounts each module's streaming handler under
// /api/<module>/. The router never imports a module: the registry hands over
// plain http.Handlers, and a disabled module contributes none.
func mountModuleHandlers(r chi.Router, o Options) {
	hp, ok := o.Modules.(interface {
		HTTPHandlers() map[string]http.Handler
	})
	if !ok {
		return
	}
	for name, h := range hp.HTTPHandlers() {
		// chi Mount only rewrites the path for chi sub-routers. A module's
		// plain http.ServeMux would still see "/api/docker/status" and answer
		// 404 on its own patterns ("GET /status"), so strip the mount prefix
		// before handing the request over.
		// The actor travels with the mount: a module may not import this
		// package, so this is the only place that knows both the session and
		// the module handler. Without it an approval minted by a module says
		// "panel" instead of the signed-in administrator.
		mounted := o.moduleHTTPGate(name, withApprovalActor(h))
		r.Mount("/"+name, http.StripPrefix("/api/"+name, mounted))
	}
}

// Modules whose HTTP write surface stays administrator-only even for an
// operator. Most modules already hardcode this; centralising it here also
// covers modules whose handler trusts "authenticated" alone. Only modules that
// still exist belong here: a P7 deletion removes both the module and its entry,
// so this map cannot silently keep gating a mount nobody serves.
var moduleAdminWrites = map[string]bool{
	"ai": true, "security": true, "docker": true,
	"monitor": true, "terminal": true,
}

// Modules that are administrator-session-only for every method. AI turns run
// tools with the in-process principal, so an operator must not reach the chat
// at all until role is threaded through the loop.
var moduleAdminOnly = map[string]bool{"ai": true, "settings": true}

// moduleHTTPGate is the one place that knows a module's HTTP method risk. It
// is deliberately conservative: a viewer never writes, a non-destructive key
// never writes over HTTP, and system-critical modules stay admin-only.
func (o Options) moduleHTTPGate(module string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, ok := UserFrom(r.Context())
		if !ok {
			next.ServeHTTP(w, r)
			return
		}
		if moduleAdminOnly[module] {
			if !auth.IsAdmin(u.Role) || u.APIKey {
				writeError(w, http.StatusForbidden, "admin_required",
					"this module requires an interactive administrator session")
				return
			}
			next.ServeHTTP(w, r)
			return
		}
		switch r.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
			next.ServeHTTP(w, r)
			return
		}
		if !auth.Can(u.Role, tool.RiskWrite) {
			writeError(w, http.StatusForbidden, "permission_denied",
				"this role may not modify the module")
			return
		}
		if u.APIKey && !auth.AllowsDestructive(u.Scopes) {
			writeError(w, http.StatusForbidden, "permission_denied",
				"this api key may not write module HTTP endpoints without the destructive scope")
			return
		}
		if moduleAdminWrites[module] && !auth.IsAdmin(u.Role) {
			writeError(w, http.StatusForbidden, "admin_required",
				"administrator role required for this module")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// spaOrJSON sends non-API paths to the SPA and keeps /api honest.
func spaOrJSON(spa http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") || r.URL.Path == "/agent" {
			notFound(w, r)
			return
		}
		spa.ServeHTTP(w, r)
	})
}
