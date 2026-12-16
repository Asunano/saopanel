package agentcore

// P3b-4: PUT /v1/sites/{id} — the six-step core applied to an existing row.
//
// The protocol is P3b-3's (site_create.go), with the differences that come from
// "the site already exists":
//
//	read + precondition   the row must exist (404) and the caller must name the
//	                      version it read (428/409) before anything is rendered
//	row update            on success UpdateSiteWithVersion writes the new
//	                      metadata and moves version/resource_version once;
//	                      CommitVersion then confirms the pending number, so the
//	                      update is one observable bump and not two
//
// The order is the design (agent-api §3.3), and every boundary has one answer:
//
//	normalize/render  nothing is written anywhere                   -> 422
//	pending version   the row stays pending until the host decides  -> 500
//	apply (nginx -t)  version failed, site row untouched, the old
//	                  file restored by Apply                        -> 422
//	row + commit      the file stays, the version stays pending for
//	                  reconcile                                     -> 500
//
// The site row is deliberately not touched before Apply. A refused
// configuration must leave the row exactly as the caller read it, so the ETag
// and version the client holds stay the ones the node reports; that is also why
// the metadata update happens on the success path only. The consequence is that
// a crash between Apply and the row update leaves a pending version the P3c
// reconciler can see (it compares the file digest), which is the state the six
// steps were designed to leave behind.
//
// The id in the path is the target and cannot change: a body may repeat it
// (422 id_mismatch when the two disagree) but never redirects the write. A
// changed domain or root is just data — Normalize validates it against the
// agent's own web root, Apply creates a new root when asked, and no path here
// ever deletes the old one.

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"

	"saopanel/internal/core/siterepo"
	"saopanel/internal/site"
	"saopanel/pkg/agentapi"
)

// siteUpdateLocks serializes writes to one site id, which is §7.3's promise
// ("同一资源上的写由 agent 串行化"). Without it two PUTs could both pass the
// precondition against the same version and both touch the host; the guarded
// UPDATE in UpdateSiteWithVersion would still answer one 409, but only after
// that request's configuration had already replaced the file. Holding this lock
// across read -> apply -> row -> commit keeps the compare-and-swap and the file
// in one order per site.
//
// The lock is per id because different sites are independent (nginx serializes
// the file mutation itself). The map is bounded by the number of sites the node
// has ever updated, which is the same order as the site table.
var siteUpdateLocks = struct {
	mu sync.Mutex
	m  map[string]*sync.Mutex
}{m: make(map[string]*sync.Mutex)}

// lockSiteUpdate takes the per-site lock and returns its release.
func lockSiteUpdate(id string) func() {
	siteUpdateLocks.mu.Lock()
	mu, ok := siteUpdateLocks.m[id]
	if !ok {
		mu = &sync.Mutex{}
		siteUpdateLocks.m[id] = mu
	}
	siteUpdateLocks.mu.Unlock()
	mu.Lock()
	return mu.Unlock
}

// handleSiteUpdate answers PUT /v1/sites/{id}. It reaches the database only
// after the preconditions of §7.2 and the body are settled: a request that cannot
// become a configuration must not leave a pending version behind, and one that
// names a stale version must not touch the host at all.
func (s *APIServer) handleSiteUpdate(w http.ResponseWriter, r *http.Request, id, rid string) {
	req, ok := decodeSiteUpdateBody(w, r, rid, id)
	if !ok {
		return
	}
	unlock := lockSiteUpdate(id)
	defer unlock()

	repo := siterepo.New(s.db.SQL(), s.agent.NodeID(), s.now)
	current, ok := s.readSiteUpdateTarget(w, r, rid, id, req, repo)
	if !ok {
		return
	}
	rec, pending, conf, ok := s.beginSiteUpdate(w, r, rid, id, req, current, repo)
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

// decodeSiteUpdateBody reads the body and answers 413/422 itself. The path names
// the target, so the body may only confirm it: an id that disagrees is a
// malformed request, not a rename, because a site id is immutable (§7.6) and
// treating it as a move would orphan the version history.
func decodeSiteUpdateBody(w http.ResponseWriter, r *http.Request, rid, id string) (agentapi.SiteUpdate, bool) {
	var req agentapi.SiteUpdate
	if !decodeSiteCreateBody(w, r, rid, &req) {
		return req, false
	}
	if req.ID != "" && req.ID != id {
		writeAPIErrorDetails(w, http.StatusUnprocessableEntity, "id_mismatch",
			"the id in the body must equal the id in the path", rid,
			map[string]any{"field": "id", "path_id": id, "body_id": req.ID})
		return req, false
	}
	return req, true
}

// readSiteUpdateTarget reads the row and applies §7.2. A missing site is 404
// before the precondition is even consulted: there is no version to compare on
// a resource that does not exist.
func (s *APIServer) readSiteUpdateTarget(w http.ResponseWriter, r *http.Request, rid, id string,
	req agentapi.SiteUpdate, repo *siterepo.Repo) (siterepo.Site, bool) {
	current, err := repo.GetSite(r.Context(), id)
	if err != nil {
		if errors.Is(err, siterepo.ErrNotFound) {
			writeSiteNotFound(w, rid)
		} else {
			s.writeSiteStoreError(w, rid, "site update lookup", err)
		}
		return siterepo.Site{}, false
	}
	target := SitePreconditionTarget{ID: current.ID, Version: current.ResourceVersion}
	if !RequireSitePrecondition(w, r, target, req.ExpectedVersion, rid) {
		return siterepo.Site{}, false
	}
	return current, true
}

// beginSiteUpdate normalizes, renders and records the pending version. Nothing
// here writes the host: a body that cannot become a configuration (422) or a
// version row that cannot be recorded (500) must leave both the file and the
// site row as the caller found them.
//
// The pending row goes first for the reason the create's does: a process that
// dies between the file write and the commit leaves a question (which version
// is on disk?) that P3c's reconciler can only answer if the version was
// recorded before the host was touched. base_version is the row's configuration
// version, the one the caller read.
func (s *APIServer) beginSiteUpdate(w http.ResponseWriter, r *http.Request, rid, id string,
	req agentapi.SiteUpdate, current siterepo.Site,
	repo *siterepo.Repo) (site.Site, siterepo.Version, string, bool) {
	rec, err := site.Normalize(siteUpdateInput(req, id), s.agent.site.opts.WebRoot)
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

// siteUpdateInput maps the wire body onto the model. The id comes from the path
// and everything else is exactly the create's mapping, so an update and a
// create cannot disagree about what an empty runtime or root means.
func siteUpdateInput(req agentapi.SiteUpdate, id string) site.Site {
	in := siteInput(req.SiteCreate)
	in.ID = id
	return in
}

// persistSiteUpdate writes the new metadata and commits the pending version.
//
// UpdateSiteWithVersion is the guarded write: it compares the resource version
// the handler read, so a row that moved in between is a 409 rather than an
// overwrite. The lock above makes it a last resort — reaching it takes a second
// writer of the same database — but the guard is what keeps the promise true if
// the node ever has one. It also moves version and resource_version by
// one, which CommitVersion then confirms: the pending number is exactly
// current+1, so the commit adds no second bump in the normal case.
//
// A failure here happens after the file is already serving the new
// configuration, so the answer is a 500 and never a rollback of a change that
// is on disk: the pending version stays pending and P3c's reconciler converges.
func (s *APIServer) persistSiteUpdate(w http.ResponseWriter, r *http.Request, rid string,
	repo *siterepo.Repo, rec site.Site, current siterepo.Site, version int) (siterepo.Site, bool) {
	row, err := repo.UpdateSiteWithVersion(r.Context(), siteRow(rec), current.ResourceVersion)
	if err != nil {
		switch {
		case errors.Is(err, siterepo.ErrVersionConflict):
			s.writeSiteUpdateConflict(w, r, rid, repo, rec.ID, current.ResourceVersion)
		case errors.Is(err, siterepo.ErrNotFound):
			writeSiteNotFound(w, rid)
		default:
			s.writeSiteUpdateStoreError(w, rid, "update site row", err)
		}
		return siterepo.Site{}, false
	}
	row, err = repo.CommitVersion(r.Context(), rec.ID, version)
	if err != nil {
		s.log.Error("agent api: site update commit failed", "id", rec.ID, "version", version, "err", err)
		writeAPIError(w, http.StatusInternalServerError, "internal",
			"the configuration is on the node but its version could not be committed; a reconcile will finish it", rid)
		return siterepo.Site{}, false
	}
	return row, true
}

// writeSiteUpdateConflict reports a row that moved between the read and the
// row update. The current values are re-read so the panel can show the version
// it lost to (§7.3). A re-read that fails is a 500 rather than a conflict with
// invented numbers: the caller must not be told which version to retry when the
// node cannot read it.
func (s *APIServer) writeSiteUpdateConflict(w http.ResponseWriter, r *http.Request, rid string,
	repo *siterepo.Repo, id string, expected int) {
	fresh, err := repo.GetSite(r.Context(), id)
	if err != nil {
		s.writeSiteUpdateStoreError(w, rid, "read site after conflict", err)
		return
	}
	writeAPIErrorDetails(w, http.StatusConflict, codeVersionConflict,
		fmt.Sprintf("site %s is at version %d, expected %d", id, fresh.ResourceVersion, expected), rid,
		map[string]any{
			"resource":         siteResource(id),
			"expected_version": expected,
			"current_version":  fresh.ResourceVersion,
			"current_etag":     siteETag(id, fresh.ResourceVersion),
		})
}

// failSiteUpdate reports a refused apply. The pending version becomes failed —
// the history keeps the attempt and its note — and the site row is left exactly
// as it was read: no metadata, version or resource version moved. Apply has
// already put the previous configuration file back, so the old site keeps
// serving and the new root, if the request asked for one, is simply unused.
func (s *APIServer) failSiteUpdate(w http.ResponseWriter, r *http.Request, rid string,
	repo *siterepo.Repo, id string, version int, res SiteApplyResult) {
	note := strings.TrimSpace(res.Code + ": " + res.Msg)
	if err := repo.MarkFailed(r.Context(), id, version, note); err != nil {
		s.log.Error("agent api: mark failed site version", "id", id, "version", version, "err", err)
	}
	s.writeSiteUpdateApplyFailure(w, rid, id, res)
}

// writeSiteUpdateApplyFailure is the 422 envelope of a refused configuration.
// It mirrors the create's: nginx's output is what an operator needs, trimmed and
// bounded so the error body never carries a full config dump.
func (s *APIServer) writeSiteUpdateApplyFailure(w http.ResponseWriter, rid, id string, res SiteApplyResult) {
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
	s.log.Error("agent api: site update apply failed", "id", id, "code", code, "err", msg)
	writeAPIErrorDetails(w, http.StatusUnprocessableEntity, code, msg, rid, details)
}

// writeSiteUpdateStoreError keeps the SQL error in the agent log. The driver's
// message may name the database file, so the wire gets a stable code instead.
func (s *APIServer) writeSiteUpdateStoreError(w http.ResponseWriter, rid, what string, err error) {
	s.log.Error("agent api: site update "+what, "err", err, "request_id", rid)
	writeAPIError(w, http.StatusInternalServerError, "internal",
		"cannot record the site in the agent database", rid)
}
