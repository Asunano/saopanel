package agentcore

// Chunk receipt: one ordered slice of bytes straight to the staging file.

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"os"
	"strconv"

	"saopanel/internal/core/uploadrepo"
	"saopanel/pkg/agentapi"
)

// Chunk-level failures. The repository failures are its own type; these are
// the ones the byte stream produces.
var (
	errChunkSize          = errors.New("chunk length does not match its index")
	errUploadIncomplete   = errors.New("staged bytes are not the declared size")
	errUploadHashMismatch = errors.New("staged bytes do not match the declared sha256")
	errUploadExists       = errors.New("the target was created after init")
	errUploadPrecondition = errors.New("the target changed after init")
)

// uploadChunkCopyBytes is the bounded copy buffer one chunk write allocates.
const uploadChunkCopyBytes = 256 << 10

// handleUploadChunk answers PUT /v1/files/uploads/{id}/chunks/{index}. The body
// is raw bytes, read once through a 256 KiB buffer into the staging file at
// index*chunkSize. Nothing buffers the whole chunk.
//
// Ordering: index 0..received-1 are duplicates (accepted only when the bytes
// are identical, which makes a lost-answer retry a 200) and index received is
// the only writable one. Anything above it is upload_out_of_order.
func (s *APIServer) handleUploadChunk(w http.ResponseWriter, r *http.Request, rid, id, rawIndex string) {
	if !s.uploadWired(w, rid) {
		return
	}
	if !validUploadID(id) {
		writeAPIError(w, http.StatusNotFound, codeUploadNotFound, "no such upload session", rid)
		return
	}
	index, ok := parseUploadIndex(rawIndex)
	if !ok {
		writeAPIFieldError(w, rid, "index", "index must be a non-negative integer")
		return
	}
	unlock := s.uploads.lockSession(id)
	defer unlock()
	sess, ok := s.loadOpenUpload(w, r, rid, id)
	if !ok {
		return
	}
	if index >= chunkCount(sess.Size, sess.ChunkSize) {
		writeAPIFieldError(w, rid, "index", "index is outside this session")
		return
	}
	offset := int64(index) * sess.ChunkSize
	switch {
	case offset > sess.ReceivedBytes:
		writeAPIError(w, http.StatusConflict, codeUploadOutOfOrder,
			"chunks must be sent in order", rid)
		return
	case offset < sess.ReceivedBytes:
		s.handleDuplicateChunk(w, r, rid, sess, index)
		return
	}
	s.appendUploadChunk(w, r, rid, sess, index)
}

// loadOpenUpload resolves the session a chunk may write to: it exists, has not
// expired and is open. An expired row is removed here, so a client learns 410
// and does not retry into the same dead session.
func (s *APIServer) loadOpenUpload(w http.ResponseWriter, r *http.Request, rid, id string) (uploadrepo.Session, bool) {
	sess, err := s.uploads.repo.Get(r.Context(), id)
	if err != nil {
		writeUploadRepoError(w, err, rid)
		return uploadrepo.Session{}, false
	}
	if !s.uploads.now().UTC().Before(sess.ExpiresAt) {
		s.uploads.discard(r.Context(), id)
		writeUploadRepoError(w, uploadrepo.ErrExpired, rid)
		return uploadrepo.Session{}, false
	}
	if sess.State != uploadrepo.StateOpen {
		writeUploadRepoError(w, uploadrepo.ErrConflict, rid)
		return uploadrepo.Session{}, false
	}
	return sess, true
}

// appendUploadChunk writes the chunk, then advances received_bytes with a
// compare-and-swap. A lost swap truncates the bytes just written: the row still
// names the committed prefix, and a retry of this index is a duplicate.
func (s *APIServer) appendUploadChunk(w http.ResponseWriter, r *http.Request, rid string, sess uploadrepo.Session, index int) {
	extendUploadDeadlines(w, uploadChunkReadTimeout, uploadChunkReadTimeout)
	expected := expectedChunkLen(sess.Size, sess.ChunkSize, index)
	n, err := s.uploads.appendChunk(sess, index, r.Body, expected)
	if err != nil {
		writeUploadChunkError(w, err, rid)
		return
	}
	ok, err := s.uploads.repo.SetReceived(r.Context(), sess.ID, sess.ReceivedBytes, sess.ReceivedBytes+n)
	if err != nil {
		writeUploadRepoError(w, err, rid)
		return
	}
	if !ok {
		s.uploads.rollback(sess, sess.ReceivedBytes)
		writeUploadRepoError(w, uploadrepo.ErrConflict, rid)
		return
	}
	writeUploadChunkAccepted(w, rid, sess, index, sess.ReceivedBytes+n)
}

// handleDuplicateChunk verifies a retry of an already-committed index. The body
// is compared with the same byte range of the staging file: equal means the
// client did not see the earlier 200, different means the retry is not the
// retry of the same upload.
func (s *APIServer) handleDuplicateChunk(w http.ResponseWriter, r *http.Request, rid string, sess uploadrepo.Session, index int) {
	temp, ok := s.uploads.safeTemp(sess)
	if !ok {
		writeAPIError(w, http.StatusInternalServerError, "internal", "upload staging path is invalid", rid)
		return
	}
	offset := int64(index) * sess.ChunkSize
	expected := sess.ReceivedBytes - offset
	if expected > sess.ChunkSize {
		expected = sess.ChunkSize
	}
	extendUploadDeadlines(w, uploadChunkReadTimeout, uploadChunkReadTimeout)
	n, got, err := hashChunkBody(r.Body, expected)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal", "cannot read request body", rid)
		return
	}
	if n != expected {
		writeAPIError(w, http.StatusUnprocessableEntity, codeUploadSizeMismatch,
			"chunk length does not match the already-received chunk", rid)
		return
	}
	want, err := hashUploadRegion(temp, offset, expected)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal", "cannot verify the received chunk", rid)
		return
	}
	if got != want {
		writeAPIError(w, http.StatusConflict, codeUploadChunkDup,
			"the retried chunk differs from the received chunk", rid)
		return
	}
	writeUploadChunkAccepted(w, rid, sess, index, sess.ReceivedBytes)
}

// appendChunk streams the body to index*chunkSize and requires exactly expected
// bytes. A short, long or failed write truncates the file back to the committed
// prefix, so received_bytes never describes a partial chunk.
func (m *uploadManager) appendChunk(sess uploadrepo.Session, index int, body io.Reader, expected int64) (int64, error) {
	temp, ok := m.safeTemp(sess)
	if !ok {
		return 0, os.ErrInvalid
	}
	f, err := os.OpenFile(temp, os.O_WRONLY, 0o600)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	if _, err := f.Seek(int64(index)*sess.ChunkSize, io.SeekStart); err != nil {
		return 0, err
	}
	n, err := io.CopyBuffer(f, io.LimitReader(body, expected+1), make([]byte, uploadChunkCopyBytes))
	if err == nil && n != expected {
		err = errChunkSize
	}
	if err != nil {
		_ = f.Truncate(sess.ReceivedBytes)
		return n, err
	}
	return n, nil
}

// rollback truncates the staging file to a committed prefix. It is used when a
// chunk lost the compare-and-swap and when a write was interrupted.
func (m *uploadManager) rollback(sess uploadrepo.Session, size int64) {
	if temp, ok := m.safeTemp(sess); ok {
		_ = os.Truncate(temp, size)
	}
}

// hashChunkBody hashes at most expected bytes and reports how many it read.
func hashChunkBody(body io.Reader, expected int64) (int64, string, error) {
	h := sha256.New()
	n, err := io.CopyBuffer(h, io.LimitReader(body, expected+1), make([]byte, uploadChunkCopyBytes))
	if err != nil {
		return n, "", err
	}
	return n, hex.EncodeToString(h.Sum(nil)), nil
}

// hashUploadRegion hashes one committed range of the staging file, which is how
// a duplicate chunk is compared without storing a per-chunk hash.
func hashUploadRegion(path string, offset, length int64) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	if _, err := f.Seek(offset, io.SeekStart); err != nil {
		return "", err
	}
	h := sha256.New()
	if _, err := io.CopyBuffer(h, io.LimitReader(f, length), make([]byte, uploadChunkCopyBytes)); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// writeUploadChunkAccepted is the shared 200 of an append and an idempotent
// retry: the client learns the committed prefix either way.
func writeUploadChunkAccepted(w http.ResponseWriter, rid string, sess uploadrepo.Session, index int, received int64) {
	total := chunkCount(sess.Size, sess.ChunkSize)
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{
		OK: true,
		Data: agentapi.UploadChunkResult{
			UploadID: sess.ID, Index: index, ReceivedBytes: received,
			ChunksReceived: receivedChunks(received, sess.Size, sess.ChunkSize),
			Chunks:         total, Complete: received == sess.Size,
		},
		RequestID: rid,
	})
}

// writeUploadChunkError maps the byte-stream failures of one chunk.
func writeUploadChunkError(w http.ResponseWriter, err error, rid string) {
	switch {
	case errors.Is(err, errChunkSize):
		writeAPIError(w, http.StatusUnprocessableEntity, codeUploadSizeMismatch,
			"chunk length does not match the length of this index", rid)
	case errors.Is(err, os.ErrInvalid):
		writeAPIError(w, http.StatusInternalServerError, "internal", "upload staging path is invalid", rid)
	default:
		writeAPIError(w, http.StatusInternalServerError, "internal", "cannot store the chunk", rid)
	}
}

// parseUploadIndex rejects an index that is not a small non-negative integer
// before it reaches strconv or the DB.
func parseUploadIndex(raw string) (int, bool) {
	if raw == "" || len(raw) > 9 {
		return 0, false
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 0 || n >= uploadMaxChunkIndex {
		return 0, false
	}
	return n, true
}
