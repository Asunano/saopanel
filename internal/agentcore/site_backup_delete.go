package agentcore

// P3c: DELETE /v1/sites/{id}/backups/{backup_id} — retire one backup.
//
// The delete is a soft retirement followed by a best-effort archive removal, in
// that order:
//
//	body (optional)      a mismatched confirm is 422 before anything is read
//	read the row         404 backup_not_found (unknown, cross-site, retired)
//	soft delete the row  state=deleted and deleted_at stamped
//	remove the archive   ENOENT ignored, other errors are a warning only -> 200
//
// The row goes first because it is the record that the archive existed: a
// process that dies between the two steps leaves a row a repeated delete can
// retire (404, the honest answer), where unlinking first would leave a
// ready-looking row pointing at bytes nobody can find. The row is the only
// proof the backup existed, which is why DeleteBackup is a soft retirement and
// the archive is disposable.
//
// confirm is optional here: §3.7 classifies sites.backup.delete as risk=write,
// so §4.7's destructive confirm is not required. When a caller does send
// {"confirm":"<backup_id>"} it must name this backup; a mismatch is 422 and the
// row is untouched. Accepting the body but never reading it would make that
// confirmation a lie.
//
// No If-Match: the backup row has no concurrency version of its own, and the
// ETag the read surface derives from (id, state, created_at) changes by the
// very write this route performs. No per-site lock either: no other route
// rewrites this row or this file, and a create racing the delete is creating a
// different backup id under the same lock-free catalogue.
//
// The archive belongs to panel-owned state under state/backups, not to a user
// path: removing it is this route's business rather than a pipeline operation
// (rule 12 exempts internal/agentcore for exactly the artifacts it owns).

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"

	"saopanel/internal/core/siterepo"
	"saopanel/pkg/agentapi"
)

// handleSiteBackupDelete answers DELETE /v1/sites/{id}/backups/{backup_id}.
// The path names both the parent and the backup, so a backup id from another
// site is a 404, never a cross-site delete.
func (s *APIServer) handleSiteBackupDelete(w http.ResponseWriter, r *http.Request,
	id, backupID, rid string) {
	confirm, ok := readSiteBackupDeleteConfirm(w, r, rid)
	if !ok {
		return
	}
	if confirm != nil && *confirm != backupID {
		writeSiteBackupConfirmMismatch(w, rid)
		return
	}
	repo := siterepo.New(s.db.SQL(), s.agent.NodeID(), s.now)
	backup, ok := s.readSiteBackupDeleteTarget(w, r, rid, repo, id, backupID)
	if !ok {
		return
	}
	if err := repo.DeleteBackup(r.Context(), backupID); err != nil {
		// The row can be retired between the lookup and the update only through
		// another process; answer the same 404 a repeated delete gets rather
		// than a 500 the caller cannot act on.
		if errors.Is(err, siterepo.ErrNotFound) {
			writeAPIBackupNotFound(w, rid)
			return
		}
		s.writeSiteBackupDeleteStoreError(w, rid, "retire backup row", err)
		return
	}
	s.removeBackupArchive(backup.Path, backupID)
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{
		OK: true, Data: agentapi.SiteBackupDeleteResult{Removed: true}, RequestID: rid,
	})
}

// readSiteBackupDeleteConfirm reads the optional body. The route accepts no
// body at all (the panel's own client sends none, exactly like the certificate
// delete), so an empty body is a valid call and only a present confirm is
// checked. invalid JSON is 422: a body the caller sent must not be silently
// ignored when it may have carried the confirmation.
func readSiteBackupDeleteConfirm(w http.ResponseWriter, r *http.Request, rid string) (*string, bool) {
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
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil, true
	}
	var body struct {
		Confirm *string `json:"confirm"`
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		writeAPIError(w, http.StatusUnprocessableEntity, codeArgsInvalid,
			"request body is not valid JSON", rid)
		return nil, false
	}
	return body.Confirm, true
}

// readSiteBackupDeleteTarget is the parent-and-child gate. A missing row, a row
// of another site and an already retired row are the same 404: the backup is
// not there any more, and the caller cannot tell a foreign id from a deleted
// one, which is what keeps the route from leaking another site's catalogue.
func (s *APIServer) readSiteBackupDeleteTarget(w http.ResponseWriter, r *http.Request,
	rid string, repo *siterepo.Repo, id, backupID string) (siterepo.Backup, bool) {
	backup, err := repo.GetBackup(r.Context(), backupID)
	if err != nil {
		if errors.Is(err, siterepo.ErrNotFound) {
			writeAPIBackupNotFound(w, rid)
		} else {
			s.writeSiteBackupDeleteStoreError(w, rid, "backup lookup", err)
		}
		return siterepo.Backup{}, false
	}
	if backup.SiteID != id || backup.State == siterepo.BackupDeleted ||
		backup.DeletedAt != nil {
		writeAPIBackupNotFound(w, rid)
		return siterepo.Backup{}, false
	}
	return backup, true
}

// removeBackupArchive deletes the bytes the retired row names. Best effort: the
// row is already retired, so a file that cannot be unlinked is logged for the
// operator and the call still answers 200 — turning it into a 500 would report
// a failed delete for a backup that is no longer listed. A missing file is the
// normal case after an operator pruned state/backups by hand.
func (s *APIServer) removeBackupArchive(path, backupID string) {
	if path == "" {
		return
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		s.log.Warn("agent api: backup archive left after delete",
			"id", backupID, "path", path, "err", err)
	}
}

// writeAPIBackupNotFound is the child 404 the read surface already answers,
// repeated here so a delete of a backup that a GET cannot find names the same
// code: backup_not_found, not site_not_found and not an empty success.
func writeAPIBackupNotFound(w http.ResponseWriter, rid string) {
	writeAPIError(w, http.StatusNotFound, "backup_not_found",
		"no backup with that id exists for this site", rid)
}

// writeSiteBackupConfirmMismatch answers a present-but-wrong confirm as §4.7
// does: 422 args_invalid with the machine-readable reason, so the caller sees a
// malformed confirmation rather than a rejected approval.
func writeSiteBackupConfirmMismatch(w http.ResponseWriter, rid string) {
	writeAPIErrorDetails(w, http.StatusUnprocessableEntity, codeArgsInvalid,
		"confirm does not name the backup this call deletes", rid,
		map[string]any{"field": "confirm", "reason": "confirm_mismatch"})
}

// writeSiteBackupDeleteStoreError keeps the SQL error in the agent log. The
// driver's message may name the database file, so the wire gets a stable code.
func (s *APIServer) writeSiteBackupDeleteStoreError(w http.ResponseWriter, rid,
	what string, err error) {
	s.log.Error("agent api: site backup delete "+what, "err", err, "request_id", rid)
	writeAPIError(w, http.StatusInternalServerError, "internal",
		"cannot retire the backup in the agent database", rid)
}
