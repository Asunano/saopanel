package agentcore

// P3c: POST /v1/sites/{id}/certificates — issue or renew one site's
// certificate synchronously.
//
// The route is the certificate surface's long operation made short: it calls
// the same SiteManager.IssueCertificate the panel's certificate service uses
// (cert.go owns the ACME protocol, the nginx test and the rollback), then
// records what that call proved. The call is injectable so tests can prove the
// row/config state machine without an ACME server; production leaves the field
// nil and the agent's SiteManager is the issuer.
//
// The order is chosen so a failure never leaves a half-claim:
//
//	read + domain check   unknown site 404, no domains 422 (nothing issued)
//	issuer                a refusal is 422 with the issuer's code and writes
//	                      neither a certificate row nor a site column
//	TLS enable (if off)   the site update's six steps, under the site lock:
//	                      pending (sites.certificate.issue) -> render -> apply
//	                      -> row update -> commit. A refused config is 422 and
//	                      the pending row becomes failed; no certificate row is
//	                      written for a site that is not serving TLS
//	certificate row       status=valid with the issuer's metadata, one row per
//	                      site (site_id is the primary key)
//
// A site that was already TLS only gets the row: renewal changes bytes on disk,
// not the configuration, so no version and no resource_version may move
// (cert.go's Reload carries the same rule). There is no If-Match here: the
// certificate itself has no concurrency version, and the site lock plus the
// current row is the serialization the route promises. An operator who must
// guard a site change uses PUT /v1/sites/{id} or the settings route, which do
// carry the precondition.

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"saopanel/internal/core/siterepo"
	"saopanel/internal/site"
	"saopanel/pkg/agentapi"
)

// certIssuer is the seam between the route and the ACME implementation.
// *SiteManager is the production implementation; tests set APIServer.certIssuer
// to a fake so issuing never reaches the network.
type certIssuer interface {
	IssueCertificate(ctx context.Context, req SiteCertRequest) SiteCertResult
}

// siteCertificateIssueResult is the payload of a successful issue. It mirrors
// the backup create's {backup: ...}: the certificate is wrapped so a later
// field (a job id, a renewed flag) can be added without changing the root
// shape, and the certificate object is the same one GET returns.
type siteCertificateIssueResult struct {
	Certificate agentapi.SiteCertificate `json:"certificate"`
}

// handleSiteCertificateIssue answers POST /v1/sites/{id}/certificates.
func (s *APIServer) handleSiteCertificateIssue(w http.ResponseWriter, r *http.Request,
	id, rid string) {
	var req agentapi.SiteCertificateIssue
	if !decodeSiteCreateBody(w, r, rid, &req) {
		return
	}
	repo := siterepo.New(s.db.SQL(), s.agent.NodeID(), s.now)
	current, ok := s.readSiteCertificateIssueTarget(w, r, rid, id, repo)
	if !ok {
		return
	}
	if len(current.Domains) == 0 {
		writeAPIError(w, http.StatusUnprocessableEntity, codeCertDomainRequired,
			"a certificate needs at least one domain", rid)
		return
	}
	issuer := s.siteCertIssuer()
	if issuer == nil {
		writeAPIError(w, http.StatusServiceUnavailable, "sites_unavailable",
			"the agent site manager is not configured", rid)
		return
	}
	res := issuer.IssueCertificate(r.Context(), SiteCertRequest{
		SiteID: id, Domains: current.Domains,
		Email: req.Email, Directory: req.Directory,
	})
	if !res.OK {
		writeSiteCertificateIssueFailure(w, rid, res)
		return
	}
	// The certificate is installed now; enabling TLS is a configuration change
	// on top of it. The site lock and the fresh read live in the helper, so a
	// concurrent update cannot make this route enable TLS twice.
	if !s.ensureSiteTLS(w, r, rid, id, repo) {
		return
	}
	cert, ok := s.recordSiteCertificate(w, r, rid, id, res, current.Domains, repo)
	if !ok {
		return
	}
	w.Header().Set("ETag", cert.ETag)
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{
		OK: true, Data: siteCertificateIssueResult{Certificate: cert}, RequestID: rid,
	})
}

// readSiteCertificateIssueTarget reads the row the request targets. A missing
// site is 404 before the issuer is called: issuing a certificate for a site
// that does not exist would write files nothing references.
func (s *APIServer) readSiteCertificateIssueTarget(w http.ResponseWriter, r *http.Request,
	rid, id string, repo *siterepo.Repo) (siterepo.Site, bool) {
	current, err := repo.GetSite(r.Context(), id)
	if err != nil {
		if errors.Is(err, siterepo.ErrNotFound) {
			writeSiteNotFound(w, rid)
		} else {
			s.writeSiteStoreError(w, rid, "site certificate issue lookup", err)
		}
		return siterepo.Site{}, false
	}
	return current, true
}

// siteCertIssuer returns the injected issuer or, in production, the agent's
// SiteManager. The field is nil until a test sets it; the manager is the same
// object the apply step uses, so the two cannot disagree about CertDir.
func (s *APIServer) siteCertIssuer() certIssuer {
	if s.certIssuer != nil {
		return s.certIssuer
	}
	if s.agent == nil || s.agent.site == nil {
		return nil
	}
	return s.agent.site
}

// writeSiteCertificateIssueFailure maps an issuer refusal to 422. The issuer's
// code is the stable one (acme_failed, tls_domain_required, ...); an empty code
// or message gets a generic pair so the envelope never carries empty strings.
func writeSiteCertificateIssueFailure(w http.ResponseWriter, rid string, res SiteCertResult) {
	code := strings.TrimSpace(res.Code)
	if code == "" {
		code = codeACMEFailed
	}
	msg := strings.TrimSpace(res.Msg)
	if msg == "" {
		msg = "the certificate issuer refused the request"
	}
	writeAPIError(w, http.StatusUnprocessableEntity, code, msg, rid)
}

// ensureSiteTLS turns TLS on for a site that does not have it, using the site
// update's six-step core. It returns true when the site is TLS at the end,
// including the common renewal case where it already was.
//
// The fresh read happens under the per-site lock: the issuer may have taken
// seconds, so the row read before it is only evidence of what to ask for, not
// of what the row is now. A site that became TLS while the issuer ran needs no
// second configuration version.
func (s *APIServer) ensureSiteTLS(w http.ResponseWriter, r *http.Request,
	rid, id string, repo *siterepo.Repo) bool {
	unlock := lockSiteUpdate(id)
	defer unlock()
	current, err := repo.GetSite(r.Context(), id)
	if err != nil {
		if errors.Is(err, siterepo.ErrNotFound) {
			writeSiteNotFound(w, rid)
		} else {
			s.writeSiteStoreError(w, rid, "site certificate issue lookup", err)
		}
		return false
	}
	if current.TLS {
		return true
	}
	rec := siteModelFromRepo(current)
	rec.TLS = true
	// A TLS site renders the v2 template, which is the first version with the
	// HTTPS block. A newer template version is kept: the flag is the minimum,
	// not a pin.
	if rec.TemplateVersion < 2 {
		rec.TemplateVersion = 2
	}
	rec, err = site.Normalize(rec, s.agent.site.opts.WebRoot)
	if err != nil {
		writeSiteArgsError(w, rid, err)
		return false
	}
	conf, sha, err := s.renderSiteCreate(rec)
	if err != nil {
		writeSiteArgsError(w, rid, err)
		return false
	}
	pending, err := repo.CreatePending(r.Context(), siterepo.Version{
		SiteID: rec.ID, Template: rec.Template, TemplateVersion: rec.TemplateVersion,
		Conf: conf, SHA256: sha, BaseVersion: current.Version,
		Actor: apiLocalAdminActor, Tool: apiToolSitesCertificateIssue,
		ApprovalID: s.siteCreateApprovalID(r),
	})
	if err != nil {
		s.writeSiteUpdateStoreError(w, rid, "record version", err)
		return false
	}
	res := s.agent.site.Apply(r.Context(),
		SiteApplyRequest{ID: rec.ID, Conf: conf, Root: rec.Root})
	if !res.OK {
		s.failSiteUpdate(w, r, rid, repo, rec.ID, pending.Version, res)
		return false
	}
	if _, ok := s.persistSiteUpdate(w, r, rid, repo, rec, current, pending.Version); !ok {
		return false
	}
	return true
}

// recordSiteCertificate writes the valid row the issuer's metadata describes.
// issued_at and renewed_at are both now: this round does not distinguish a
// first issue from a renewal (the caller knows which site it asked about, and
// the row's serial is what changes), so keeping one clock reading is simpler
// and never reports a renewal before its issue.
//
// The row is written after the configuration change: a certificate that is on
// disk but not referenced by a TLS site is not a certificate row the read
// surface should advertise as valid. The reverse ordering would leave a valid
// row on a site that still serves HTTP.
func (s *APIServer) recordSiteCertificate(w http.ResponseWriter, r *http.Request,
	rid, id string, res SiteCertResult, fallbackDomains []string,
	repo *siterepo.Repo) (agentapi.SiteCertificate, bool) {
	domains := res.Domains
	if len(domains) == 0 {
		domains = fallbackDomains
	}
	primary := strings.TrimSpace(res.PrimaryDomain)
	if primary == "" && len(domains) > 0 {
		primary = domains[0]
	}
	now := s.now().UTC()
	if err := repo.SaveCertificate(r.Context(), siterepo.Certificate{
		SiteID: id, PrimaryDomain: primary, Domains: domains, Status: "valid",
		NotBefore: res.NotBefore.UTC(), NotAfter: res.NotAfter.UTC(),
		Serial: res.Serial, FingerprintSHA256: res.FingerprintSHA256,
		IssuedAt: now, RenewedAt: now,
	}); err != nil {
		s.log.Error("agent api: save site certificate", "id", id, "err", err)
		writeAPIError(w, http.StatusInternalServerError, "internal",
			"cannot record the certificate metadata", rid)
		return agentapi.SiteCertificate{}, false
	}
	saved, err := repo.GetCertificate(r.Context(), id)
	if err != nil {
		s.log.Error("agent api: read back site certificate", "id", id, "err", err)
		writeAPIError(w, http.StatusInternalServerError, "internal",
			"cannot read the certificate metadata", rid)
		return agentapi.SiteCertificate{}, false
	}
	return siteCertificateWire(saved), true
}

// siteCertificateWire maps a stored certificate row to the read surface's
// SiteCertificate. The ETag is derived exactly as scanSiteCertificate derives
// it, so the POST answer and the next GET describe one resource.
func siteCertificateWire(c siterepo.Certificate) agentapi.SiteCertificate {
	domains := c.Domains
	if domains == nil {
		domains = []string{}
	}
	out := agentapi.SiteCertificate{
		SiteID: c.SiteID, PrimaryDomain: c.PrimaryDomain, Domains: domains,
		Status: c.Status, Serial: c.Serial,
		FingerprintSHA256: c.FingerprintSHA256, LastError: c.LastError,
		UpdatedAt: c.UpdatedAt.UTC(),
		ETag:      siteCertificateETag(c.SiteID, c.UpdatedAt.UnixMilli()),
	}
	if !c.NotBefore.IsZero() {
		t := c.NotBefore.UTC()
		out.NotBefore = &t
	}
	if !c.NotAfter.IsZero() {
		t := c.NotAfter.UTC()
		out.NotAfter = &t
	}
	if !c.IssuedAt.IsZero() {
		t := c.IssuedAt.UTC()
		out.IssuedAt = &t
	}
	if !c.RenewedAt.IsZero() {
		t := c.RenewedAt.UTC()
		out.RenewedAt = &t
	}
	return out
}
