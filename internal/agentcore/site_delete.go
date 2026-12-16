package agentcore

// P3b-6: DELETE /v1/sites/{id} — a site becomes a trash entry, not a hole.
//
// A delete spans three stores, and the design (agent-api §7.4) fixes the order:
//
//	confirm + precondition  nothing is written                          -> 422/428/409
//	read the row            404 before any version comparison            -> 404
//	trash row               the snapshot is written before the host moves  -> 500
//	archive (move + nginx)  the row is removed again, the file is put back  -> 422/500
//	site row + bindings     one transaction; nothing is written on failure  -> 500
//
// The trash row goes before Archive for the reason the create's pending version
// goes before Apply: a process that dies mid-delete leaves a trash entry the
// recovery routine can see (ListUnrestored), where a moved file with no row
// would be invisible.
//
// The database bindings (sp_site_databases) leave with the row, in the same
// transaction: a binding is a link to a site, and the node schema has no
// foreign key to retire it (agent-data-ownership §3.3). One transaction makes
// "the site is gone" and "nothing links to it" the same fact — an archive the
// host refuses never reaches the transaction, and a store that fails inside it
// leaves the row and its bindings together. The purge route deletes no site
// row, so it has nothing to clean here: a trashed site's bindings went when the
// site was trashed.
//
// The web root is never touched — it was never the database's to delete — and
// the version history survives the row delete, so "we deleted this site" does
// not also erase the configurations it served.
//
// The two DELETE routes share runWrite and sites.delete (api_approval.go); this
// file owns the item route, site_trash_write.go the purge.

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"saopanel/internal/core/siterepo"
	"saopanel/pkg/agentapi"
)

// handleSiteDelete answers DELETE /v1/sites/{id}. The path names the target;
// the body only confirms it (confirm) and may repeat the version the caller
// read (expected_version).
func (s *APIServer) handleSiteDelete(w http.ResponseWriter, r *http.Request, id, rid string) {
	req, ok := decodeSiteDeleteBody(w, r, rid)
	if !ok {
		return
	}
	// Same per-site lock as the update: a delete racing an update must see one
	// order, and the guarded row write is the last resort, not the plan.
	unlock := lockSiteUpdate(id)
	defer unlock()

	repo := siterepo.New(s.db.SQL(), s.agent.NodeID(), s.now)
	current, ok := s.readSiteDeleteTarget(w, r, rid, id, req, repo)
	if !ok {
		return
	}
	conf, ok := s.readSiteDeleteConf(w, r, rid, repo, current)
	if !ok {
		return
	}
	entry, err := s.newSiteTrashEntry(r, current, conf)
	if err != nil {
		s.writeSiteDeleteStoreError(w, rid, "build trash snapshot", err)
		return
	}
	if err := repo.InsertTrash(r.Context(), entry); err != nil {
		s.writeSiteDeleteStoreError(w, rid, "record trash entry", err)
		return
	}
	res := s.agent.site.Archive(r.Context(), id)
	if !res.OK {
		s.rollbackSiteTrash(r.Context(), repo, entry.ID, "archive failed")
		s.writeSiteDeleteArchiveFailure(w, rid, id, res)
		return
	}
	if err := repo.DeleteSiteWithBindingsTx(r.Context(), id); err != nil {
		// The file is already in the trash and nginx stopped serving it. Put
		// both back before reporting the 500: a site whose row survived a
		// failed delete must still be serving, and the transaction rolled its
		// database bindings back with the row, so the site keeps its links too.
		// The lock makes a "row vanished between read and delete" race
		// impossible inside this process, so the failure is the store's, not
		// the caller's.
		s.unarchiveSiteAfterFailedDelete(r.Context(), id)
		s.rollbackSiteTrash(r.Context(), repo, entry.ID, "site row delete failed")
		s.writeSiteDeleteStoreError(w, rid, "delete site row", err)
		return
	}
	out := agentapi.SiteDeleteResult{
		TrashID:   entry.ID,
		SiteID:    entry.SiteID,
		ExpiresAt: entry.ExpiresAt.UTC(),
		ETag:      siteTrashETag(entry.ID, entry.Version),
	}
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{OK: true, Data: out, RequestID: rid})
}

// readSiteDeleteTarget reads the row and applies §7.2. A missing site is 404
// before the precondition is consulted: there is no version to compare on a
// resource that does not exist (§7.4: "删除已删除资源：404").
func (s *APIServer) readSiteDeleteTarget(w http.ResponseWriter, r *http.Request, rid, id string,
	req agentapi.SiteDelete, repo *siterepo.Repo) (siterepo.Site, bool) {
	current, err := repo.GetSite(r.Context(), id)
	if err != nil {
		if errors.Is(err, siterepo.ErrNotFound) {
			writeSiteNotFound(w, rid)
		} else {
			s.writeSiteDeleteStoreError(w, rid, "read site", err)
		}
		return siterepo.Site{}, false
	}
	target := SitePreconditionTarget{ID: current.ID, Version: current.ResourceVersion}
	if !RequireSitePrecondition(w, r, target, req.ExpectedVersion, rid) {
		return siterepo.Site{}, false
	}
	return current, true
}

// readSiteDeleteConf reads the configuration version the row points at. That
// is the bytes the trash keeps: the snapshot must be the file that is serving
// right now, not a version the caller guessed.
func (s *APIServer) readSiteDeleteConf(w http.ResponseWriter, r *http.Request, rid string,
	repo *siterepo.Repo, current siterepo.Site) (siterepo.Version, bool) {
	version, err := repo.GetVersion(r.Context(), current.ID, current.Version)
	if err != nil {
		// The row names a configuration version that is not in the history.
		// Deleting would archive a file nobody can prove is the current one.
		s.log.Error("agent api: site delete read configuration",
			"id", current.ID, "version", current.Version, "err", err)
		writeAPIError(w, http.StatusInternalServerError, "internal",
			"the site's current configuration version cannot be read", rid)
		return siterepo.Version{}, false
	}
	return version, true
}

// newSiteTrashEntry builds the row the delete records: the site row as wire
// JSON (the shape a later restore re-creates), the configuration bytes, and the
// retention the design fixed (30 days from the deletion).
//
// DeletedAt is truncated to milliseconds so the row and the response name the
// same instant: InsertTrash stores UnixMilli, and the response echoes what the
// row holds.
func (s *APIServer) newSiteTrashEntry(r *http.Request, current siterepo.Site,
	conf siterepo.Version) (siterepo.Trash, error) {
	snapshot, err := json.Marshal(siteWireFromRepo(current))
	if err != nil {
		return siterepo.Trash{}, err
	}
	now := time.UnixMilli(s.now().UTC().UnixMilli()).UTC()
	return siterepo.Trash{
		ID: "trash_" + randomID(), SiteID: current.ID,
		SiteJSON: string(snapshot), Conf: conf.Conf, SHA256: conf.SHA256,
		Version: current.Version, DeletedAt: now,
		ExpiresAt: now.AddDate(0, 0, siterepo.MaxTrashDays),
		Actor:     apiLocalAdminActor, Tool: apiToolSitesDelete,
		ApprovalID: s.siteCreateApprovalID(r),
	}, nil
}

// rollbackSiteTrash removes the trash row a failed delete wrote. It is best
// effort and logged: the caller is already answering the real failure, and a
// row that survives is visible to P3c's recovery routine as an entry with no
// site, which is exactly the state it repairs.
func (s *APIServer) rollbackSiteTrash(ctx context.Context, repo *siterepo.Repo, trashID, what string) {
	if err := repo.DeleteTrash(ctx, trashID); err != nil && !errors.Is(err, siterepo.ErrNotFound) {
		s.log.Error("agent api: roll back trash row after "+what, "trash_id", trashID, "err", err)
	}
}

// unarchiveSiteAfterFailedDelete puts the configuration file back when the row
// deletion failed. The trash file stays too (Unarchive keeps its copy), so a
// retry has both the row and the file.
func (s *APIServer) unarchiveSiteAfterFailedDelete(ctx context.Context, id string) {
	res := s.agent.site.Unarchive(ctx, id)
	if !res.OK {
		s.log.Error("agent api: site unarchive after failed delete",
			"id", id, "code", res.Code, "err", res.Msg)
	}
}

// writeSiteDeleteArchiveFailure reports a refused archive. A configuration
// nginx will not accept without the site is the request's problem (422, like an
// apply failure); a filesystem or trash-store failure is ours (500).
func (s *APIServer) writeSiteDeleteArchiveFailure(w http.ResponseWriter, rid, id string,
	res SiteArchiveResult) {
	code := res.Code
	if code == "" {
		code = "internal"
	}
	msg := strings.TrimSpace(res.Msg)
	if msg == "" {
		msg = "the host refused to archive the site configuration"
	}
	details := map[string]any{"resource": siteResource(id), "restored": res.Restored}
	if output := truncateSiteOutput(res.Output); output != "" {
		details["output"] = output
	}
	status := http.StatusInternalServerError
	switch code {
	case "nginx_test_failed", "nginx_reload_failed", "rollback_invalid":
		status = http.StatusUnprocessableEntity
	}
	s.log.Error("agent api: site delete archive failed", "id", id, "code", code, "err", msg)
	writeAPIErrorDetails(w, status, code, msg, rid, details)
}

// writeSiteDeleteStoreError keeps the SQL error in the agent log. The driver's
// message may name the database file, so the wire gets a stable code instead.
func (s *APIServer) writeSiteDeleteStoreError(w http.ResponseWriter, rid, what string, err error) {
	s.log.Error("agent api: site delete "+what, "err", err, "request_id", rid)
	writeAPIError(w, http.StatusInternalServerError, "internal",
		"cannot record the delete in the agent database", rid)
}

// decodeSiteDeleteBody reads the small body and enforces §4.7 a second time.
// The approval verifier already checked confirm (and the bytes it hashed are
// these same bytes), but approval can be disabled on a test or break-glass node
// and the handler must never run a destructive write on an unconfirmed target.
//
// confirmTarget derives the expected confirm from the route, not from the
// caller: on DELETE /v1/sites/{id} that is the site id, on
// DELETE /v1/sites/trash/{trash_id} the trash id.
func decodeSiteDeleteBody(w http.ResponseWriter, r *http.Request, rid string) (agentapi.SiteDelete, bool) {
	var req agentapi.SiteDelete
	raw, ok := readSiteDeleteBody(w, r, rid)
	if !ok {
		return req, false
	}
	if !requireConfirm(w, r, apiToolSitesDelete, raw, rid) {
		return req, false
	}
	if err := json.Unmarshal(raw, &req); err != nil {
		writeAPIError(w, http.StatusUnprocessableEntity, codeArgsInvalid,
			"request body is not valid JSON", rid)
		return req, false
	}
	return req, true
}

// readSiteDeleteBody buffers the body under the JSON endpoint bound. A DELETE
// carries a confirm and at most expected_version: 64 KiB is three orders of
// magnitude above that, and the bound is what keeps a chunked body honest.
func readSiteDeleteBody(w http.ResponseWriter, r *http.Request, rid string) ([]byte, bool) {
	if r.Body == nil {
		return nil, true
	}
	if r.ContentLength > siteCreateBodyMaxBytes {
		writePayloadTooLarge(w, rid, "request body exceeds the JSON endpoint limit")
		return nil, false
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, siteCreateBodyMaxBytes))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writePayloadTooLarge(w, rid, "request body exceeds the JSON endpoint limit")
			return nil, false
		}
		writeAPIError(w, http.StatusInternalServerError, "internal",
			"cannot read request body", rid)
		return nil, false
	}
	return raw, true
}
