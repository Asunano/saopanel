// Package api is the transport layer: authentication, request parsing,
// response envelopes, SSE. It carries no business logic and must never import
// internal/modules — every call goes through the registry/invoke path.
package api

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"saopanel/internal/core/invoke"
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
	Started time.Time
}

// New builds the root handler. M0-2 exposes /api/health and /api/invoke; module
// pages are mounted from the registry in M0-4.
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
	r.Use(requestLogger(o.Logger))
	r.Use(securityHeaders)

	r.Route("/api", func(r chi.Router) {
		r.Get("/health", o.handleHealth)
		r.Post("/invoke", o.handleInvoke)
	})

	r.NotFound(notFound)
	r.MethodNotAllowed(methodNotAllowed)
	return r
}
