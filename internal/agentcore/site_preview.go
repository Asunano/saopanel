package agentcore

// P3d-4: POST /v1/sites/preview — render the configuration a save would write,
// without writing it.
//
// The body is the same SiteCreate a create accepts, and the renderer is the
// create's own (site_create.go's renderSiteCreate), so a preview and a save
// cannot disagree about defaults, templates or deployment roots. What the
// handler deliberately does not do is the rest of the six-step create: no
// sp_sites row, no version row, no site file, no `nginx -t`, no reload and no
// approval. The method is POST because it carries a body, not because it
// changes anything; a GET would invite caching of an answer that depends on
// the node's deployment paths.
//
// The agent database is not needed: the render inputs are the body and the
// SiteManager's directory options. A server without a SiteManager has no
// directories to render against, so it answers 503 sites_unavailable instead
// of guessing at another process's layout.

import (
	"net/http"

	"saopanel/internal/site"
	"saopanel/pkg/agentapi"
)

// siteRoutePreview is the collection route word. It is matched before {id} in
// api_sites.go, so "preview" is not a site id on this surface.
const siteRoutePreview = "preview"

// sitePreviewResponse is the one field a preview returns. The digest is
// deliberately absent: nothing was written, so there is no version row for a
// sha to describe, and a client must not treat a preview as a commit.
type sitePreviewResponse struct {
	Conf string `json:"conf"`
}

// sitePreviewReady is the fail-closed gate. Unlike a site write this needs no
// database and no approval layer: a preview reads the body and renders it. It
// does need the manager, because WebRoot/LogDir/CertDir/AcmeRoot are exactly
// the values the rendered file names.
func (s *APIServer) sitePreviewReady(w http.ResponseWriter, rid string) bool {
	if s.agent != nil && s.agent.site != nil {
		return true
	}
	writeAPIError(w, http.StatusServiceUnavailable, "sites_unavailable",
		"the agent site manager is not configured", rid)
	return false
}

// routeSitePreview owns POST /v1/sites/preview. POST is the only method the
// route has; everything else is the 405 that names it. The method gate runs
// before the readiness gate so a wrong verb is a method problem, not a
// capability problem.
func (s *APIServer) routeSitePreview(w http.ResponseWriter, r *http.Request, rid string) {
	if r.Method != http.MethodPost {
		writeMethodNotAllowed(w, rid, http.MethodPost)
		return
	}
	if !s.sitePreviewReady(w, rid) {
		return
	}
	s.handleSitePreview(w, r, rid)
}

// handleSitePreview normalizes, renders and returns the file. The body decoder
// and the model's error mapping are the create's, which is why the two
// endpoints cannot drift: a preview that refuses a body the create accepts
// would be a preview of nothing.
func (s *APIServer) handleSitePreview(w http.ResponseWriter, r *http.Request, rid string) {
	var req agentapi.SiteCreate
	if !decodeSiteCreateBody(w, r, rid, &req) {
		return
	}
	rec, err := site.Normalize(siteInput(req), s.agent.site.opts.WebRoot)
	if err != nil {
		writeSiteArgsError(w, rid, err)
		return
	}
	conf, _, err := s.renderSiteCreate(rec)
	if err != nil {
		writeSiteArgsError(w, rid, err)
		return
	}
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{
		OK: true, Data: sitePreviewResponse{Conf: conf}, RequestID: rid,
	})
}
