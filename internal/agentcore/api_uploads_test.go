package agentcore

// Chunked upload end-to-end tests: init, ordered chunks, commit, retries,
// cancel and expiry. A 70 MiB file crosses the old 64 MiB synchronous bound,
// which is the reason this surface exists.

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"saopanel/pkg/agentapi"
)

func TestUploadSessionChunkedCommit70MiB(t *testing.T) {
	fx := newUploadFixture(t)
	target := filepath.Join(fx.root, "www", "big.bin")
	data := uploadTestData(70 << 20)
	sum := sha256.Sum256(data)

	res, rec := fx.initUpload(t, agentapi.UploadInitRequest{
		Path: target, Size: int64(len(data)), SHA256: hex.EncodeToString(sum[:]),
	}, map[string]string{"If-None-Match": "*"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("init: status = %d (%s)", rec.Code, rec.Body)
	}
	if res.UploadID == "" || len(res.UploadID) != 32 {
		t.Fatalf("upload id = %q", res.UploadID)
	}
	if res.ChunkSize != uploadChunkSize || res.Chunks != 9 {
		t.Fatalf("chunk size/chunks = %d/%d, want %d/9", res.ChunkSize, res.Chunks, uploadChunkSize)
	}
	if res.MaxBytes != uploadMaxBytes {
		t.Fatalf("max_bytes = %d, want %d", res.MaxBytes, uploadMaxBytes)
	}
	if got := res.ExpiresAt.Sub(fx.clock.Now()); got != uploadSessionTTL {
		t.Fatalf("expiry = %v from now, want %v", got, uploadSessionTTL)
	}

	uploadAllChunks(t, fx, res, data)

	rec = fx.complete(t, res.UploadID)
	if rec.Code != http.StatusOK {
		t.Fatalf("complete: status = %d (%s)", rec.Code, rec.Body)
	}
	written := dataAs[agentapi.FileWriteResult](t, envelopeOf(t, rec))
	if written.Path != target || written.Bytes != int64(len(data)) {
		t.Fatalf("result = %+v", written)
	}
	if written.SHA256 != hex.EncodeToString(sum[:]) {
		t.Fatalf("sha256 = %s, want %x", written.SHA256, sum)
	}
	if written.ETag != `"file:`+written.SHA256+`"` || written.SnapshotID == "" {
		t.Fatalf("etag/snapshot = %q/%q", written.ETag, written.SnapshotID)
	}
	info, err := os.Stat(target)
	if err != nil || info.Size() != int64(len(data)) {
		t.Fatalf("stat target: %v, size = %v", err, info)
	}
	if got := fileHash(t, target); got != written.SHA256 {
		t.Fatalf("target hash = %s, want %s", got, written.SHA256)
	}
	fx.assertCommitted(t, res.UploadID)
}

// uploadAllChunks sends every index and checks the committed prefix after each
// one, including the partial last chunk.
func uploadAllChunks(t *testing.T, fx *uploadFixture, res agentapi.UploadInitResult, data []byte) {
	t.Helper()
	for i := 0; i < res.Chunks; i++ {
		start := i * int(res.ChunkSize)
		end := start + int(res.ChunkSize)
		if end > len(data) {
			end = len(data)
		}
		rec := fx.chunk(t, res.UploadID, i, data[start:end])
		if rec.Code != http.StatusOK {
			t.Fatalf("chunk %d: status = %d (%s)", i, rec.Code, rec.Body)
		}
		cr := dataAs[agentapi.UploadChunkResult](t, envelopeOf(t, rec))
		if cr.ReceivedBytes != int64(end) || cr.ChunksReceived != i+1 {
			t.Fatalf("chunk %d answer = %+v", i, cr)
		}
		if got := cr.Complete; got != (i == res.Chunks-1) {
			t.Fatalf("chunk %d complete = %v", i, got)
		}
	}
}

func TestUploadSessionOrderingAndRetries(t *testing.T) {
	fx := newUploadFixture(t)
	target := filepath.Join(fx.root, "www", "ordered.bin")
	size := int64(uploadChunkSize) + 10
	res, rec := fx.initUpload(t, agentapi.UploadInitRequest{Path: target, Size: size}, nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("init: %d (%s)", rec.Code, rec.Body)
	}
	first := uploadTestData(int(uploadChunkSize))
	last := uploadTestData(10)

	if rec := fx.chunk(t, res.UploadID, 1, last); rec.Code != http.StatusConflict {
		t.Fatalf("out-of-order chunk: status = %d (%s)", rec.Code, rec.Body)
	} else if code := envelopeOf(t, rec).Error.Code; code != codeUploadOutOfOrder {
		t.Fatalf("out-of-order code = %q", code)
	}
	if rec := fx.chunk(t, res.UploadID, 0, first); rec.Code != http.StatusOK {
		t.Fatalf("first chunk: %d (%s)", rec.Code, rec.Body)
	}
	// The same index and bytes is a retry: the client did not see the 200.
	dup := fx.chunk(t, res.UploadID, 0, first)
	if dup.Code != http.StatusOK {
		t.Fatalf("idempotent retry: %d (%s)", dup.Code, dup.Body)
	}
	cr := dataAs[agentapi.UploadChunkResult](t, envelopeOf(t, dup))
	if cr.ReceivedBytes != int64(uploadChunkSize) || cr.Complete {
		t.Fatalf("retry answer = %+v", cr)
	}
	// A different body at a committed index is not the same retry.
	different := append([]byte(nil), first...)
	different[0] ^= 0xff
	conflict := fx.chunk(t, res.UploadID, 0, different)
	if conflict.Code != http.StatusConflict {
		t.Fatalf("divergent retry: %d (%s)", conflict.Code, conflict.Body)
	}
	if code := envelopeOf(t, conflict).Error.Code; code != codeUploadChunkDup {
		t.Fatalf("divergent retry code = %q", code)
	}
	// Length is exact; one byte either way is rejected without committing.
	if rec := fx.chunk(t, res.UploadID, 1, append(last, 0)); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("long chunk: %d (%s)", rec.Code, rec.Body)
	}
	if rec := fx.chunk(t, res.UploadID, 1, last[:9]); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("short chunk: %d (%s)", rec.Code, rec.Body)
	}
	if rec := fx.chunk(t, res.UploadID, 2, last); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("index past the end: %d (%s)", rec.Code, rec.Body)
	}
	if rec := fx.chunk(t, res.UploadID, 1, last); rec.Code != http.StatusOK {
		t.Fatalf("last chunk: %d (%s)", rec.Code, rec.Body)
	}
	if rec := fx.complete(t, res.UploadID); rec.Code != http.StatusOK {
		t.Fatalf("complete: %d (%s)", rec.Code, rec.Body)
	}
	if info, err := os.Stat(target); err != nil || info.Size() != size {
		t.Fatalf("target: %v size=%v", err, info)
	}
	fx.assertCommitted(t, res.UploadID)
}

func TestUploadSessionCancelRemovesStaging(t *testing.T) {
	fx := newUploadFixture(t)
	res, rec := fx.initUpload(t, agentapi.UploadInitRequest{
		Path: filepath.Join(fx.root, "www", "cancelled.bin"), Size: 16,
	}, nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("init: %d (%s)", rec.Code, rec.Body)
	}
	if rec := fx.chunk(t, res.UploadID, 0, uploadTestData(16)); rec.Code != http.StatusOK {
		t.Fatalf("chunk: %d (%s)", rec.Code, rec.Body)
	}
	rec = fx.cancel(t, res.UploadID)
	if rec.Code != http.StatusOK {
		t.Fatalf("cancel: %d (%s)", rec.Code, rec.Body)
	}
	cancelled := dataAs[agentapi.UploadCancelResult](t, envelopeOf(t, rec))
	if !cancelled.Cancelled || cancelled.BytesRemoved != 16 {
		t.Fatalf("cancel answer = %+v", cancelled)
	}
	fx.assertClean(t)
	if rec := fx.chunk(t, res.UploadID, 0, uploadTestData(16)); rec.Code != http.StatusNotFound {
		t.Fatalf("chunk after cancel: %d (%s)", rec.Code, rec.Body)
	}
	if rec := fx.cancel(t, res.UploadID); rec.Code != http.StatusNotFound {
		t.Fatalf("second cancel: %d (%s)", rec.Code, rec.Body)
	}
}

func TestUploadSessionExpiry(t *testing.T) {
	fx := newUploadFixture(t)
	res, rec := fx.initUpload(t, agentapi.UploadInitRequest{
		Path: filepath.Join(fx.root, "www", "expired.bin"), Size: 4,
	}, nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("init: %d (%s)", rec.Code, rec.Body)
	}
	fx.clock.at = apiTestNow.Add(uploadSessionTTL + time.Second)
	if rec := fx.chunk(t, res.UploadID, 0, []byte("late")); rec.Code != http.StatusGone {
		t.Fatalf("expired chunk: %d (%s)", rec.Code, rec.Body)
	}
	fx.assertClean(t)

	second, rec := fx.initUpload(t, agentapi.UploadInitRequest{
		Path: filepath.Join(fx.root, "www", "expired2.bin"), Size: 4,
	}, nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("second init: %d (%s)", rec.Code, rec.Body)
	}
	fx.clock.at = apiTestNow.Add(2 * (uploadSessionTTL + time.Second))
	if rec := fx.complete(t, second.UploadID); rec.Code != http.StatusGone {
		t.Fatalf("expired complete: %d (%s)", rec.Code, rec.Body)
	}
	fx.assertClean(t)
}

func TestUploadSessionWrongHashNeverTouchesTarget(t *testing.T) {
	fx := newUploadFixture(t)
	target := filepath.Join(fx.root, "www", "hash.bin")
	wrong := sha256.Sum256([]byte("different"))
	res, rec := fx.initUpload(t, agentapi.UploadInitRequest{
		Path: target, Size: 4, SHA256: hex.EncodeToString(wrong[:]),
	}, map[string]string{"If-None-Match": "*"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("init: %d (%s)", rec.Code, rec.Body)
	}
	if rec := fx.chunk(t, res.UploadID, 0, []byte("good")); rec.Code != http.StatusOK {
		t.Fatalf("chunk: %d (%s)", rec.Code, rec.Body)
	}
	rec = fx.complete(t, res.UploadID)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("complete: %d (%s)", rec.Code, rec.Body)
	}
	if code := envelopeOf(t, rec).Error.Code; code != codeUploadHashMismatch {
		t.Fatalf("complete code = %q", code)
	}
	if _, err := os.Lstat(target); !os.IsNotExist(err) {
		t.Fatalf("wrong-hash commit created %s", target)
	}
	fx.assertClean(t)
}

// TestUploadSessionPathPolicy keeps the init path on the same three-ring policy
// as every other write: a system path is denied before a session exists.
// TestUploadInitIdempotentReplay pins the retry contract of the one
// approval-gated call: the same Idempotency-Key returns the session the agent
// already created instead of reserving a second quota slot.
func TestUploadInitIdempotentReplay(t *testing.T) {
	fx := newUploadFixture(t)
	body := jsonBytes(t, agentapi.UploadInitRequest{
		Path: filepath.Join(fx.root, "www", "replay.bin"), Size: 4,
	})
	headers := map[string]string{"Idempotency-Key": "upload-replay-1"}
	first := apiWriteBody(t, fx.s, http.MethodPost, apiPathFilesUploads, apiTestToken, body, headers)
	if first.Code != http.StatusCreated {
		t.Fatalf("first init: %d (%s)", first.Code, first.Body)
	}
	second := apiWriteBody(t, fx.s, http.MethodPost, apiPathFilesUploads, apiTestToken, body, headers)
	if second.Code != http.StatusCreated {
		t.Fatalf("replayed init: %d (%s)", second.Code, second.Body)
	}
	a := dataAs[agentapi.UploadInitResult](t, envelopeOf(t, first))
	b := dataAs[agentapi.UploadInitResult](t, envelopeOf(t, second))
	if a.UploadID != b.UploadID {
		t.Fatalf("replay created %s, want %s", b.UploadID, a.UploadID)
	}
	var sessions int
	if err := fx.db.SQL().QueryRow(`SELECT COUNT(1) FROM upload_sessions`).Scan(&sessions); err != nil {
		t.Fatalf("count sessions: %v", err)
	}
	if sessions != 1 {
		t.Fatalf("sessions = %d, want 1", sessions)
	}
	if rec := fx.cancel(t, a.UploadID); rec.Code != http.StatusOK {
		t.Fatalf("cancel: %d (%s)", rec.Code, rec.Body)
	}
	fx.assertClean(t)
}

func TestUploadSessionPathPolicy(t *testing.T) {
	fx := newUploadFixture(t)
	_, rec := fx.initUpload(t, agentapi.UploadInitRequest{
		Path: "/etc/saopanel-upload-test", Size: 1,
	}, nil)
	wantAPIError(t, rec, http.StatusForbidden, "path_denied")

	_, rec = fx.initUpload(t, agentapi.UploadInitRequest{
		Path: "www/relative.bin", Size: 1,
	}, nil)
	wantAPIError(t, rec, http.StatusUnprocessableEntity, "args_invalid")

	_, rec = fx.initUpload(t, agentapi.UploadInitRequest{
		Path: filepath.Join(fx.root, "www", "site"), Size: 1,
	}, nil)
	wantAPIError(t, rec, http.StatusUnprocessableEntity, "args_invalid")

	_, rec = fx.initUpload(t, agentapi.UploadInitRequest{
		Path: filepath.Join(fx.root, "www", "too-big.bin"), Size: uploadMaxBytes + 1,
	}, nil)
	wantAPIError(t, rec, http.StatusRequestEntityTooLarge, "payload_too_large")

	if rec := fx.chunk(t, "not-an-id", 0, []byte("x")); rec.Code != http.StatusNotFound {
		t.Fatalf("malformed id: %d (%s)", rec.Code, rec.Body)
	}
	fx.assertClean(t)
}
