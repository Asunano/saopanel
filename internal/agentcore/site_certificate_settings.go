package agentcore

// P3c: PUT /v1/sites/{id}/certificates/settings — the force_https/hsts switch
// of one site, run through the site update's six-step core.
//
// The route lives under /certificates because those flags only make sense with
// a certificate, but it is not a write to the certificate row: the two flags
// are columns of sp_sites, the rendered configuration carries them, and turning
// one on changes what the site serves. So the write is a configuration change
// with everything that implies (agent-api §3.3, §7.2):
//
//	read + precondition   the site must exist (404) and the caller must name the
//	                      resource version it read (428/409)
//	pending version       tool=sites.update, base=the row's configuration version
//	apply (nginx -t)      refused: version failed, row and file untouched -> 422
//	row + commit          one observable bump of version and resource_version
//
// The certificate row is deliberately absent from this transaction: its
// updated_at (and the ETag derived from it, §7.7) must not move because an
// operator ticked "force HTTPS". The flags are the site's, and P3's spec (§2.3)
// says the certificate's version does not change here.
//
// The request is a patch of two booleans, not a replacement: only the fields
// the body carries are written, so a client that sends `{"hsts":true}` keeps a
// force_https the operator set earlier. A body with neither field is 422
// args_invalid — there is nothing to write, and answering 200 would bump a
// version for a no-op. "false" is a real request (clear the flag), which is why
// the DTO uses pointers instead of omitting zero values.
//
// The helper names below (lock, repo, persist, fail) are site_update.go's: this
// route is the update core with a narrower body, so it must share the per-site
// lock and the compare-and-swap, not grow a second copy of them.

import (
	"errors"
	"net/http"

	"saopanel/internal/core/siterepo"
	"saopanel/internal/site"
	"saopanel/pkg/agentapi"
)

// siteRouteCertificateSettings is the action word of
// PUT /v1/sites/{id}/certificates/settings. It lives beside the handler rather
// than in api_sites.go's route-word block because that file is exactly at the
// 400-line budget (lint-arch rule 8); the dispatcher and this handler still
// agree on one constant.
const siteRouteCertificateSettings = "settings"

// handleSiteCertificateSettings answers PUT
// /v1/sites/{id}/certificates/settings. The order is the update's: settle the
// body, read the row and its precondition, record the pending version, then
// touch the host. A request that cannot become a configuration never writes a
// version row, and one that names a stale version never touches nginx.
func (s *APIServer) handleSiteCertificateSettings(w http.ResponseWriter, r *http.Request,
	id, rid string) {
	req, ok := decodeSiteCertificateSettingsBody(w, r, rid)
	if !ok {
		return
	}
	// The same per-site lock the full replace holds: two writes to one site are
	// serialized, which is what keeps the precondition and the file in one
	// order (§7.3).
	unlock := lockSiteUpdate(id)
	defer unlock()

	repo := siterepo.New(s.db.SQL(), s.agent.NodeID(), s.now)
	current, ok := s.readSiteSettingsTarget(w, r, rid, id, req.ExpectedVersion, repo)
	if !ok {
		return
	}
	rec, pending, conf, ok := s.beginSiteSettingsUpdate(w, r, rid, req, current, repo)
	if !ok {
		return
	}
	res := s.agent.site.Apply(r.Context(),
		SiteApplyRequest{ID: rec.ID, Conf: conf, Root: rec.Root})
	if !res.OK {
		s.failSiteUpdate(w, r, rid, repo, rec.ID, pending.Version, res)
		return
	}
	row, ok := s.persistSiteUpdate(w, r, rid, repo, rec, current, pending.Version)
	if !ok {
		return
	}
	out := siteWireFromRepo(row)
	w.Header().Set("ETag", out.ETag)
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{OK: true, Data: out, RequestID: rid})
}

// decodeSiteCertificateSettingsBody reads the three-field body and answers
// 413/422 itself. The 64 KiB create bound already applies and is three orders
// of magnitude above this body, so there is no second limit to keep in sync.
func decodeSiteCertificateSettingsBody(w http.ResponseWriter, r *http.Request,
	rid string) (agentapi.SiteCertificateSettings, bool) {
	var req agentapi.SiteCertificateSettings
	if !decodeSiteCreateBody(w, r, rid, &req) {
		return req, false
	}
	if req.ForceHTTPS == nil && req.HSTS == nil {
		writeAPIErrorDetails(w, http.StatusUnprocessableEntity, codeArgsInvalid,
			"a certificate settings write must carry force_https or hsts", rid,
			map[string]any{"reason": "settings_required",
				"fields": []string{"force_https", "hsts"}})
		return req, false
	}
	return req, true
}

// readSiteSettingsTarget reads the row and applies §7.2. It mirrors
// readSiteUpdateTarget, which is typed to the full-replace body; the ordering
// rule is the same one: a missing site is 404 before the precondition is
// consulted, because there is no version to compare on a resource that does not
// exist.
func (s *APIServer) readSiteSettingsTarget(w http.ResponseWriter, r *http.Request,
	rid, id string, expected *int, repo *siterepo.Repo) (siterepo.Site, bool) {
	current, err := repo.GetSite(r.Context(), id)
	if err != nil {
		if errors.Is(err, siterepo.ErrNotFound) {
			writeSiteNotFound(w, rid)
		} else {
			s.writeSiteStoreError(w, rid, "site certificate settings lookup", err)
		}
		return siterepo.Site{}, false
	}
	target := SitePreconditionTarget{ID: current.ID, Version: current.ResourceVersion}
	if !RequireSitePrecondition(w, r, target, expected, rid) {
		return siterepo.Site{}, false
	}
	return current, true
}

// beginSiteSettingsUpdate copies the stored row, applies the switches the body
// named and records the pending version. Nothing here writes the host: a model
// or template refusal (422, including tls_required) and a version row that
// cannot be recorded (500) leave the file and the row as the caller found them.
//
// site.Normalize is what refuses force_https/hsts on a site without TLS: the
// model owns that rule (checkSiteShape), so this route does not restate it and
// cannot drift from a create or a replace that writes the same two flags.
func (s *APIServer) beginSiteSettingsUpdate(w http.ResponseWriter, r *http.Request,
	rid string, req agentapi.SiteCertificateSettings, current siterepo.Site,
	repo *siterepo.Repo) (site.Site, siterepo.Version, string, bool) {
	rec, err := site.Normalize(siteSettingsModel(current, req), s.agent.site.opts.WebRoot)
	if err != nil {
		writeSiteArgsError(w, rid, err)
		return site.Site{}, siterepo.Version{}, "", false
	}
	conf, sha, err := s.renderSiteCreate(rec)
	if err != nil {
		writeSiteArgsError(w, rid, err)
		return site.Site{}, siterepo.Version{}, "", false
	}
	pending, err := repo.CreatePending(r.Context(), siterepo.Version{
		SiteID: rec.ID, Template: rec.Template, TemplateVersion: rec.TemplateVersion,
		Conf: conf, SHA256: sha, BaseVersion: current.Version,
		Actor: apiLocalAdminActor, Tool: apiToolSitesUpdate,
		ApprovalID: s.siteCreateApprovalID(r),
	})
	if err != nil {
		s.writeSiteUpdateStoreError(w, rid, "record version", err)
		return site.Site{}, siterepo.Version{}, "", false
	}
	return rec, pending, conf, true
}

// siteSettingsModel is the stored row as a model with only the named switches
// replaced. An absent field keeps the column it was read from, which is the
// whole difference between this patch and the full replace next door.
func siteSettingsModel(row siterepo.Site, req agentapi.SiteCertificateSettings) site.Site {
	rec := siteModelFromRepo(row)
	if req.ForceHTTPS != nil {
		rec.ForceHTTPS = *req.ForceHTTPS
	}
	if req.HSTS != nil {
		rec.HSTS = *req.HSTS
	}
	return rec
}

// siteModelFromRepo is the inverse of siteRow: the stored row as the model the
// renderer and Normalize take. The config version travels with it because the
// row is the thing being replaced, and dropping it would make a metadata-only
// save look like a version reset to any later reader of the model.
func siteModelFromRepo(row siterepo.Site) site.Site {
	return site.Site{
		ID: row.ID, Name: row.Name, Category: row.Category,
		Domains: row.Domains, Root: row.Root,
		Runtime: site.Runtime(row.Runtime), Listen: row.Listen,
		Version:  row.Version,
		Template: row.Template, TemplateVersion: row.TemplateVersion,
		TLS: row.TLS, ForceHTTPS: row.ForceHTTPS, HSTS: row.HSTS,
		PHPVersion: row.PHPVersion, Upstream: row.Upstream,
		CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt,
	}
}
