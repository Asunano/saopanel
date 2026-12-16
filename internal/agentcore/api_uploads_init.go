package agentcore

// Chunked upload init: metadata in, session id out.

import (
	"context"
	"encoding/hex"
	"fmt"
	"net/http"
	"os"
	"strings"

	"saopanel/internal/core/uploadrepo"
	"saopanel/pkg/agentapi"
)

// uploadCreateInput is what the init handler decided and the manager persists.
type uploadCreateInput struct {
	path         string
	size         int64
	sha256       string
	mode         string
	precondition uploadrepo.Precondition
	expectedETag string
	actor        string
	approvalID   string
}

// handleUploadInit answers POST /v1/files/uploads. It runs behind the approval
// gate of `files.upload`; the body is metadata bounded at 64 KiB, never file
// content. The returned session is the only thing that can receive chunks.
func (s *APIServer) handleUploadInit(w http.ResponseWriter, r *http.Request, rid string) {
	if !s.fileWriteWired(w, rid) || !s.uploadWired(w, rid) {
		return
	}
	var req agentapi.UploadInitRequest
	if !decodeFileJSON(w, r, rid, &req) {
		return
	}
	if !checkBodyAbsPath(w, rid, "path", req.Path) {
		return
	}
	if req.Size < 0 {
		writeAPIFieldError(w, rid, "size", "size must not be negative")
		return
	}
	if req.Size > s.uploads.maxBytes {
		writePayloadTooLarge(w, rid, "file exceeds the 8 GiB chunked upload limit")
		return
	}
	sha, ok := normalizeUploadSHA(w, rid, req.SHA256)
	if !ok {
		return
	}
	mode, _, err := parseFileMode(req.Mode, 0o644)
	if err != nil {
		writeAPIFieldError(w, rid, "mode", err.Error())
		return
	}
	modeText := fmt.Sprintf("%04o", uint32(mode.Perm()))
	// prepareFileWriteState hashes an existing target for its If-Match check;
	// on a GB file that can outlive the server's 30s write deadline.
	extendUploadDeadlines(w, 0, uploadCompleteTimeout)
	real, pre, ok := s.prepareFileWriteState(w, r, req.Path, rid)
	if !ok {
		return
	}
	sess, err := s.uploads.create(r.Context(), uploadCreateInput{
		path: real, size: req.Size, sha256: sha, mode: modeText,
		precondition: uploadPrecondition(pre), expectedETag: pre.expectedETag,
		actor: apiLocalAdminActor, approvalID: strings.TrimSpace(r.Header.Get(apiApprovalJTIHeader)),
	})
	if err != nil {
		writeUploadRepoError(w, err, rid)
		return
	}
	w.Header().Set("Location", apiPathFilesUploads+"/"+sess.ID)
	writeAPIJSON(w, http.StatusCreated, agentapi.Envelope{
		OK: true,
		Data: agentapi.UploadInitResult{
			UploadID: sess.ID, UploadURL: apiPathFilesUploads + "/" + sess.ID,
			Path: sess.Path, Size: sess.Size, ChunkSize: sess.ChunkSize,
			Chunks:   chunkCount(sess.Size, sess.ChunkSize),
			MaxBytes: s.uploads.maxBytes, ExpiresAt: sess.ExpiresAt,
		},
		RequestID: rid,
	})
}

// uploadPrecondition names the rule prepareFileWriteState accepted. A create
// target must still not exist at complete; an existing target keeps its etag.
func uploadPrecondition(pre fileWritePrecondition) uploadrepo.Precondition {
	if pre.expectedETag == "" {
		return uploadrepo.PreconditionCreate
	}
	return uploadrepo.PreconditionOverwrite
}

// normalizeUploadSHA validates the optional content hash. Accepting upper case
// is friendlier than refusing a hash that is mathematically the same value.
func normalizeUploadSHA(w http.ResponseWriter, rid, raw string) (string, bool) {
	sha := strings.ToLower(strings.TrimSpace(raw))
	if sha == "" {
		return "", true
	}
	if decoded, err := hex.DecodeString(sha); err != nil || len(decoded) != 32 {
		writeAPIFieldError(w, rid, "sha256", "sha256 must be 64 hexadecimal characters")
		return "", false
	}
	return sha, true
}

// create reserves the quota row and the staging file. The file is created
// first with O_EXCL so the row can never name a file another session could
// have made; a failed INSERT removes it again.
func (m *uploadManager) create(ctx context.Context, in uploadCreateInput) (uploadrepo.Session, error) {
	id, err := newUploadID()
	if err != nil {
		return uploadrepo.Session{}, err
	}
	temp, ok := m.tempFor(id)
	if !ok {
		return uploadrepo.Session{}, os.ErrInvalid
	}
	f, err := os.OpenFile(temp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return uploadrepo.Session{}, err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(temp)
		return uploadrepo.Session{}, err
	}
	now := m.now().UTC()
	sess := uploadrepo.Session{
		ID: id, Path: in.path, Size: in.size, SHA256: in.sha256, Mode: in.mode,
		Precondition: in.precondition, ExpectedETag: in.expectedETag,
		ChunkSize: m.chunkSize, TempPath: temp, Actor: in.actor,
		ApprovalID: in.approvalID, ExpiresAt: now.Add(m.ttl),
	}
	if err := m.repo.Create(ctx, sess, m.quota); err != nil {
		_ = os.Remove(temp)
		return uploadrepo.Session{}, err
	}
	sess.CreatedAt, sess.UpdatedAt, sess.State = now, now, uploadrepo.StateOpen
	return sess, nil
}

// sizeOfTemp is the bytes a cancelled session occupied, read before removal.
func sizeOfTemp(temp string) int64 {
	if info, err := os.Stat(temp); err == nil && info.Mode().IsRegular() {
		return info.Size()
	}
	return 0
}
