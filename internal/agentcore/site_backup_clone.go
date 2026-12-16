package agentcore

// P3c: POST /v1/sites/{id}/backups/{backup_id}/clone — create a new site from
// one backup of another site.
//
// A clone is not a restore. The source site, its configuration and its root are
// never written: the archive is read, and a new site gets a new id, a new root
// and its own version 1. The configuration is re-rendered from the snapshot
// model under the new id/name/domains/root, not copied from the archive; the
// render is the only way the file can name the clone. The TLS/force_https/hsts
// flags travel with the snapshot, so the rendered file keeps the HTTPS shape
// the source had.
//
//	body                    bad JSON / invalid model       -> 422
//	new id                  source or live site            -> 409
//	backup row              unknown/cross-site/retired     -> 404
//	                        not ready / archive missing    -> 409
//	snapshot + normalize    unreadable snapshot            -> 500
//	stage + root copy       extract, merge (never delete)  -> 500
//	site row + pending      CreateSite 1/1, base 0         -> 409 / 500
//	apply (nginx -t)        refused                        -> 422, row removed
//	commit                  201 + Location + ETag
//
// On any failure after the site row exists, the row is removed again and the
// root this call created is removed best effort; a root that already existed is
// left in place because a partial merge cannot be undone safely.

import (
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"saopanel/internal/core/siterepo"
	"saopanel/internal/site"
	"saopanel/pkg/agentapi"
)

// handleSiteBackupClone answers the clone POST. It reads the archive only after
// the target id is known to be new, so a refused request stages and renders
// nothing.
func (s *APIServer) handleSiteBackupClone(w http.ResponseWriter, r *http.Request,
	id, backupID, rid string) {
	var req agentapi.SiteBackupClone
	if !decodeSiteCreateBody(w, r, rid, &req) {
		return
	}
	repo := siterepo.New(s.db.SQL(), s.agent.NodeID(), s.now)
	backup, ok := s.readSiteBackupCloneTarget(w, r, rid, repo, id, backupID)
	if !ok {
		return
	}
	rec, ok := s.normalizeSiteBackupClone(w, rid, id, req, backup)
	if !ok {
		return
	}
	// The new id's lock: two clones of one archive cannot both pass the free
	// check and race for the same row/root.
	unlock := lockSiteUpdate(rec.ID)
	defer unlock()
	if !s.requireSiteRestoreTargetFree(w, r, rid, repo, rec.ID) {
		return
	}
	staged, cleanup, ok := s.stageSiteBackupRestore(w, r, rid, backup)
	if !ok {
		return
	}
	defer cleanup()
	conf, sha, err := s.renderSiteCreate(rec)
	if err != nil {
		writeSiteArgsError(w, rid, err)
		return
	}
	created, ok := s.copySiteBackupCloneRoot(w, rid, staged.Dir, rec.Root)
	if !ok {
		return
	}
	pending, ok := s.beginSiteBackupClone(w, r, rid, repo, rec, conf, sha)
	if !ok {
		s.removeSiteBackupCloneRoot(rec.Root, created, "row refused")
		return
	}
	res := s.agent.site.Apply(r.Context(),
		SiteApplyRequest{ID: rec.ID, Conf: conf, Root: rec.Root})
	if !res.OK {
		s.failSiteBackupClone(w, r, rid, repo, rec.ID, pending.Version, rec.Root, created, res)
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

// readSiteBackupCloneTarget resolves the archive row. A missing id, another
// site's id and a retired row are one 404; a row that is not ready is a 409.
func (s *APIServer) readSiteBackupCloneTarget(w http.ResponseWriter, r *http.Request,
	rid string, repo *siterepo.Repo, id, backupID string) (siterepo.Backup, bool) {
	backup, err := repo.GetBackup(r.Context(), backupID)
	if err != nil {
		if errors.Is(err, siterepo.ErrNotFound) {
			writeAPIBackupNotFound(w, rid)
		} else {
			s.writeSiteStoreError(w, rid, "site backup clone lookup", err)
		}
		return siterepo.Backup{}, false
	}
	if backup.SiteID != id || backup.State == siterepo.BackupDeleted ||
		backup.DeletedAt != nil {
		writeAPIBackupNotFound(w, rid)
		return siterepo.Backup{}, false
	}
	if backup.State != siterepo.BackupReady {
		writeAPIErrorDetails(w, http.StatusConflict, codeSiteBackupNotReady,
			"the backup is not ready to clone", rid,
			map[string]any{"resource": siteResource(id), "backup": backup.ID,
				"state": backup.State})
		return siterepo.Backup{}, false
	}
	return backup, true
}

// normalizeSiteBackupClone decodes the snapshot and applies the body's
// overrides. The snapshot is the base so runtime/template/TLS survive; id is
// replaced, name/domains are replaced only when given, and root is always the
// body's (empty becomes Normalize's <web_root>/<id>).
func (s *APIServer) normalizeSiteBackupClone(w http.ResponseWriter, rid, sourceID string,
	req agentapi.SiteBackupClone, backup siterepo.Backup) (site.Site, bool) {
	var snapshot agentapi.Site
	err := json.Unmarshal([]byte(backup.SiteJSON), &snapshot)
	if err != nil || snapshot.ID != backup.SiteID {
		s.log.Error("agent api: site backup clone snapshot",
			"backup", backup.ID, "err", err)
		writeAPIError(w, http.StatusInternalServerError, "internal",
			"the backup's site snapshot is not readable", rid)
		return site.Site{}, false
	}
	rec, err := site.Normalize(cloneBaseSite(snapshot, req), s.agent.site.opts.WebRoot)
	if err != nil {
		writeSiteArgsError(w, rid, err)
		return site.Site{}, false
	}
	if rec.ID == sourceID {
		writeAPIErrorDetails(w, http.StatusConflict, codeAlreadyExists,
			"a clone needs a new site id", rid,
			map[string]any{"resource": siteResource(rec.ID), "reason": "source_site"})
		return site.Site{}, false
	}
	return rec, true
}

// cloneBaseSite maps the snapshot onto the model and applies the body. Name and
// Domains keep the snapshot's value when absent; Root always comes from the
// request so an empty body root cannot point the clone at the source's tree.
func cloneBaseSite(snapshot agentapi.Site, req agentapi.SiteBackupClone) site.Site {
	rec := site.Site{
		ID: req.ID, Name: snapshot.Name, Category: snapshot.Category,
		Domains: snapshot.Domains, Root: req.Root,
		Runtime: site.Runtime(snapshot.Runtime), Listen: snapshot.Listen,
		Template: snapshot.Template, TemplateVersion: snapshot.TemplateVersion,
		TLS: snapshot.TLS, ForceHTTPS: snapshot.ForceHTTPS, HSTS: snapshot.HSTS,
		PHPVersion: snapshot.PHPVersion, Upstream: snapshot.Upstream,
	}
	if req.Name != "" {
		rec.Name = req.Name
	}
	if req.Domains != nil {
		rec.Domains = req.Domains
	}
	return rec
}

// copySiteBackupCloneRoot merges the archived root/ into the new root. The
// second result says this call created the destination tree: only that tree is
// removed when a later step fails, and nothing under an existing root is ever
// deleted. The copy itself skips symlinks and non-regular files.
func (s *APIServer) copySiteBackupCloneRoot(w http.ResponseWriter, rid,
	stagedDir, root string) (bool, bool) {
	info, err := os.Stat(root)
	created := errors.Is(err, fs.ErrNotExist)
	if err != nil && !created {
		s.log.Error("agent api: site backup clone root", "root", root, "err", err)
		writeAPIError(w, http.StatusInternalServerError, "internal",
			"cannot inspect the new site root", rid)
		return false, false
	}
	if info != nil && !info.IsDir() {
		writeAPIError(w, http.StatusInternalServerError, "internal",
			"the new site root is not a directory", rid)
		return false, false
	}
	// The new root may not exist yet; the merge below opens files relative to
	// it, and a config-only archive still needs the directory Apply will use.
	if err := os.MkdirAll(root, siteBackupRestoreDirMode); err != nil {
		s.log.Error("agent api: site backup clone root create", "root", root, "err", err)
		s.removeSiteBackupCloneRoot(root, created, "root create failed")
		writeAPIError(w, http.StatusInternalServerError, "internal",
			"cannot create the new site root", rid)
		return false, false
	}
	if err := restoreSiteRootTree(filepath.Join(stagedDir, siteBackupRootName), root); err != nil {
		s.log.Error("agent api: site backup clone root copy", "root", root, "err", err)
		s.removeSiteBackupCloneRoot(root, created, "copy failed")
		writeAPIError(w, http.StatusInternalServerError, "internal",
			"cannot copy the backed-up site root to the new site", rid)
		return false, false
	}
	return created, true
}

// beginSiteBackupClone writes the site row and its pending version: CreateSite
// fixes 1/1, CreatePending allocates version 1 with base 0, and the commit then
// confirms that same 1 without a second bump. A failure after the row insert
// removes the row again.
func (s *APIServer) beginSiteBackupClone(w http.ResponseWriter, r *http.Request,
	rid string, repo *siterepo.Repo, rec site.Site,
	conf, sha string) (siterepo.Version, bool) {
	ctx := r.Context()
	if _, err := repo.CreateSite(ctx, siteRow(rec)); err != nil {
		if errors.Is(err, siterepo.ErrExists) {
			writeAPIErrorDetails(w, http.StatusConflict, codeAlreadyExists,
				"a site with this id already exists", rid,
				map[string]any{"resource": siteResource(rec.ID)})
		} else {
			s.writeSiteCreateStoreError(w, rid, "create clone site", err)
		}
		return siterepo.Version{}, false
	}
	pending, err := repo.CreatePending(ctx, siterepo.Version{
		SiteID: rec.ID, Template: rec.Template, TemplateVersion: rec.TemplateVersion,
		Conf: conf, SHA256: sha, BaseVersion: 0,
		Actor: apiLocalAdminActor, Tool: apiToolSitesBackupClone,
		ApprovalID: s.siteCreateApprovalID(r),
	})
	if err != nil {
		s.deleteSiteCreateRow(ctx, repo, rec.ID, "pending version failed")
		s.writeSiteCreateStoreError(w, rid, "record clone version", err)
		return siterepo.Version{}, false
	}
	return pending, true
}

// failSiteBackupClone reports a refused apply and undoes the clone: the pending
// version becomes failed (the history keeps the attempt), the site row is
// removed, and the root this call created is removed best effort. Apply has
// already put back the previous file, which for a new id means removing it.
func (s *APIServer) failSiteBackupClone(w http.ResponseWriter, r *http.Request,
	rid string, repo *siterepo.Repo, id string, version int, root string,
	created bool, res SiteApplyResult) {
	note := strings.TrimSpace(res.Code + ": " + res.Msg)
	if err := repo.MarkFailed(r.Context(), id, version, note); err != nil {
		s.log.Error("agent api: mark failed clone version", "id", id, "version", version, "err", err)
	}
	s.deleteSiteCreateRow(r.Context(), repo, id, "apply failed")
	s.removeSiteBackupCloneRoot(root, created, "apply failed")
	s.writeSiteApplyFailure(w, rid, id, res)
}

// removeSiteBackupCloneRoot removes only the tree this call created. A root
// that already existed may contain the operator's files or a partial merge, so
// it is left alone; the failure is logged and never becomes a second error.
func (s *APIServer) removeSiteBackupCloneRoot(root string, created bool, why string) {
	if !created || root == "" {
		return
	}
	if err := os.RemoveAll(root); err != nil {
		s.log.Warn("agent api: remove cloned site root after "+why, "root", root, "err", err)
	}
}
