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
	"saopanel/internal/core/invoke"
	"saopanel/internal/core/sse"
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
	Invoker Invoker
	Nodes   NodeLister
	Modules ModuleLister
	Auth    Auth
	Limiter *auth.Limiter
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
	// Gate is the one-time entrance (06 §3.2.1). Nil disables it entirely,
	// which is what the router tests and `-dev` builds want.
	Gate Entrance
	// Jobs is the job runtime; nil answers 503 instead of pretending to queue.
	Jobs JobService
	// Streams bounds the SSE connections (01 §1.7).
	Streams *sse.Hub
	// Approvals is the human gate for write tools; nil answers 503.
	Approvals ApprovalService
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
	r.Use(middleware.RequestID)
	r.Use(middleware.Recoverer) // per-request recover: one panic never kills the panel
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

	// Agents dial out to this endpoint; the token is the only credential.
	r.Get("/agent", o.handleAgent)

	// phpMyAdmin is a loopback-only vhost from the app store. The panel is the
	// authenticated front door: it strips /phpmyadmin before proxying, so the
	// database login page and its cookies never need to be exposed directly.
	mountPHPMyAdmin(r, o)

	// Everything else is the SPA. A path under /api never falls through to it:
	// an unknown endpoint must be a JSON 404, not an HTML page.
	if o.SPA != nil {
		r.Handle("/*", spaOrJSON(o.SPA))
	} else {
		r.NotFound(notFound)
	}
	return r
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

		r.Group(func(r chi.Router) {
			r.Use(o.requireAuth)
			r.Get("/nodes", o.handleNodes)
			r.Get("/modules", o.handleModules)
			r.Post("/invoke", o.handleInvoke)
			r.Post("/nodes/{id}/invoke", o.handleNodeInvoke)
			mountApprovals(r, o)
			mountModuleHandlers(r, o)
			mountJobs(r, o)
			r.Get("/stream/metrics", o.handleStreamMetrics)

			// Entrance settings (06 §3.2.1). The path is read-only here; only
			// reset changes it, and that is the one call that bumps the epoch.
			r.With(o.requireAdminSession).Get("/security/entrance", o.handleEntranceGet)
			r.With(o.requireAdminSession).Put("/security/entrance", o.handleEntrancePut)
			r.With(o.requireAdminSession).Post("/security/entrance/reset", o.handleEntranceReset)

			// Per-account TOTP. Every signed-in human may manage its own
			// factor, including viewer/operator accounts; an API key may not.
			// A restricted session may reach exactly these routes.
			r.With(o.requireInteractiveSession).Get("/auth/2fa/status", o.handleTOTPStatus)
			r.With(o.requireInteractiveSession).Post("/auth/2fa/setup", o.handleTOTPSetup)
			r.With(o.requireInteractiveSession).Post("/auth/2fa/enable", o.handleTOTPEnable)
			r.With(o.requireInteractiveSession).Post("/auth/2fa/disable", o.handleTOTPDisable)
			r.With(o.requireInteractiveSession).Post("/auth/2fa/recovery-codes", o.handleRegenerateRecoveryCodes)

			// Device inventory for the signed-in administrator. The public id
			// is opaque and unrelated to the cookie (0031).
			r.With(o.requireAdminSession).Get("/auth/sessions", o.handleListSessions)
			r.With(o.requireAdminSession).Delete("/auth/sessions/{id}", o.handleRevokeSession)

			// Multi-user accounts and script API keys (v1.x). Every route is
			// administrator-only: an operator cannot mint a stronger identity.
			r.With(o.requireAdminSession).Get("/auth/users", o.handleListUsers)
			r.With(o.requireAdminSession).Post("/auth/users", o.handleCreateUser)
			r.With(o.requireAdminSession).Patch("/auth/users/{id}", o.handleUpdateUser)
			r.With(o.requireAdminSession).Delete("/auth/users/{id}", o.handleDeleteUser)
			r.With(o.requireAdminSession).Post("/auth/users/{id}/password", o.handleResetUserPassword)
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
		// plain http.ServeMux would still see "/api/file/upload" and answer
		// 404 on its own patterns ("POST /upload"), so strip the mount prefix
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
// covers site/appstore/cron, which used to trust "authenticated" alone.
var moduleAdminWrites = map[string]bool{
	"ai": true, "appstore": true, "cron": true, "site": true,
	"file": true, "database": true, "security": true, "docker": true,
	"monitor": true, "redis": true, "system": true, "takeover": true,
	"terminal": true, "logs": true,
}

// Modules that are administrator-session-only for every method. AI turns run
// tools with the in-process principal, so an operator must not reach the chat
// at all until role is threaded through the loop.
var moduleAdminOnly = map[string]bool{"ai": true, "settings": true}

// Interactive-only writes: a script key must not run shell tasks or rewrite
// panel.yaml, even with the destructive scope.
var moduleInteractiveWrites = map[string]bool{"cron": true, "settings": true}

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
		if moduleInteractiveWrites[module] && u.APIKey {
			writeError(w, http.StatusForbidden, "session_required",
				"this module requires an interactive administrator session")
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
