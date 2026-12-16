package agentcore

// P3b-5: POST /v1/sites/{id}/versions/{version}/restore — put a configuration
// version back into service as a *new* version.
//
// A restore is not a rewrite of history: the target row keeps its bytes and its
// state, and those bytes are applied as a new pending version whose number is
// MAX(version)+1 (siterepo.CreatePending). The steps are the update's:
//
//	read + precondition  site 404, target version 404, 428/409           -> 4xx
//	pending check        one change in flight per site                   -> 409
//	pending version      Conf = the target's exact bytes                 -> 500
//	apply (nginx -t)     version failed, site row untouched, old file
//	                     restored by Apply                               -> 422
//	commit               old current -> superseded, new row current,     -> 500
//	                     config_version = new number, resource_version + 1
//
// The pending check is §3.3's "one writer per site" promise. The lock below
// serializes this process; a pending row can still be left by a crash, so the
// check refuses instead of guessing — the P3c reconciler decides what a pending
// row means. `site_busy` is the stable code of §3.2.4; `restore_pending` is the
// machine-readable reason this route refused.
//
// The target version's bytes are applied verbatim. Re-rendering would produce a
// different configuration than the one being restored, and a restore that
// silently changes the file is not a restore. The template provenance on the
// new row is the target's, so the history says which template the bytes came
// from.

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"saopanel/internal/core/siterepo"
	"saopanel/pkg/agentapi"
)

// handleSiteRestore answers POST /v1/sites/{id}/versions/{version}/restore.
// Nothing is written before the row, the target version and the pending state
// are settled: a refused request must leave the site serving what it served.
func (s *APIServer) handleSiteRestore(w http.ResponseWriter, r *http.Request,
	id, rawVersion, rid string) {
	req, ok := decodeSiteRestoreBody(w, r, rid)
	if !ok {
		return
	}
	// Same per-site lock as the update and delete: a restore racing either must
	// see one order, and the pending check below is only meaningful inside it.
	unlock := lockSiteUpdate(id)
	defer unlock()

	repo := siterepo.New(s.db.SQL(), s.agent.NodeID(), s.now)
	current, ok := s.readSiteRestoreTarget(w, r, rid, id, req, repo)
	if !ok {
		return
	}
	version, ok := parseSiteRestoreVersion(w, rawVersion, rid)
	if !ok {
		return
	}
	target, ok := s.readSiteRestoreVersion(w, r, rid, repo, id, version)
	if !ok {
		return
	}
	if !s.requireNoPendingSiteVersion(w, r, rid, repo, id) {
		return
	}
	pending, ok := s.beginSiteRestore(w, r, rid, repo, id, current, target)
	if !ok {
		return
	}
	res := s.agent.site.Apply(r.Context(),
		SiteApplyRequest{ID: id, Conf: target.Conf, Root: current.Root})
	if !res.OK {
		s.failSiteRestore(w, r, rid, repo, id, pending.Version, res)
		return
	}
	row, ok := s.commitSiteRestore(w, r, rid, repo, id, pending.Version)
	if !ok {
		return
	}
	out := siteWireFromRepo(row)
	w.Header().Set("ETag", out.ETag)
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{OK: true, Data: out, RequestID: rid})
}

// decodeSiteRestoreBody reads the optional body. A restore is a POST with no
// required payload, so an absent (or whitespace-only) body is valid and the
// precondition can come from If-Match alone; when a body is present it may only
// carry expected_version (§7.2's body alternative).
func decodeSiteRestoreBody(w http.ResponseWriter, r *http.Request, rid string) (agentapi.SiteRestore, bool) {
	var req agentapi.SiteRestore
	if r.Body == nil || r.ContentLength == 0 {
		return req, true
	}
	if r.ContentLength > siteCreateBodyMaxBytes {
		writePayloadTooLarge(w, rid, "request body exceeds the JSON endpoint limit")
		return req, false
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, siteCreateBodyMaxBytes))
	if err := dec.Decode(&req); err != nil {
		if errors.Is(err, io.EOF) {
			return req, true
		}
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writePayloadTooLarge(w, rid, "request body exceeds the JSON endpoint limit")
		} else {
			writeAPIError(w, http.StatusUnprocessableEntity, codeArgsInvalid,
				"request body is not valid JSON", rid)
		}
		return req, false
	}
	return req, true
}

// parseSiteRestoreVersion maps a non-numeric or non-positive path version to
// the same 404 the version read uses: there is no such version to restore, and
// the difference between "malformed" and "missing" tells a client nothing it
// can act on.
func parseSiteRestoreVersion(w http.ResponseWriter, raw, rid string) (int, bool) {
	version, err := strconv.Atoi(raw)
	if err != nil || version <= 0 {
		writeSiteVersionNotFound(w, rid)
		return 0, false
	}
	return version, true
}

// readSiteRestoreTarget reads the parent row and applies §7.2. A missing site
// is 404 before the precondition: there is no version to compare on a resource
// that does not exist.
func (s *APIServer) readSiteRestoreTarget(w http.ResponseWriter, r *http.Request,
	rid, id string, req agentapi.SiteRestore, repo *siterepo.Repo) (siterepo.Site, bool) {
	current, err := repo.GetSite(r.Context(), id)
	if err != nil {
		if errors.Is(err, siterepo.ErrNotFound) {
			writeSiteNotFound(w, rid)
		} else {
			s.writeSiteStoreError(w, rid, "site restore lookup", err)
		}
		return siterepo.Site{}, false
	}
	target := SitePreconditionTarget{ID: current.ID, Version: current.ResourceVersion}
	if !RequireSitePrecondition(w, r, target, req.ExpectedVersion, rid) {
		return siterepo.Site{}, false
	}
	return current, true
}

// readSiteRestoreVersion loads the version whose bytes will be applied. It is
// the parent row's history, so a version id from another site is a 404 here,
// exactly like the read surface's single-version endpoint.
func (s *APIServer) readSiteRestoreVersion(w http.ResponseWriter, r *http.Request,
	rid string, repo *siterepo.Repo, id string, version int) (siterepo.Version, bool) {
	target, err := repo.GetVersion(r.Context(), id, version)
	if err != nil {
		if errors.Is(err, siterepo.ErrNotFound) {
			writeSiteVersionNotFound(w, rid)
		} else {
			s.writeSiteStoreError(w, rid, "site restore version", err)
		}
		return siterepo.Version{}, false
	}
	return target, true
}

// requireNoPendingSiteVersion is the §3.3 precheck. A pending row means a
// previous change never reached commit (a crash, or a reconciler that has not
// run); restoring on top of it would create a second in-flight version and make
// "which file is on disk" unanswerable. The route refuses instead.
func (s *APIServer) requireNoPendingSiteVersion(w http.ResponseWriter, r *http.Request,
	rid string, repo *siterepo.Repo, id string) bool {
	versions, err := repo.ListVersions(r.Context(), id)
	if err != nil {
		s.writeSiteStoreError(w, rid, "site restore pending check", err)
		return false
	}
	for _, v := range versions {
		if v.Status != siterepo.StatusPending {
			continue
		}
		writeAPIErrorDetails(w, http.StatusConflict, "site_busy",
			"another change to this site is still pending", rid,
			map[string]any{
				"resource":        siteResource(id),
				"reason":          "restore_pending",
				"pending_version": v.Version,
			})
		return false
	}
	return true
}

// beginSiteRestore records the pending version before the host is touched. The
// number is allocated by the repository (MAX+1), base_version is the current
// configuration version, and the bytes/digest are the target's — never a
// re-render.
func (s *APIServer) beginSiteRestore(w http.ResponseWriter, r *http.Request, rid string,
	repo *siterepo.Repo, id string, current siterepo.Site,
	target siterepo.Version) (siterepo.Version, bool) {
	pending, err := repo.CreatePending(r.Context(), siterepo.Version{
		SiteID: id, Template: target.Template, TemplateVersion: target.TemplateVersion,
		Conf: target.Conf, SHA256: target.SHA256, BaseVersion: current.Version,
		Actor: apiLocalAdminActor, Tool: apiToolSitesRestore,
		ApprovalID: s.siteCreateApprovalID(r),
	})
	if err != nil {
		s.writeSiteStoreError(w, rid, "site restore record version", err)
		return siterepo.Version{}, false
	}
	return pending, true
}

// commitSiteRestore promotes the pending version. CommitVersion supersedes the
// old current and, because the site row still names the previous configuration
// version, bumps resource_version once — the restore is one observable write.
func (s *APIServer) commitSiteRestore(w http.ResponseWriter, r *http.Request, rid string,
	repo *siterepo.Repo, id string, version int) (siterepo.Site, bool) {
	row, err := repo.CommitVersion(r.Context(), id, version)
	if err != nil {
		s.log.Error("agent api: site restore commit failed", "id", id, "version", version, "err", err)
		writeAPIError(w, http.StatusInternalServerError, "internal",
			"the configuration is on the node but its version could not be committed; a reconcile will finish it", rid)
		return siterepo.Site{}, false
	}
	return row, true
}

// failSiteRestore reports a refused apply. The pending version becomes failed —
// the history keeps the attempt and its note — and the site row is left exactly
// as it was read. Apply has already put the previous configuration back, so the
// site keeps serving what it served before the restore.
func (s *APIServer) failSiteRestore(w http.ResponseWriter, r *http.Request, rid string,
	repo *siterepo.Repo, id string, version int, res SiteApplyResult) {
	note := strings.TrimSpace(res.Code + ": " + res.Msg)
	if err := repo.MarkFailed(r.Context(), id, version, note); err != nil {
		s.log.Error("agent api: mark failed site restore", "id", id, "version", version, "err", err)
	}
	s.writeSiteRestoreApplyFailure(w, rid, id, res)
}

// writeSiteRestoreApplyFailure is the 422 envelope of a refused configuration.
// It carries nginx's output, trimmed and bounded, like the create and update
// answers: that output is what an operator needs to fix the template.
func (s *APIServer) writeSiteRestoreApplyFailure(w http.ResponseWriter, rid, id string, res SiteApplyResult) {
	code := res.Code
	if code == "" {
		code = "internal"
	}
	msg := strings.TrimSpace(res.Msg)
	if msg == "" {
		msg = "the host refused the restored site configuration"
	}
	details := map[string]any{"resource": siteResource(id), "restored": res.Restored}
	if output := truncateSiteOutput(res.Output); output != "" {
		details["output"] = output
	}
	s.log.Error("agent api: site restore apply failed", "id", id, "code", code, "err", msg)
	writeAPIErrorDetails(w, http.StatusUnprocessableEntity, code, msg, rid, details)
}
