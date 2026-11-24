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
	"saopanel/internal/core/approval"
	"saopanel/internal/core/invoke"
	"saopanel/internal/core/sse"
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
	// SPA serves the embedded UI (index.html fallback included).
	SPA     http.Handler
	Started time.Time
	// Activity, when non-nil, receives the unix-nano time of the last request
	// that is not a health probe. The Tiny profile uses it for the idle heap
	// release in 01 §1.2 row 9; liveness probes must not count as activity or
	// a monitored box would never be idle.
	Activity *atomic.Int64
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

	r := chi.NewRouter()
	r.Use(middleware.RequestID)
	r.Use(middleware.Recoverer) // per-request recover: one panic never kills the panel
	r.Use(securityHeaders)
	// The access log sits outside the gate so a 404 at the door is recorded
	// (with the entrance segment scrubbed); activity sits inside it so a
	// scanner hammering "/" cannot keep the Tiny heap from being released.
	r.Use(requestLogger(o.Logger, o.Gate))
	r.Use(o.gateMiddleware)
	if o.Activity != nil {
		r.Use(trackActivity(o.Activity))
	}

	// 06 §3.3 step 9 polls /healthz: a liveness probe must not need a gate
	// cookie, a session, or a login.
	r.Get("/healthz", o.handleHealth)
	mountAPI(r, o)

	// Agents dial out to this endpoint; the token is the only credential.
	r.Get("/agent", o.handleAgent)

	// Everything else is the SPA. A path under /api never falls through to it:
	// an unknown endpoint must be a JSON 404, not an HTML page.
	if o.SPA != nil {
		r.Handle("/*", spaOrJSON(o.SPA))
	} else {
		r.NotFound(notFound)
	}
	return r
}

// withApprovalActor carries the session's name into a module handler, where
// approval.ActorFrom reads it for the audit row.
func withApprovalActor(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if u, ok := UserFrom(r.Context()); ok && u.Username != "" {
			ctx := approval.WithActor(r.Context(), u.Username)
			r = r.WithContext(approval.WithRole(ctx, u.Role))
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
		r.Post("/auth/logout", o.handleLogout)

		r.Group(func(r chi.Router) {
			r.Use(o.requireAuth)
			r.Get("/nodes", o.handleNodes)
			r.Get("/modules", o.handleModules)
			r.Post("/invoke", o.handleInvoke)
			mountApprovals(r, o)
			mountModuleHandlers(r, o)
			mountJobs(r, o)
			r.Get("/stream/metrics", o.handleStreamMetrics)

			// Entrance settings (06 §3.2.1). The path is read-only here; only
			// reset changes it, and that is the one call that bumps the epoch.
			r.Get("/security/entrance", o.handleEntranceGet)
			r.Put("/security/entrance", o.handleEntrancePut)
			r.Post("/security/entrance/reset", o.handleEntranceReset)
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
		r.Mount("/"+name, http.StripPrefix("/api/"+name, withApprovalActor(h)))
	}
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
