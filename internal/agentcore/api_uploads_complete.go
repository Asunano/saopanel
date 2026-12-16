package agentcore

// Chunked upload commit: verify the staging file, apply the write precondition
// captured at init, and stream the bytes through the one write pipeline.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"time"

	"saopanel/internal/core/safety/pipeline"
	"saopanel/internal/core/uploadrepo"
	"saopanel/pkg/agentapi"
)

// uploadPreconditionError carries the current etag a 412 reports, so the page
// can decide whether to re-read the file or give up.
type uploadPreconditionError struct{ current string }

func (e *uploadPreconditionError) Error() string {
	return "file etag does not match the etag captured at upload init"
}

// handleUploadComplete answers POST /v1/files/uploads/{id}/complete. Claiming
// the session is the first thing it does: the conditional update is the lock
// that makes a second complete a 409 instead of two pipelines racing to rename
// over the same target.
func (s *APIServer) handleUploadComplete(w http.ResponseWriter, r *http.Request, rid, id string) {
	if !s.fileWriteWired(w, rid) || !s.uploadWired(w, rid) {
		return
	}
	if !validUploadID(id) {
		writeAPIError(w, http.StatusNotFound, codeUploadNotFound, "no such upload session", rid)
		return
	}
	// The lock only covers the state claim. Holding it through the pipeline
	// would make a cancel wait for a multi-minute commit; after the claim every
	// later chunk and cancel already sees `completing` and answers 409.
	unlock := s.uploads.lockSession(id)
	sess, err := s.uploads.repo.ClaimComplete(r.Context(), id)
	unlock()
	if errors.Is(err, uploadrepo.ErrAlreadyDone) {
		// The first complete committed; this is the retry of a lost answer.
		s.writeUploadReplay(w, rid, sess)
		return
	}
	if err != nil {
		if errors.Is(err, uploadrepo.ErrExpired) {
			s.uploads.discard(context.Background(), id)
		}
		writeUploadRepoError(w, err, rid)
		return
	}
	extendUploadDeadlines(w, 0, uploadCompleteTimeout+time.Minute)
	// A hard budget for hash + pipeline copy. The deadline is slightly longer on
	// the connection so the 504 below can still be written when it fires.
	ctx, cancel := context.WithTimeout(r.Context(), uploadCompleteTimeout)
	defer cancel()
	res, err := s.commitUpload(ctx, sess)
	if err != nil {
		// A failed commit never leaves a resumable session: the staged bytes
		// are untrusted after a hash/precondition failure and a retry could
		// only reproduce the same answer. The client starts over.
		s.uploads.discard(context.Background(), id)
		writeUploadCommitError(w, err, rid)
		return
	}
	etag := fileETag(res.SHA256)
	result := agentapi.FileWriteResult{
		Path: sess.Path, SHA256: res.SHA256, Bytes: res.Bytes,
		ETag: etag, SnapshotID: res.SnapshotID,
	}
	encoded, err := json.Marshal(result)
	if err != nil {
		// The file is committed; an unencodable result is a programming error,
		// and the cleanup pass will retire the completing row.
		s.log.Error("agent api: cannot encode the upload result", "err", err, "request_id", rid)
	} else {
		s.uploads.finishDone(context.Background(), id, string(encoded))
	}
	w.Header().Set("ETag", etag)
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{
		OK: true, Data: result, RequestID: rid,
	})
}

// writeUploadReplay answers a repeated complete with the stored result. The
// row stays done for the replay window and the target is never touched again.
func (s *APIServer) writeUploadReplay(w http.ResponseWriter, rid string, sess uploadrepo.Session) {
	if len(sess.ResultJSON) == 0 {
		writeUploadRepoError(w, uploadrepo.ErrConflict, rid)
		return
	}
	raw := json.RawMessage(sess.ResultJSON)
	if !json.Valid(raw) {
		writeAPIError(w, http.StatusInternalServerError, "internal",
			"the stored upload result is invalid", rid)
		return
	}
	var result agentapi.FileWriteResult
	_ = json.Unmarshal(raw, &result)
	if result.ETag != "" {
		w.Header().Set("ETag", result.ETag)
	}
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{
		OK: true, Data: raw, RequestID: rid,
	})
}

// commitUpload is the whole commit: size, hash, precondition, pipeline. The
// pipeline writes to a temporary file beside the target, fsyncs it and renames
// it into place, so the target is either the old file or the complete new one.
func (s *APIServer) commitUpload(ctx context.Context, sess uploadrepo.Session) (pipeline.Result, error) {
	temp, ok := s.uploads.safeTemp(sess)
	if !ok {
		return pipeline.Result{}, os.ErrInvalid
	}
	f, err := os.OpenFile(temp, os.O_RDWR, 0o600)
	if err != nil {
		return pipeline.Result{}, err
	}
	defer f.Close()
	staged, err := hashStagedFile(f, sess.Size)
	if err != nil {
		return pipeline.Result{}, err
	}
	if sess.SHA256 != "" && staged != sess.SHA256 {
		return pipeline.Result{}, errUploadHashMismatch
	}
	if err := s.checkUploadPrecondition(sess); err != nil {
		return pipeline.Result{}, err
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return pipeline.Result{}, err
	}
	mode, _, err := parseFileMode(sess.Mode, 0o644)
	if err != nil {
		return pipeline.Result{}, err
	}
	return s.pipe.Run(ctx, pipeline.Request{
		Tool: "files.upload", Actor: uploadActor(sess), ApprovalID: sess.ApprovalID,
		Ops: []pipeline.Op{inheritOwner(pipeline.Op{
			Kind: pipeline.OpWrite, Path: sess.Path, Reader: f, Mode: mode,
		}, sess.Path)},
	})
}

// hashStagedFile flushes the chunk writes and hashes exactly want bytes. A
// staged file of any other size is incomplete, not a hash mismatch.
func hashStagedFile(f *os.File, want int64) (string, error) {
	if err := f.Sync(); err != nil {
		return "", err
	}
	info, err := f.Stat()
	if err != nil {
		return "", err
	}
	if info.Size() != want {
		return "", errUploadIncomplete
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return "", err
	}
	h := sha256.New()
	n, err := io.CopyBuffer(h, io.LimitReader(f, want+1), make([]byte, uploadChunkCopyBytes))
	if err != nil {
		return "", err
	}
	if n != want {
		return "", errUploadIncomplete
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// checkUploadPrecondition re-applies the init-time rule to the live target.
// The browser's If-Match header belonged to init; the session remembers what it
// promised so complete does not need the header again.
func (s *APIServer) checkUploadPrecondition(sess uploadrepo.Session) error {
	switch sess.Precondition {
	case uploadrepo.PreconditionCreate:
		_, err := os.Lstat(sess.Path)
		if err == nil {
			return errUploadExists
		}
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	case uploadrepo.PreconditionOverwrite:
		current, err := fileETagAt(sess.Path)
		if err != nil {
			return errUploadPrecondition
		}
		if current != sess.ExpectedETag {
			return &uploadPreconditionError{current: current}
		}
		return nil
	default:
		return errUploadPrecondition
	}
}

// uploadActor keeps the owner name the init approval carried, falling back to
// the break-glass local administrator of every other file write.
func uploadActor(sess uploadrepo.Session) string {
	if sess.Actor != "" {
		return sess.Actor
	}
	return apiLocalAdminActor
}

// writeUploadCommitError maps the commit failures onto stable codes. A pipeline
// error keeps writeFileOpError's policy/permission translation.
func writeUploadCommitError(w http.ResponseWriter, err error, rid string) {
	var pre *uploadPreconditionError
	switch {
	case errors.Is(err, errUploadIncomplete):
		writeAPIError(w, http.StatusConflict, codeUploadIncomplete,
			"the staged bytes are not the declared size", rid)
	case errors.Is(err, errUploadHashMismatch):
		writeAPIError(w, http.StatusUnprocessableEntity, codeUploadHashMismatch,
			"the staged bytes do not match the declared sha256", rid)
	case errors.Is(err, errUploadExists):
		writeAPIError(w, http.StatusConflict, "already_exists",
			"the target was created after the upload started", rid)
	case errors.As(err, &pre):
		writePreconditionFailed(w, rid, pre.current)
	case errors.Is(err, errUploadPrecondition):
		writeAPIError(w, http.StatusConflict, "precondition_failed",
			"the target changed after the upload started", rid)
	case errors.Is(err, fs.ErrNotExist):
		writeAPIError(w, http.StatusConflict, codeUploadIncomplete,
			"the staged upload is no longer available", rid)
	case errors.Is(err, context.DeadlineExceeded):
		writeAPIError(w, http.StatusGatewayTimeout, "timeout",
			"the upload commit did not finish in time", rid)
	default:
		writeFileOpError(w, err, rid)
	}
}
