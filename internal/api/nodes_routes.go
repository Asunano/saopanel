package api

import "github.com/go-chi/chi/v5"

// mountNodeRoutes owns the /api/nodes surface. GET is available to every
// signed-in user; every mutation is administrator-session only and reaches the
// existing CSRF middleware through the normal router chain.
func mountNodeRoutes(r chi.Router, o Options) {
	r.Get("/nodes", o.handleNodes)
	r.With(o.requireAdminSession).Post("/nodes", o.handleNodeCreate)
	r.With(o.requireAdminSession).Put("/nodes/home", o.handleNodeHome)
	r.With(o.requireAdminSession).Get("/nodes/{id}/overview", o.handleNodeOverview)
	r.With(o.requireAdminSession).Put("/nodes/{id}/entry-mode", o.handleNodeEntryMode)
	r.With(o.requireAdminSession).Put("/nodes/{id}/api-transport", o.handleNodeAPITransport)
	r.With(o.requireAdminSession).Put("/nodes/{id}/control-anchor", o.handleNodeControlAnchor)
	r.With(o.requireAdminSession).Post("/nodes/{id}/writer-lease/force", o.handleNodeWriterLeaseForce)
	r.With(o.requireAdminSession).Delete("/nodes/{id}", o.handleNodeDelete)
}
