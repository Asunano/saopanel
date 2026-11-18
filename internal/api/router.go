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
)

// Pinger is the minimal store surface /api/health needs.
type Pinger interface {
	Ping(ctx context.Context) error
}

// Options is the fixed dependency set of the HTTP layer.
type Options struct {
	Logger  *slog.Logger
	Version string
	Commit  string
	DataDir string
	DB      Pinger
	Started time.Time
}

// New builds the root handler. M0-1 exposes only /api/health; module routes
// are mounted from the registry in M0-2.
func New(o Options) http.Handler {
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	if o.Started.IsZero() {
		o.Started = time.Now()
	}

	r := chi.NewRouter()
	r.Use(middleware.Recoverer) // per-request recover: one panic never kills the panel
	r.Use(requestLogger(o.Logger))
	r.Use(securityHeaders)

	r.Route("/api", func(r chi.Router) {
		r.Get("/health", o.handleHealth)
	})

	r.NotFound(notFound)
	r.MethodNotAllowed(methodNotAllowed)
	return r
}
