package agentcore

// P3b-3: POST /v1/sites — the six-step core in its smallest form.
//
// The order is the design (agent-api §3.3), and every boundary has one answer:
//
//	normalize/render  nothing is written anywhere          -> 422
//	site row          ErrExists / any other DB failure     -> 409 / 500
//	pending version   the row is removed again             -> 500
//	apply (nginx -t)  version failed, row removed, file restored by Apply -> 422
//	commit            the file stays, the version stays pending for reconcile -> 500
//
// The pending row must exist before the host is touched: a process that dies
// between the file write and the commit leaves a question (which version is on
// disk?) that P3c's reconciler answers from the file, and it could only answer
// it if the version was recorded first. For the same reason the site row is
// written before the pending version: CreateSite fixes version and
// resource_version at 1, and CommitVersion then confirms that same 1 without a
// second bump, so creating a site is one observable write (P3b-3).
//
// The approval is consumed by the gate before this handler runs; the id is read
// back from the same token only for provenance on the version row. Reading it
// again verifies nothing twice — the gate already refused anything invalid.

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"saopanel/internal/core/siterepo"
	"saopanel/internal/site"
	"saopanel/pkg/agentapi"
	"saopanel/pkg/approvaltoken"
)

const (
	// siteCreateBodyMaxBytes bounds the create body: ids, domains and paths,
	// never configuration bytes. The global 1 MiB bound already applies, and
	// 64 KiB is three orders of magnitude above a full form.
	siteCreateBodyMaxBytes = 64 << 10
	// siteCreateOutputLimit bounds `output` in the failure details. nginx's
	// message is the useful part; the rest is a config dump the panel must
	// not carry in an error envelope.
	siteCreateOutputLimit = 4 << 10
)

// handleSiteCreate answers POST /v1/sites. It reaches the database only after
// the request has been normalized and rendered: a body that cannot become a
// configuration must not leave a row behind.
func (s *APIServer) handleSiteCreate(w http.ResponseWriter, r *http.Request, rid string) {
	var req agentapi.SiteCreate
	if !decodeSiteCreateBody(w, r, rid, &req) {
		return
	}
	rec, err := site.Normalize(siteInput(req), s.agent.site.opts.WebRoot)
	if err != nil {
		writeSiteArgsError(w, rid, err)
		return
	}
	exists, err := s.siteExists(r, rec.ID)
	if err != nil {
		s.writeSiteStoreError(w, rid, "site create lookup", err)
		return
	}
	if !RequireSiteCreatePrecondition(w, r, rec.ID, exists, rid) {
		return
	}
	conf, sha, err := s.renderSiteCreate(rec)
	if err != nil {
		writeSiteArgsError(w, rid, err)
		return
	}

	repo := siterepo.New(s.db.SQL(), s.agent.NodeID(), s.now)
	pending, ok := s.persistSiteCreate(w, r, rid, repo, rec, conf, sha)
	if !ok {
		return
	}
	applied := s.agent.site.Apply(r.Context(),
		SiteApplyRequest{ID: rec.ID, Conf: conf, Root: rec.Root})
	if !applied.OK {
		s.failSiteCreate(w, r, rid, repo, rec.ID, pending.Version, applied)
		return
	}
	row, ok := s.commitSiteCreate(w, r, rid, repo, rec.ID, pending.Version)
	if !ok {
		return
	}

	out := siteWireFromRepo(row)
	w.Header().Set("Location", apiPathSites+"/"+out.ID)
	w.Header().Set("ETag", out.ETag)
	writeAPIJSON(w, http.StatusCreated, agentapi.Envelope{OK: true, Data: out, RequestID: rid})
}

// siteInput maps the wire body onto the model. Nothing is filled here: the
// defaults are Normalize's business, so a create and an update cannot disagree
// about what an empty runtime means.
func siteInput(req agentapi.SiteCreate) site.Site {
	return site.Site{
		ID: req.ID, Name: req.Name, Category: req.Category,
		Domains: req.Domains, Root: req.Root,
		Runtime: site.Runtime(req.Runtime), Listen: req.Listen,
		Template: req.Template, TemplateVersion: req.TemplateVersion,
		TLS: req.TLS, ForceHTTPS: req.ForceHTTPS, HSTS: req.HSTS,
		PHPVersion: req.PHPVersion, Upstream: req.Upstream,
	}
}

// decodeSiteCreateBody reads the small JSON body and answers 413/422 itself.
// The same 64 KiB reader bounds a chunked body, whose ContentLength is -1.
func decodeSiteCreateBody(w http.ResponseWriter, r *http.Request, rid string, v any) bool {
	if r.ContentLength > siteCreateBodyMaxBytes {
		writePayloadTooLarge(w, rid, "request body exceeds the JSON endpoint limit")
		return false
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, siteCreateBodyMaxBytes))
	if err := dec.Decode(v); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writePayloadTooLarge(w, rid, "request body exceeds the JSON endpoint limit")
		} else {
			writeAPIError(w, http.StatusUnprocessableEntity, codeArgsInvalid,
				"request body is not valid JSON", rid)
		}
		return false
	}
	return true
}

// writeSiteArgsError maps a model/template refusal to 422. The model's codes
// (id_invalid, domain_required, template_version_not_found, ...) are stable and
// more useful than one generic args_invalid, so they travel unchanged.
func writeSiteArgsError(w http.ResponseWriter, rid string, err error) {
	code := codeArgsInvalid
	var coded interface{ Code() string }
	if errors.As(err, &coded) {
		if c := coded.Code(); c != "" {
			code = c
		}
	}
	writeAPIError(w, http.StatusUnprocessableEntity, code, err.Error(), rid)
}

// renderSiteCreate renders exactly the configuration the version row will
// describe. The deployment roots come from the manager the agent was built
// with, never from the request; ports stay at the production defaults (80/443)
// because P3 still stores only that pair.
func (s *APIServer) renderSiteCreate(rec site.Site) (conf, sha string, err error) {
	tpl, err := site.Lookup(rec.Template, rec.TemplateVersion)
	if err != nil {
		return "", "", err
	}
	opts := s.agent.site.opts
	data := site.TemplateDataForDeployment(rec, opts.LogDir, 0, 0, opts.AcmeRoot, opts.CertDir)
	return site.RenderTemplate(tpl, data)
}

// persistSiteCreate writes the site row and then its pending version. A
// failure at either step leaves no row and no host state: the row is removed
// again when the version cannot be written, because a site without a version
// history is a row no reconciler can finish.
func (s *APIServer) persistSiteCreate(w http.ResponseWriter, r *http.Request, rid string,
	repo *siterepo.Repo, rec site.Site, conf, sha string) (siterepo.Version, bool) {
	ctx := r.Context()
	if _, err := repo.CreateSite(ctx, siteRow(rec)); err != nil {
		if errors.Is(err, siterepo.ErrExists) {
			writeAPIErrorDetails(w, http.StatusConflict, codeAlreadyExists,
				"a site with this id already exists", rid,
				map[string]any{"resource": siteResource(rec.ID)})
			return siterepo.Version{}, false
		}
		s.writeSiteCreateStoreError(w, rid, "create site", err)
		return siterepo.Version{}, false
	}
	pending, err := repo.CreatePending(ctx, siterepo.Version{
		SiteID: rec.ID, Template: rec.Template, TemplateVersion: rec.TemplateVersion,
		Conf: conf, SHA256: sha, BaseVersion: 0,
		Actor: apiLocalAdminActor, Tool: apiToolSitesCreate,
		ApprovalID: s.siteCreateApprovalID(r),
	})
	if err != nil {
		s.deleteSiteCreateRow(ctx, repo, rec.ID, "pending version failed")
		s.writeSiteCreateStoreError(w, rid, "record version", err)
		return siterepo.Version{}, false
	}
	return pending, true
}

// commitSiteCreate promotes the pending version and returns the row as the API
// reports it. On failure the file is already serving the new configuration and
// the version remains pending: that is the state P3c's reconciler converges,
// so the answer is a 500 and never a rollback of a change that is on disk.
func (s *APIServer) commitSiteCreate(w http.ResponseWriter, r *http.Request, rid string,
	repo *siterepo.Repo, id string, version int) (siterepo.Site, bool) {
	row, err := repo.CommitVersion(r.Context(), id, version)
	if err != nil {
		s.log.Error("agent api: site create commit failed", "id", id, "version", version, "err", err)
		writeAPIError(w, http.StatusInternalServerError, "internal",
			"the configuration is on the node but its version could not be committed; a reconcile will finish it", rid)
		return siterepo.Site{}, false
	}
	return row, true
}

// failSiteCreate reports a refused apply and undoes the database/binding the
// create had already established: the pending version becomes failed (the
// history keeps the attempt) and the site row is removed (no site exists).
// Apply has already restored the previous file — for a create that means
// removing the file it wrote — so nothing of the refused site keeps serving.
func (s *APIServer) failSiteCreate(w http.ResponseWriter, r *http.Request, rid string,
	repo *siterepo.Repo, id string, version int, res SiteApplyResult) {
	ctx := r.Context()
	note := strings.TrimSpace(res.Code + ": " + res.Msg)
	if err := repo.MarkFailed(ctx, id, version, note); err != nil {
		s.log.Error("agent api: mark failed site version", "id", id, "version", version, "err", err)
	}
	s.deleteSiteCreateRow(ctx, repo, id, "apply failed")
	s.writeSiteApplyFailure(w, rid, id, res)
}

// writeSiteApplyFailure is the 422 envelope of a refused configuration. The
// nginx output is what an operator needs; it is trimmed and bounded here so the
// error body never carries a full config dump.
func (s *APIServer) writeSiteApplyFailure(w http.ResponseWriter, rid, id string, res SiteApplyResult) {
	code := res.Code
	if code == "" {
		code = "internal"
	}
	msg := strings.TrimSpace(res.Msg)
	if msg == "" {
		msg = "the host refused the site configuration"
	}
	details := map[string]any{"resource": siteResource(id), "restored": res.Restored}
	if output := truncateSiteOutput(res.Output); output != "" {
		details["output"] = output
	}
	s.log.Error("agent api: site create apply failed", "id", id, "code", code, "err", msg)
	writeAPIErrorDetails(w, http.StatusUnprocessableEntity, code, msg, rid, details)
}

// deleteSiteCreateRow removes the row a failed create wrote. It is best effort
// and logged: the caller is already answering the real failure, and a row that
// survives is visible to the P3c reconciler as a site without a current
// version, which is exactly what it needs to see.
func (s *APIServer) deleteSiteCreateRow(ctx context.Context, repo *siterepo.Repo, id, what string) {
	if err := repo.DeleteSiteTx(ctx, id); err != nil && !errors.Is(err, siterepo.ErrNotFound) {
		s.log.Error("agent api: delete site row after "+what, "id", id, "err", err)
	}
}

// writeSiteCreateStoreError keeps the SQL error in the log. The driver's
// message may name the database file, so the wire gets a stable code instead.
func (s *APIServer) writeSiteCreateStoreError(w http.ResponseWriter, rid, what string, err error) {
	s.log.Error("agent api: site create "+what, "err", err, "request_id", rid)
	writeAPIError(w, http.StatusInternalServerError, "internal",
		"cannot record the site in the agent database", rid)
}

// siteRow is the repository shape of a normalized model. Version counters are
// left zero: CreateSite always writes 1/1 and the repository owns that rule.
func siteRow(rec site.Site) siterepo.Site {
	return siterepo.Site{
		ID: rec.ID, Name: rec.Name, Domains: rec.Domains, Root: rec.Root,
		Runtime: string(rec.Runtime), Listen: rec.Listen,
		Template: rec.Template, TemplateVersion: rec.TemplateVersion,
		TLS: rec.TLS, ForceHTTPS: rec.ForceHTTPS, HSTS: rec.HSTS,
		PHPVersion: rec.PHPVersion, Upstream: rec.Upstream, Category: rec.Category,
	}
}

// siteWireFromRepo maps a stored row to the read surface's Site, so a create
// answer and a later GET describe the same resource byte for byte: version is
// resource_version, config_version is the configuration counter, and the ETag
// is the §7.1 validator built from the pair.
func siteWireFromRepo(row siterepo.Site) agentapi.Site {
	domains := row.Domains
	if domains == nil {
		domains = []string{}
	}
	return agentapi.Site{
		ID: row.ID, Name: row.Name, Domains: domains, Root: row.Root,
		Runtime: row.Runtime, Listen: row.Listen,
		Version: row.ResourceVersion, ConfigVersion: row.Version,
		ETag:     siteETag(row.ID, row.ResourceVersion),
		Template: row.Template, TemplateVersion: row.TemplateVersion,
		TLS: row.TLS, ForceHTTPS: row.ForceHTTPS, HSTS: row.HSTS,
		PHPVersion: row.PHPVersion, Upstream: row.Upstream, Category: row.Category,
		CreatedAt: row.CreatedAt.UTC(), UpdatedAt: row.UpdatedAt.UTC(),
	}
}

// siteCreateApprovalID is the approval id for the version row. The gate has
// already verified and consumed the token; parsing it a second time only reads
// the claim, and a failure (no token because approval is disabled, a key that
// vanished between the two calls) records an empty id rather than failing the
// create. P3b-3 runs the static local-admin identity, so the disabled path is
// the one the tests exercise.
func (s *APIServer) siteCreateApprovalID(r *http.Request) string {
	v := s.approval
	if v == nil || v.disabled || v.now == nil {
		return ""
	}
	pub := v.cachedKey()
	raw := strings.TrimSpace(r.Header.Get(apiApprovalHeader))
	if pub == nil || raw == "" {
		return ""
	}
	claims, err := approvaltoken.ParseVerify(pub, raw, v.now())
	if err != nil {
		return ""
	}
	return claims.ApprovalID
}

// truncateSiteOutput bounds the apply output carried in the error details.
func truncateSiteOutput(out string) string {
	out = strings.TrimSpace(out)
	if len(out) <= siteCreateOutputLimit {
		return out
	}
	return out[:siteCreateOutputLimit] + "\n[output truncated]"
}
