package agentcore

// P3b-6: POST /v1/sites/trash/{trash_id}/restore — a trashed site comes back.
//
// The trash row is the whole input: the site row snapshot (site_json), the
// configuration bytes captured at delete time (conf) and the configuration
// version it was serving (version). Restoring is a create whose row and
// history continue those counters rather than starting at 1:
//
//	read entry           404 trash_not_found, 409 restored, 410 expired
//	snapshot             site_json must name the trash entry's site           -> 500
//	free target          a site with that id is already back                  -> 409
//	site row             version = trash.Version+1, resource_version = snapshot.version+1
//	pending version      Conf = the trashed bytes, base = trash.Version       -> 500
//	apply (nginx -t)     version failed, site row removed, trash stays        -> 422
//	commit               the row's config version becomes current
//	mark restored        the entry stops being recoverable
//	purge                the archived file is removed (best effort, logged)
//
// The order mirrors the delete's (site_delete.go): the row and the version are
// written before the host is touched, so a process that dies mid-restore leaves
// a state the recovery routine can see rather than an applied file nobody can
// account for. A failed apply removes the row again — the trash entry is the
// only record that must survive, and it does.
//
// The trashed configuration is applied verbatim. Re-rendering it would produce
// different bytes than the site served before the delete, which is not a
// restore. The template provenance on the new version row is the snapshot's,
// so the history says which template the bytes came from.

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"saopanel/internal/core/siterepo"
	"saopanel/pkg/agentapi"
)

// siteTrashRestoreResult is the answer to a successful restore: the site in the
// same shape GET /v1/sites/{id} returns, plus the trash handle it came from.
// The site fields are promoted into the envelope's data object by embedding, so
// a client that can read a site can read this without a second shape.
type siteTrashRestoreResult struct {
	agentapi.Site
	TrashID string `json:"trash_id"`
}

// handleSiteTrashRestore answers the restore route. It writes nothing before
// the entry is known to be restorable and the target id is free: a refused
// request must leave the trash shelf and the site surface exactly as they were.
func (s *APIServer) handleSiteTrashRestore(w http.ResponseWriter, r *http.Request, trashID, rid string) {
	repo := siterepo.New(s.db.SQL(), s.agent.NodeID(), s.now)
	entry, ok := s.readSiteTrashRestore(w, r, rid, repo, trashID)
	if !ok {
		return
	}
	// The same per-site lock as create, update and delete: a restore racing a
	// delete or an update of the same id must see one order.
	unlock := lockSiteUpdate(entry.SiteID)
	defer unlock()
	// Re-read under the lock: a second restore of the same entry may have
	// finished while this request waited, and its answer must be the lifecycle
	// state the lock now protects (trash_conflict, not already_exists).
	entry, ok = s.readSiteTrashRestore(w, r, rid, repo, trashID)
	if !ok {
		return
	}

	snapshot, ok := decodeSiteTrashSnapshot(w, rid, entry)
	if !ok {
		return
	}
	if !s.requireSiteRestoreTargetFree(w, r, rid, repo, entry.SiteID) {
		return
	}
	pending, ok := s.beginSiteTrashRestore(w, r, rid, repo, entry, snapshot)
	if !ok {
		return
	}
	res := s.agent.site.Apply(r.Context(),
		SiteApplyRequest{ID: entry.SiteID, Conf: entry.Conf, Root: snapshot.Root})
	if !res.OK {
		s.failSiteTrashRestore(w, r, rid, repo, entry.SiteID, pending.Version, res)
		return
	}
	row, ok := s.commitSiteTrashRestore(w, r, rid, repo, entry, pending.Version)
	if !ok {
		return
	}
	s.purgeSiteTrashAfterRestore(r, entry)

	out := siteWireFromRepo(row)
	w.Header().Set("ETag", out.ETag)
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{
		OK: true, Data: siteTrashRestoreResult{Site: out, TrashID: entry.ID},
		RequestID: rid,
	})
}

// readSiteTrashRestore loads the entry and answers its three lifecycle states.
// A missing entry is 404; an entry that was already restored is 409 (the second
// caller did not re-create anything); one past its window is 410 and is never
// silently accepted, because the sweeper may delete its files at any moment.
func (s *APIServer) readSiteTrashRestore(w http.ResponseWriter, r *http.Request,
	rid string, repo *siterepo.Repo, trashID string) (siterepo.Trash, bool) {
	entry, err := repo.GetTrash(r.Context(), trashID)
	if err != nil {
		if errors.Is(err, siterepo.ErrNotFound) {
			writeAPIError(w, http.StatusNotFound, "trash_not_found",
				"no trash entry with that id exists on this node", rid)
			return siterepo.Trash{}, false
		}
		s.log.Error("agent api: site trash restore lookup", "trash_id", trashID, "err", err)
		writeAPIError(w, http.StatusInternalServerError, "internal",
			"cannot read the trash entry", rid)
		return siterepo.Trash{}, false
	}
	if entry.Restored() {
		writeAPIErrorDetails(w, http.StatusConflict, "trash_conflict",
			"this trash entry was already restored", rid,
			map[string]any{"trash_id": trashID, "reason": "restored"})
		return siterepo.Trash{}, false
	}
	if entry.Expired(s.now()) {
		writeAPIErrorDetails(w, http.StatusGone, "trash_expired",
			"this trash entry is past its retention window and can no longer be restored", rid,
			map[string]any{
				"trash_id":   trashID,
				"expires_at": entry.ExpiresAt.UTC().Format(time.RFC3339),
			})
		return siterepo.Trash{}, false
	}
	return entry, true
}

// decodeSiteTrashSnapshot reads the site row the delete recorded. site_json is
// written from siteWireFromRepo, so it decodes as agentapi.Site; a snapshot
// that is unreadable or names another site is a broken row, not the caller's
// request, and must not create a site under the wrong id.
func decodeSiteTrashSnapshot(w http.ResponseWriter, rid string,
	entry siterepo.Trash) (agentapi.Site, bool) {
	var snapshot agentapi.Site
	if err := json.Unmarshal([]byte(entry.SiteJSON), &snapshot); err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal",
			"the trash entry's site snapshot is not readable", rid)
		return agentapi.Site{}, false
	}
	if snapshot.ID != entry.SiteID {
		writeAPIError(w, http.StatusInternalServerError, "internal",
			"the trash entry's snapshot names another site", rid)
		return agentapi.Site{}, false
	}
	return snapshot, true
}

// requireSiteRestoreTargetFree refuses a restore whose site id is already back.
// It answers 409 already_exists before anything is written: the caller asked to
// re-create a resource that exists, and overwriting it would destroy a site the
// operator created after the delete.
func (s *APIServer) requireSiteRestoreTargetFree(w http.ResponseWriter, r *http.Request,
	rid string, repo *siterepo.Repo, id string) bool {
	_, err := repo.GetSite(r.Context(), id)
	switch {
	case err == nil:
		writeAPIErrorDetails(w, http.StatusConflict, codeAlreadyExists,
			"a site with that id already exists on this node", rid,
			map[string]any{"resource": siteResource(id), "reason": "site_exists"})
		return false
	case errors.Is(err, siterepo.ErrNotFound):
		return true
	default:
		s.writeSiteStoreError(w, rid, "site restore target lookup", err)
		return false
	}
}

// beginSiteTrashRestore writes the row and the pending version, in that order.
// RestoreSite receives the two numbers the restore chooses — the next
// configuration version and the next resource version — because neither is the
// create's 1/1. CreatePending then allocates MAX(version)+1, which is the same
// number when the history survived the delete (it always does: DeleteSiteTx
// keeps it). A failure after the row was inserted removes it again.
func (s *APIServer) beginSiteTrashRestore(w http.ResponseWriter, r *http.Request,
	rid string, repo *siterepo.Repo, entry siterepo.Trash,
	snapshot agentapi.Site) (siterepo.Version, bool) {
	configVersion := entry.Version + 1
	resourceVersion := snapshot.Version + 1
	if configVersion < 1 {
		configVersion = 1
	}
	if resourceVersion < 2 {
		resourceVersion = 2
	}
	_, err := repo.RestoreSite(r.Context(), siteRowFromTrash(snapshot),
		configVersion, resourceVersion)
	if err != nil {
		if errors.Is(err, siterepo.ErrExists) {
			writeAPIErrorDetails(w, http.StatusConflict, codeAlreadyExists,
				"a site with that id already exists on this node", rid,
				map[string]any{"resource": siteResource(entry.SiteID), "reason": "site_exists"})
			return siterepo.Version{}, false
		}
		s.writeSiteStoreError(w, rid, "restore site row", err)
		return siterepo.Version{}, false
	}
	pending, err := repo.CreatePending(r.Context(), siterepo.Version{
		SiteID: entry.SiteID, Template: snapshot.Template,
		TemplateVersion: snapshot.TemplateVersion,
		Conf:            entry.Conf, SHA256: entry.SHA256,
		BaseVersion: entry.Version,
		Actor:       apiLocalAdminActor, Tool: apiToolSitesRestore,
		ApprovalID: s.siteCreateApprovalID(r),
	})
	if err != nil {
		// The row is not usable without a version: remove it again so a failed
		// restore does not leave a site nobody can serve or read a history for.
		s.deleteRestoredSiteRow(r, repo, entry.SiteID, "record version failed")
		s.writeSiteStoreError(w, rid, "restore site version", err)
		return siterepo.Version{}, false
	}
	return pending, true
}

// commitSiteTrashRestore promotes the pending version and closes the entry.
// CommitVersion makes the new configuration the current one and moves the row's
// config version to it; the restore already set resource_version, so no second
// bump happens. MarkRestored is the point of no return: the entry must not look
// recoverable after its site exists again.
func (s *APIServer) commitSiteTrashRestore(w http.ResponseWriter, r *http.Request,
	rid string, repo *siterepo.Repo, entry siterepo.Trash, version int) (siterepo.Site, bool) {
	row, err := repo.CommitVersion(r.Context(), entry.SiteID, version)
	if err != nil {
		s.log.Error("agent api: site trash restore commit failed",
			"trash_id", entry.ID, "site_id", entry.SiteID, "version", version, "err", err)
		writeAPIError(w, http.StatusInternalServerError, "internal",
			"the configuration is on the node but its version could not be committed; a reconcile will finish it", rid)
		return siterepo.Site{}, false
	}
	if err := repo.MarkRestored(r.Context(), entry.ID); err != nil {
		s.log.Error("agent api: mark trash restored", "trash_id", entry.ID, "err", err)
		writeAPIError(w, http.StatusInternalServerError, "internal",
			"the site is restored but its trash entry could not be marked; a reconcile will finish it", rid)
		return siterepo.Site{}, false
	}
	return row, true
}

// failSiteTrashRestore reports a refused apply. The pending version becomes
// failed, the site row is removed again, and the trash entry is left untouched:
// the snapshot is the only record that must survive a failed restore, and a
// retry must find it exactly as it was.
func (s *APIServer) failSiteTrashRestore(w http.ResponseWriter, r *http.Request,
	rid string, repo *siterepo.Repo, id string, version int, res SiteApplyResult) {
	note := strings.TrimSpace(res.Code + ": " + res.Msg)
	if err := repo.MarkFailed(r.Context(), id, version, note); err != nil {
		s.log.Error("agent api: mark failed site trash restore",
			"id", id, "version", version, "err", err)
	}
	s.deleteRestoredSiteRow(r, repo, id, "apply failed")
	s.writeSiteRestoreApplyFailure(w, rid, id, res)
}

// deleteRestoredSiteRow removes the row a failed restore inserted. It is best
// effort and logged: the response is answering the real failure, and a row that
// survives with no current version is visible to P3c's reconciler.
func (s *APIServer) deleteRestoredSiteRow(r *http.Request, repo *siterepo.Repo, id, what string) {
	if err := repo.DeleteSiteTx(r.Context(), id); err != nil && !errors.Is(err, siterepo.ErrNotFound) {
		s.log.Error("agent api: remove restored site row after "+what, "id", id, "err", err)
	}
}

// purgeSiteTrashAfterRestore removes the archived configuration the entry kept.
// The restore itself is already committed, so a purge failure is a warning and
// not a failed request: the file is an orphan under the trash directory and the
// row is already marked restored.
func (s *APIServer) purgeSiteTrashAfterRestore(r *http.Request, entry siterepo.Trash) {
	if res := s.agent.site.PurgeTrash(r.Context(), entry.SiteID); !res.OK {
		s.log.Warn("agent api: purge trashed configuration after restore",
			"trash_id", entry.ID, "site_id", entry.SiteID, "code", res.Code, "err", res.Msg)
	}
}

// siteRowFromTrash maps the wire snapshot back to the repository row. The two
// version counters are left zero: the caller computes them and RestoreSite
// takes them as arguments. created_at is kept so the restored row does not
// claim it was created today.
func siteRowFromTrash(s agentapi.Site) siterepo.Site {
	return siterepo.Site{
		ID: s.ID, Name: s.Name, Domains: s.Domains, Root: s.Root,
		Runtime: s.Runtime, Listen: s.Listen,
		Template: s.Template, TemplateVersion: s.TemplateVersion,
		TLS: s.TLS, ForceHTTPS: s.ForceHTTPS, HSTS: s.HSTS,
		PHPVersion: s.PHPVersion, Upstream: s.Upstream, Category: s.Category,
		CreatedAt: s.CreatedAt,
	}
}
