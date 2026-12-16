package agentcore

// P2b-3 trash endpoints: delete moves into the store, never unlinks; restore
// goes back through the pipeline; purge is the only irreversible action and it
// touches panel-owned storage only.
//
// The flow was lifted from the panel file module before P7-3 deleted it:
// fingerprint, move, write metadata, and put the payload back if the metadata
// cannot be persisted. The agent still may not import modules (lint rule 5).

import (
	"context"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"saopanel/internal/core/policy"
	"saopanel/internal/core/safety/pipeline"
	"saopanel/internal/core/trash"
	"saopanel/pkg/agentapi"
)

// fileTrashTarget is one delete in flight: the user path, the payload slot and
// the fingerprint taken before the move.
type fileTrashTarget struct {
	path    string
	payload string
	id      string
	sha     string
	size    int64
	dir     bool
}

// handleFileDelete answers DELETE /v1/files?path=&confirm=. Deleting a file
// means moving it into the trash; a physical unlink only happens on purge.
func (s *APIServer) handleFileDelete(w http.ResponseWriter, r *http.Request, rid string) {
	if !s.fileWriteWired(w, rid) {
		return
	}
	t, ok := s.prepareTrashDelete(w, r, rid)
	if !ok {
		return
	}
	res, err := s.pipe.Run(r.Context(), pipeline.Request{
		Tool: "files.delete", Actor: apiLocalAdminActor,
		Ops: []pipeline.Op{{Kind: pipeline.OpTrash, Path: t.path, Dest: t.payload}},
	})
	if err != nil {
		writeFileOpError(w, err, rid)
		return
	}
	entry := trash.Entry{
		ID: t.id, OriginalPath: t.path, Size: t.size, Dir: t.dir,
		SHA256: t.sha, Actor: apiLocalAdminActor,
	}
	if err := s.tr.WriteMeta(entry); err != nil {
		// The bytes are already in the trash. Losing the metadata must not
		// turn into losing the file: put it back when possible.
		if !s.restoreTrashPayload(r.Context(), t) {
			s.log.Error("agent api: trash metadata write failed and the payload could not be restored",
				"id", t.id, "payload", t.payload, "err", err)
		}
		writeAPIError(w, http.StatusInternalServerError, "internal",
			"failed to record the trash entry", rid)
		return
	}
	saved, err := s.tr.Get(t.id)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal",
			"failed to read the trash entry", rid)
		return
	}
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{
		OK: true,
		Data: agentapi.FileDeleteResult{
			TrashID: saved.ID, OriginalPath: saved.OriginalPath, ExpiresAt: saved.ExpiresAt,
			SnapshotID: res.SnapshotID, Bytes: t.size, SHA256: t.sha, Dir: t.dir,
		},
		RequestID: rid,
	})
}

// prepareTrashDelete applies policy, the confirm rule and the fingerprint. It
// writes its own failure and returns ok=false.
func (s *APIServer) prepareTrashDelete(w http.ResponseWriter, r *http.Request, rid string) (fileTrashTarget, bool) {
	path, ok := apiFilePath(w, r, rid)
	if !ok {
		return fileTrashTarget{}, false
	}
	d := s.pol.DecideCreate(path, policy.ModeWrite)
	if !d.Allowed {
		writePolicyDenied(w, rid, d.Reason)
		return fileTrashTarget{}, false
	}
	if !confirmMatches(r.URL.Query().Get("confirm"), d.Path) {
		writeConfirmRequired(w, rid, filepath.Base(d.Path))
		return fileTrashTarget{}, false
	}
	if _, err := os.Lstat(d.Path); err != nil {
		writeFileOpError(w, err, rid)
		return fileTrashTarget{}, false
	}
	sha, size, dir, err := trash.Fingerprint(d.Path)
	if err != nil {
		writeFileOpError(w, err, rid)
		return fileTrashTarget{}, false
	}
	id, err := s.tr.NewID()
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal",
			"cannot allocate a trash entry", rid)
		return fileTrashTarget{}, false
	}
	return fileTrashTarget{
		path: d.Path, payload: s.tr.Payload(id), id: id,
		sha: sha, size: size, dir: dir,
	}, true
}

// restoreTrashPayload undoes a half-finished trash move: the pipeline moves the
// payload back to the user path and the incomplete entry is dropped. It reports
// whether the file is safely back.
func (s *APIServer) restoreTrashPayload(ctx context.Context, t fileTrashTarget) bool {
	_, err := s.pipe.Run(ctx, pipeline.Request{
		Tool: "files.delete", Actor: apiLocalAdminActor,
		Ops: []pipeline.Op{{Kind: pipeline.OpRestore, Path: t.payload, Dest: t.path}},
	})
	if err != nil {
		return false
	}
	if err := s.tr.RemoveEntry(t.id); err != nil {
		s.log.Warn("agent api: incomplete trash entry left behind", "id", t.id, "err", err)
	}
	return true
}

// confirmMatches is the §4.7 destructive guard: the caller must echo the base
// name of the target, not merely the path it already sent.
func confirmMatches(confirm, path string) bool {
	confirm = strings.TrimSpace(confirm)
	return confirm != "" && confirm == filepath.Base(filepath.Clean(path))
}

func writeConfirmRequired(w http.ResponseWriter, rid, expected string) {
	writeAPIErrorDetails(w, http.StatusUnprocessableEntity, "confirm_required",
		"confirm must equal the base name of path", rid,
		map[string]any{"expected": expected})
}

// handleFileTrashList answers GET /v1/files/trash. Expired entries are swept
// first, as the panel module does; a sweep failure is logged, not fatal.
func (s *APIServer) handleFileTrashList(w http.ResponseWriter, rid string) {
	if !s.fileTrashWired(w, rid) {
		return
	}
	if _, err := s.tr.PurgeExpired(); err != nil {
		s.log.Warn("agent api: purge expired trash entries failed", "err", err)
	}
	entries, err := s.tr.List()
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal", "cannot list the trash", rid)
		return
	}
	out := make([]agentapi.FileTrashEntry, 0, len(entries))
	for _, e := range entries {
		out = append(out, newTrashEntry(e))
	}
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{
		OK: true,
		Data: agentapi.FileTrashList{
			Entries: out, KeepDays: int(s.tr.Keep().Hours() / 24), Root: s.tr.Root(),
		},
		RequestID: rid,
	})
}

func newTrashEntry(e trash.Entry) agentapi.FileTrashEntry {
	return agentapi.FileTrashEntry{
		ID: e.ID, OriginalPath: e.OriginalPath, DeletedAt: e.DeletedAt,
		ExpiresAt: e.ExpiresAt, Size: e.Size, Dir: e.Dir, SHA256: e.SHA256, Actor: e.Actor,
	}
}

// handleFileTrashRestore answers POST /v1/files/trash/restore. The original
// path is policy-checked again: a grant may have changed since the delete.
func (s *APIServer) handleFileTrashRestore(w http.ResponseWriter, r *http.Request, rid string) {
	if !s.fileWriteWired(w, rid) {
		return
	}
	var req agentapi.FileTrashRestoreRequest
	if !decodeFileJSON(w, r, rid, &req) {
		return
	}
	id := strings.TrimSpace(req.ID)
	if id == "" {
		writeAPIFieldError(w, rid, "id", "id is required")
		return
	}
	e, ok := s.loadTrashEntry(w, rid, id)
	if !ok {
		return
	}
	d := s.pol.DecideCreate(e.OriginalPath, policy.ModeWrite)
	if !d.Allowed {
		writePolicyDenied(w, rid, d.Reason)
		return
	}
	if _, err := os.Lstat(d.Path); err == nil {
		writeDestExists(w, rid, d.Path)
		return
	} else if !errors.Is(err, fs.ErrNotExist) {
		writeFileOpError(w, err, rid)
		return
	}
	payload := s.tr.Payload(e.ID)
	if _, err := os.Lstat(payload); err != nil {
		writeAPIError(w, http.StatusNotFound, "trash_not_found",
			"trash payload is missing", rid)
		return
	}
	res, err := s.pipe.Run(r.Context(), pipeline.Request{
		Tool: "files.trash_restore", Actor: apiLocalAdminActor,
		Ops: []pipeline.Op{{Kind: pipeline.OpRestore, Path: payload, Dest: d.Path}},
	})
	if err != nil {
		writeFileOpError(w, err, rid)
		return
	}
	if err := s.tr.RemoveEntry(e.ID); err != nil {
		s.log.Warn("agent api: trash entry left behind after restore", "id", e.ID, "err", err)
	}
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{
		OK: true,
		Data: agentapi.FileTrashRestoreResult{
			Path: d.Path, TrashID: e.ID, SnapshotID: res.SnapshotID,
		},
		RequestID: rid,
	})
}

// handleFileTrashPurge answers POST /v1/files/trash/purge. An empty id clears
// every entry; a specific id removes one. This is the only unlink path, and it
// only touches panel-owned trash storage.
func (s *APIServer) handleFileTrashPurge(w http.ResponseWriter, r *http.Request, rid string) {
	if !s.fileTrashWired(w, rid) {
		return
	}
	var req agentapi.FileTrashPurgeRequest
	if !decodeFileJSON(w, r, rid, &req) {
		return
	}
	id := strings.TrimSpace(req.ID)
	if id == "" {
		removed, err := s.tr.Clear()
		if err != nil {
			writeAPIError(w, http.StatusInternalServerError, "internal", "cannot clear the trash", rid)
			return
		}
		writeAPIJSON(w, http.StatusOK, agentapi.Envelope{
			OK: true, Data: agentapi.FileTrashPurgeResult{Purged: true, Removed: removed},
			RequestID: rid,
		})
		return
	}
	if _, ok := s.loadTrashEntry(w, rid, id); !ok {
		return
	}
	if err := s.tr.RemoveEntry(id); err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal", "cannot purge the trash entry", rid)
		return
	}
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{
		OK: true, Data: agentapi.FileTrashPurgeResult{Purged: true, Removed: 1}, RequestID: rid,
	})
}

// loadTrashEntry maps a missing/corrupt entry to the wire once, so restore and
// purge answer the same code.
func (s *APIServer) loadTrashEntry(w http.ResponseWriter, rid, id string) (trash.Entry, bool) {
	e, err := s.tr.Get(id)
	if errors.Is(err, trash.ErrNotFound) {
		writeAPIError(w, http.StatusNotFound, "trash_not_found", "trash entry not found", rid)
		return trash.Entry{}, false
	}
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal", "cannot read the trash entry", rid)
		return trash.Entry{}, false
	}
	return e, true
}
