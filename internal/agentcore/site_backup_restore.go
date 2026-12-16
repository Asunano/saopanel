package agentcore

// P3c/P4d-6c: POST /v1/sites/{id}/backups/{backup_id}/restore — put a backup's
// configuration, site root and bundled databases back on the node. The body
// repeats the backup id in `confirm` (§3.7, §4.7).
//
//	confirm + row lookup  unknown/cross-site/retired 404, not ready 409
//	extract into work     archive missing 409, other failures 500
//	database manifest     absent -> old bundle; missing row/dump 409
//	                      imports 500 (site untouched)
//	copy root/            O_CREATE|O_TRUNC, no deletion, 500 on error
//	pending + apply       failed apply marks the row and answers 422
//	row + commit          409 on a moved row, 500 on the rest
//	bind databases        500 over a site that is already restored
//
// Simplifications: no clone/rename and no If-Match.

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"

	"saopanel/internal/archive"
	"saopanel/internal/core/siterepo"
	"saopanel/internal/site"
	"saopanel/pkg/agentapi"
)

// Stable codes of this route (§5.4); backup_archive_missing is a ready row
// whose bytes are gone.
const (
	codeSiteBackupNotReady    = "backup_not_ready"
	codeSiteBackupNoArchive   = "backup_archive_missing"
	siteBackupRestoreDirMode  = 0o755
	siteBackupRestoreFileMode = 0o644
)

// siteBackupStaging is the extracted tree and its configuration bytes.
type siteBackupStaging struct {
	Dir  string
	Conf string
}

// handleSiteBackupRestore answers the restore POST.
func (s *APIServer) handleSiteBackupRestore(w http.ResponseWriter, r *http.Request,
	id, backupID, rid string) {
	req, ok := decodeSiteBackupRestoreBody(w, r, rid)
	if !ok {
		return
	}
	if !requireSiteBackupRestoreConfirm(w, req, backupID, rid) {
		return
	}
	// The update's per-site lock: a restore racing any other site write is one
	// order, and the guarded row write below is the last resort.
	unlock := lockSiteUpdate(id)
	defer unlock()

	repo := siterepo.New(s.db.SQL(), s.agent.NodeID(), s.now)
	backup, ok := s.readSiteBackupRestoreTarget(w, r, rid, repo, id, backupID)
	if !ok {
		return
	}
	staged, cleanup, ok := s.stageSiteBackupRestore(w, r, rid, backup)
	if !ok {
		return
	}
	defer cleanup()
	current, ok := s.readSiteBackupRestoreSite(w, r, rid, repo, id)
	if !ok {
		return
	}
	// P4d-6c: databases import before the root/apply; the returned plans are
	// the bindings written after the commit.
	dbPlans, ok := s.importSiteRestoreDatabases(w, r, rid, staged.Dir)
	if !ok {
		return
	}
	if !s.restoreSiteBackupRoot(w, rid, staged, current) {
		return
	}
	pending, ok := s.beginSiteBackupRestore(w, r, rid, repo, current, backup, staged)
	if !ok {
		return
	}
	res := s.agent.site.Apply(r.Context(),
		SiteApplyRequest{ID: id, Conf: staged.Conf, Root: current.Root})
	if !res.OK {
		s.failSiteRestore(w, r, rid, repo, id, pending.Version, res)
		return
	}
	row, ok := s.commitSiteBackupRestore(w, r, rid, repo, current, pending.Version)
	if !ok {
		return
	}
	if !s.bindSiteRestoreDatabases(w, r, rid, id, dbPlans) {
		return
	}
	out := siteWireFromRepo(row)
	w.Header().Set("ETag", out.ETag)
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{OK: true, Data: out, RequestID: rid})
}

// decodeSiteBackupRestoreBody reads the body. An absent body is a missing
// confirmation (422 confirm_required), not a decode error; invalid JSON is 422.
func decodeSiteBackupRestoreBody(w http.ResponseWriter, r *http.Request,
	rid string) (agentapi.SiteBackupRestore, bool) {
	var req agentapi.SiteBackupRestore
	if r.Body == nil || r.ContentLength == 0 {
		return req, true
	}
	if r.ContentLength > siteCreateBodyMaxBytes {
		writePayloadTooLarge(w, rid, "request body exceeds the JSON endpoint limit")
		return req, false
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, siteCreateBodyMaxBytes))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writePayloadTooLarge(w, rid, "request body exceeds the JSON endpoint limit")
			return req, false
		}
		writeAPIError(w, http.StatusInternalServerError, "internal", "cannot read request body", rid)
		return req, false
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return req, true
	}
	if err := json.Unmarshal(raw, &req); err != nil {
		writeAPIError(w, http.StatusUnprocessableEntity, codeArgsInvalid,
			"request body is not valid JSON", rid)
		return req, false
	}
	return req, true
}

// requireSiteBackupRestoreConfirm is §4.7: confirm names the path's backup.
func requireSiteBackupRestoreConfirm(w http.ResponseWriter, req agentapi.SiteBackupRestore,
	backupID, rid string) bool {
	if req.Confirm == "" {
		return writeConfirmError(w, rid, "confirm_required",
			`a destructive call must repeat the backup id in the body's "confirm" field`)
	}
	if req.Confirm != backupID {
		return writeConfirmError(w, rid, "confirm_mismatch",
			"confirm does not name the backup this call restores")
	}
	return true
}

// readSiteBackupRestoreTarget resolves the row; not ready is a 409.
func (s *APIServer) readSiteBackupRestoreTarget(w http.ResponseWriter, r *http.Request,
	rid string, repo *siterepo.Repo, id, backupID string) (siterepo.Backup, bool) {
	backup, err := repo.GetBackup(r.Context(), backupID)
	if err != nil {
		if errors.Is(err, siterepo.ErrNotFound) {
			writeAPIBackupNotFound(w, rid)
		} else {
			s.writeSiteBackupRestoreStoreError(w, rid, "backup lookup", err)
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
			"the backup is not ready to restore", rid,
			map[string]any{"resource": siteResource(id), "backup": backup.ID,
				"state": backup.State})
		return siterepo.Backup{}, false
	}
	return backup, true
}

// stageSiteBackupRestore extracts the archive and reads its site.conf.
func (s *APIServer) stageSiteBackupRestore(w http.ResponseWriter, r *http.Request,
	rid string, backup siterepo.Backup) (siteBackupStaging, func(), bool) {
	noop := func() {}
	info, err := os.Stat(backup.Path)
	if backup.Path == "" || err != nil || !info.Mode().IsRegular() {
		writeAPIErrorDetails(w, http.StatusConflict, codeSiteBackupNoArchive,
			"the backup archive is not on this node any more", rid,
			map[string]any{"backup": backup.ID, "path": backup.Path})
		return siteBackupStaging{}, noop, false
	}
	f, err := os.Open(backup.Path)
	if err != nil {
		s.log.Error("agent api: open backup archive", "id", backup.ID, "err", err)
		writeAPIError(w, http.StatusInternalServerError, "internal",
			"cannot read the backup archive", rid)
		return siteBackupStaging{}, noop, false
	}
	defer f.Close()
	dir, cleanup, err := archive.TempDir(s.siteBackupWorkDir())
	if err != nil {
		s.log.Error("agent api: stage backup archive", "id", backup.ID, "err", err)
		writeAPIError(w, http.StatusInternalServerError, "internal",
			"cannot create the restore staging directory", rid)
		return siteBackupStaging{}, noop, false
	}
	if _, err := archive.Extract(r.Context(), f, info.Size(),
		archive.FormatTarGz, dir); err != nil {
		cleanup()
		s.log.Error("agent api: extract backup archive", "id", backup.ID, "err", err)
		writeAPIError(w, http.StatusInternalServerError, "internal",
			"cannot extract the backup archive", rid)
		return siteBackupStaging{}, noop, false
	}
	conf, err := os.ReadFile(filepath.Join(dir, siteBackupConfName))
	if err != nil {
		cleanup()
		s.log.Error("agent api: backup archive has no configuration",
			"id", backup.ID, "err", err)
		writeAPIError(w, http.StatusInternalServerError, "internal",
			"the backup archive has no readable site configuration", rid)
		return siteBackupStaging{}, noop, false
	}
	return siteBackupStaging{Dir: dir, Conf: string(conf)}, cleanup, true
}

// readSiteBackupRestoreSite reads the row the restore will write (404 if gone).
func (s *APIServer) readSiteBackupRestoreSite(w http.ResponseWriter, r *http.Request,
	rid string, repo *siterepo.Repo, id string) (siterepo.Site, bool) {
	current, err := repo.GetSite(r.Context(), id)
	if err != nil {
		if errors.Is(err, siterepo.ErrNotFound) {
			writeSiteNotFound(w, rid)
		} else {
			s.writeSiteStoreError(w, rid, "site backup restore lookup", err)
		}
		return siterepo.Site{}, false
	}
	return current, true
}

// restoreSiteBackupRoot merges the archived root; a bundle without one is a no-op.
func (s *APIServer) restoreSiteBackupRoot(w http.ResponseWriter, rid string,
	staged siteBackupStaging, current siterepo.Site) bool {
	if current.Root == "" {
		return true
	}
	src := filepath.Join(staged.Dir, siteBackupRootName)
	err := restoreSiteRootTree(src, current.Root)
	if err != nil {
		s.log.Error("agent api: site backup restore root", "id", current.ID,
			"root", current.Root, "err", err)
		writeAPIError(w, http.StatusInternalServerError, "internal",
			"cannot copy the backed-up site root onto the node", rid)
		return false
	}
	return true
}

// restoreSiteRootTree merges the staged tree into dst; nothing is removed.
func restoreSiteRootTree(src, dst string) error {
	info, err := os.Lstat(src)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return nil
	}
	return filepath.WalkDir(src, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		target := filepath.Join(dst, rel)
		// A live symlink at the target is never followed: the agent is root,
		// and writing through it would leave the site root. A symlinked
		// directory also hides its subtree from the merge.
		if live, err := os.Lstat(target); err == nil &&
			live.Mode()&os.ModeSymlink != 0 {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			return os.MkdirAll(target, siteModeOrDefault(d, siteBackupRestoreDirMode))
		}
		if !d.Type().IsRegular() {
			return nil
		}
		return copySiteRootFile(path, target, siteModeOrDefault(d, siteBackupRestoreFileMode))
	})
}

// siteModeOrDefault keeps the archived mode, falling back when it is absent.
func siteModeOrDefault(d fs.DirEntry, fallback os.FileMode) os.FileMode {
	info, err := d.Info()
	if err != nil {
		return fallback
	}
	if mode := info.Mode().Perm(); mode != 0 {
		return mode
	}
	return fallback
}

// copySiteRootFile rewrites one regular file with O_CREATE|O_TRUNC.
func copySiteRootFile(src, dst string, mode os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}

// beginSiteBackupRestore records the pending version before the host is touched.
func (s *APIServer) beginSiteBackupRestore(w http.ResponseWriter, r *http.Request,
	rid string, repo *siterepo.Repo, current siterepo.Site, backup siterepo.Backup,
	staged siteBackupStaging) (siterepo.Version, bool) {
	template, templateVersion := siteBackupRestoreProvenance(backup, current)
	pending, err := repo.CreatePending(r.Context(), siterepo.Version{
		SiteID: current.ID, Template: template, TemplateVersion: templateVersion,
		Conf: staged.Conf, SHA256: site.SHA256Hex(staged.Conf),
		BaseVersion: current.Version, Actor: apiLocalAdminActor,
		Tool: apiToolSitesBackupRestore, ApprovalID: s.siteCreateApprovalID(r),
	})
	if err != nil {
		s.writeSiteStoreError(w, rid, "site backup restore record version", err)
		return siterepo.Version{}, false
	}
	return pending, true
}

// siteBackupRestoreProvenance takes the template pair from the backup snapshot,
// falling back to the live row: an undecodable snapshot must not block a restore.
func siteBackupRestoreProvenance(backup siterepo.Backup,
	current siterepo.Site) (string, int) {
	var snapshot agentapi.Site
	if err := json.Unmarshal([]byte(backup.SiteJSON), &snapshot); err == nil {
		if snapshot.Template != "" && snapshot.TemplateVersion > 0 {
			return snapshot.Template, snapshot.TemplateVersion
		}
	}
	return current.Template, current.TemplateVersion
}

// commitSiteBackupRestore writes the guarded row and commits the pending version.
func (s *APIServer) commitSiteBackupRestore(w http.ResponseWriter, r *http.Request, rid string,
	repo *siterepo.Repo, current siterepo.Site, version int) (siterepo.Site, bool) {
	if _, err := repo.UpdateSiteWithVersion(r.Context(), current,
		current.ResourceVersion); err != nil {
		switch {
		case errors.Is(err, siterepo.ErrVersionConflict):
			s.writeSiteUpdateConflict(w, r, rid, repo, current.ID, current.ResourceVersion)
		case errors.Is(err, siterepo.ErrNotFound):
			writeSiteNotFound(w, rid)
		default:
			s.writeSiteStoreError(w, rid, "site backup restore row update", err)
		}
		return siterepo.Site{}, false
	}
	row, err := repo.CommitVersion(r.Context(), current.ID, version)
	if err != nil {
		s.log.Error("agent api: site backup restore commit failed",
			"id", current.ID, "version", version, "err", err)
		writeAPIError(w, http.StatusInternalServerError, "internal",
			"the configuration is on the node but its version could not be committed; a reconcile will finish it", rid)
		return siterepo.Site{}, false
	}
	return row, true
}

// writeSiteBackupRestoreStoreError keeps the SQL error (which may name the
// database file) in the log and gives the wire a stable code.
func (s *APIServer) writeSiteBackupRestoreStoreError(w http.ResponseWriter, rid,
	what string, err error) {
	s.log.Error("agent api: site backup restore "+what, "err", err, "request_id", rid)
	writeAPIError(w, http.StatusInternalServerError, "internal",
		"cannot record the restore in the agent database", rid)
}
