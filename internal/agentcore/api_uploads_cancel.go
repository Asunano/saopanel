package agentcore

// Chunked upload cancellation: DELETE /v1/files/uploads/{id}.

import (
	"net/http"
	"os"

	"saopanel/pkg/agentapi"
)

// handleUploadCancel removes an open session and its staging file. A commit
// that already claimed the session is a 409: its pipeline owns the bytes. The
// call needs no approval; discarding an uncommitted upload is stop-loss, and it
// is the only way a browser can leave a cancelled upload without waiting 24h
// for expiry.
func (s *APIServer) handleUploadCancel(w http.ResponseWriter, r *http.Request, rid, id string) {
	if !s.uploadWired(w, rid) {
		return
	}
	if !validUploadID(id) {
		writeAPIError(w, http.StatusNotFound, codeUploadNotFound, "no such upload session", rid)
		return
	}
	unlock := s.uploads.lockSession(id)
	defer unlock()
	sess, err := s.uploads.repo.Cancel(r.Context(), id)
	if err != nil {
		writeUploadRepoError(w, err, rid)
		return
	}
	var removed int64
	if temp, ok := s.uploads.safeTemp(sess); ok {
		removed = sizeOfTemp(temp)
		_ = os.Remove(temp)
	}
	s.uploads.locks.Delete(id)
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{
		OK: true,
		Data: agentapi.UploadCancelResult{
			UploadID: id, Cancelled: true, BytesRemoved: removed,
		},
		RequestID: rid,
	})
}
