package agentcore

// Chunked upload limits and gates: quota, the init approval, concurrent
// commits, preconditions captured at init, and the cleanup pass.

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"saopanel/internal/core/uploadrepo"
	"saopanel/pkg/agentapi"
)

func TestUploadSessionQuota(t *testing.T) {
	fx := newUploadFixture(t)
	fx.s.uploads.quota.MaxSessions = 1
	path := filepath.Join(fx.root, "www", "quota.bin")
	first, rec := fx.initUpload(t, agentapi.UploadInitRequest{Path: path, Size: 4}, nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("first init: %d (%s)", rec.Code, rec.Body)
	}
	_, rec = fx.initUpload(t, agentapi.UploadInitRequest{Path: path, Size: 4}, nil)
	wantAPIError(t, rec, http.StatusInsufficientStorage, codeUploadQuotaExceeded)
	if rec := fx.cancel(t, first.UploadID); rec.Code != http.StatusOK {
		t.Fatalf("cancel: %d (%s)", rec.Code, rec.Body)
	}

	fx.s.uploads.quota = uploadrepo.Limits{MaxSessions: 8, MaxBytes: 10}
	second, rec := fx.initUpload(t, agentapi.UploadInitRequest{Path: path, Size: 4}, nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("init after cancel: %d (%s)", rec.Code, rec.Body)
	}
	_, rec = fx.initUpload(t, agentapi.UploadInitRequest{Path: path, Size: 11}, nil)
	wantAPIError(t, rec, http.StatusInsufficientStorage, codeUploadQuotaExceeded)
	if _, rec := fx.initUpload(t, agentapi.UploadInitRequest{Path: path, Size: 6}, nil); rec.Code != http.StatusCreated {
		t.Fatalf("init at the byte quota: %d (%s)", rec.Code, rec.Body)
	}
	if rec := fx.cancel(t, second.UploadID); rec.Code != http.StatusOK {
		t.Fatalf("cancel second: %d (%s)", rec.Code, rec.Body)
	}
}

// TestUploadSessionApprovalAtInit proves the split the protocol promises: init
// spends the `files.upload` approval, while chunks and complete carry none.
func TestUploadSessionApprovalAtInit(t *testing.T) {
	fx := newApprovalFixture(t)
	target := filepath.Join(fx.root, "www", "approved-chunked.bin")
	body := jsonBytes(t, agentapi.UploadInitRequest{Path: target, Size: 4})

	rec := apiWriteBody(t, fx.s, http.MethodPost, apiPathFilesUploads, apiTestToken, body, nil)
	wantAPIError(t, rec, http.StatusForbidden, codeApprovalRequired)

	wrong := fx.mint(t, apiToolFilesWrite, http.MethodPost, apiPathFilesUploads, body, nil)
	rec = fx.do(t, http.MethodPost, apiPathFilesUploads, body, wrong)
	wantAPIError(t, rec, http.StatusForbidden, codeApprovalToolMismatch)

	token := fx.mint(t, apiToolFilesUpload, http.MethodPost, apiPathFilesUploads, body, nil)
	rec = fx.do(t, http.MethodPost, apiPathFilesUploads, body, token)
	if rec.Code != http.StatusCreated {
		t.Fatalf("approved init: %d (%s)", rec.Code, rec.Body)
	}
	res := dataAs[agentapi.UploadInitResult](t, envelopeOf(t, rec))
	consumed := fx.lastConsumed(t)
	if consumed.tool != apiToolFilesUpload {
		t.Fatalf("consumed tool = %q", consumed.tool)
	}
	var approvalID string
	if err := fx.db.SQL().QueryRow(`SELECT approval_id FROM upload_sessions WHERE id = ?`,
		res.UploadID).Scan(&approvalID); err != nil {
		t.Fatalf("read session approval id: %v", err)
	}
	if approvalID != consumed.jti {
		t.Fatalf("session approval id = %q, want jti %q", approvalID, consumed.jti)
	}
	// No token on the data plane: the session created under the approval is
	// the authorisation.
	chunkPath := apiPathFilesUploads + "/" + res.UploadID + "/chunks/0"
	if rec := fx.do(t, http.MethodPut, chunkPath, []byte("data"), ""); rec.Code != http.StatusOK {
		t.Fatalf("chunk without approval: %d (%s)", rec.Code, rec.Body)
	}
	if rec := fx.do(t, http.MethodPost, apiPathFilesUploads+"/"+res.UploadID+"/complete", nil, ""); rec.Code != http.StatusOK {
		t.Fatalf("complete without approval: %d (%s)", rec.Code, rec.Body)
	}
	assertUploadSessionDone(t, fx.db, fx.s.uploads, res.UploadID)
}

// TestUploadSessionConcurrentComplete races two commits: the state claim is the
// lock, so exactly one pipeline may touch the target.
func TestUploadSessionConcurrentComplete(t *testing.T) {
	fx := newUploadFixture(t)
	target := filepath.Join(fx.root, "www", "race.bin")
	data := uploadTestData(1 << 20)
	res, rec := fx.initUpload(t, agentapi.UploadInitRequest{Path: target, Size: int64(len(data))}, nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("init: %d (%s)", rec.Code, rec.Body)
	}
	if rec := fx.chunk(t, res.UploadID, 0, data); rec.Code != http.StatusOK {
		t.Fatalf("chunk: %d (%s)", rec.Code, rec.Body)
	}
	path := apiPathFilesUploads + "/" + res.UploadID + "/complete"
	statuses := make([]int, 2)
	var wg sync.WaitGroup
	for i := range statuses {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			req := httptest.NewRequest(http.MethodPost, path, nil)
			req.Header.Set("Authorization", "Bearer "+apiTestToken)
			rec := httptest.NewRecorder()
			fx.s.ServeHTTP(rec, req)
			statuses[i] = rec.Code
		}(i)
	}
	wg.Wait()
	ok, other := 0, 0
	for _, status := range statuses {
		switch status {
		case http.StatusOK:
			// One real commit and, if the retry arrived after the result was
			// stored, its replay. Both are answered 200; the state claim makes
			// sure only one pipeline touched the target.
			ok++
		case http.StatusConflict, http.StatusNotFound:
			other++
		default:
			t.Fatalf("unexpected complete status %d (all %v)", status, statuses)
		}
	}
	if ok < 1 || ok+other != 2 {
		t.Fatalf("complete statuses = %v", statuses)
	}
	if info, err := os.Stat(target); err != nil || info.Size() != int64(len(data)) {
		t.Fatalf("target: %v size=%v", err, info)
	}
	fx.assertCommitted(t, res.UploadID)
}

// TestUploadSessionConcurrentChunkSameIndex races two bodies for one index. The
// per-session lock means the second call is evaluated against the committed
// prefix, so it is a divergent duplicate (409), never a second writer into the
// same byte range.
func TestUploadSessionConcurrentChunkSameIndex(t *testing.T) {
	fx := newUploadFixture(t)
	target := filepath.Join(fx.root, "www", "same-index.bin")
	res, rec := fx.initUpload(t, agentapi.UploadInitRequest{
		Path: target, Size: int64(uploadChunkSize) + 1,
	}, nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("init: %d (%s)", rec.Code, rec.Body)
	}
	a := uploadTestData(int(uploadChunkSize))
	b := make([]byte, uploadChunkSize)
	for i := range b {
		b[i] = 0xbb
	}
	path := apiPathFilesUploads + "/" + res.UploadID + "/chunks/0"
	statuses := make([]int, 2)
	var wg sync.WaitGroup
	for i, body := range [][]byte{a, b} {
		wg.Add(1)
		go func(i int, body []byte) {
			defer wg.Done()
			req := httptest.NewRequest(http.MethodPut, path, bytes.NewReader(body))
			req.Header.Set("Authorization", "Bearer "+apiTestToken)
			rec := httptest.NewRecorder()
			fx.s.ServeHTTP(rec, req)
			statuses[i] = rec.Code
		}(i, body)
	}
	wg.Wait()
	ok, rejected := 0, 0
	for _, status := range statuses {
		switch status {
		case http.StatusOK:
			ok++
		case http.StatusConflict:
			rejected++
		default:
			t.Fatalf("unexpected chunk status %d (all %v)", status, statuses)
		}
	}
	if ok != 1 || rejected != 1 {
		t.Fatalf("chunk statuses = %v, want one 200 and one 409", statuses)
	}
	var received int64
	if err := fx.db.SQL().QueryRow(`SELECT received_bytes FROM upload_sessions WHERE id = ?`,
		res.UploadID).Scan(&received); err != nil || received != int64(uploadChunkSize) {
		t.Fatalf("received = %d, %v", received, err)
	}
	// The session is still usable: the last byte commits whichever body won.
	if rec := fx.chunk(t, res.UploadID, 1, []byte{0x01}); rec.Code != http.StatusOK {
		t.Fatalf("last chunk: %d (%s)", rec.Code, rec.Body)
	}
	if rec := fx.complete(t, res.UploadID); rec.Code != http.StatusOK {
		t.Fatalf("complete: %d (%s)", rec.Code, rec.Body)
	}
	fx.assertCommitted(t, res.UploadID)
}

// TestUploadSessionCompleteReplay covers the lost-answer retry: the second
// complete returns the stored result without running the pipeline again, and
// the row is retained for one hour before cleanup.
func TestUploadSessionCompleteReplay(t *testing.T) {
	fx := newUploadFixture(t)
	target := filepath.Join(fx.root, "www", "replay-complete.bin")
	res, rec := fx.initUpload(t, agentapi.UploadInitRequest{Path: target, Size: 4}, nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("init: %d (%s)", rec.Code, rec.Body)
	}
	if rec := fx.chunk(t, res.UploadID, 0, []byte("data")); rec.Code != http.StatusOK {
		t.Fatalf("chunk: %d (%s)", rec.Code, rec.Body)
	}
	first := fx.complete(t, res.UploadID)
	if first.Code != http.StatusOK {
		t.Fatalf("first complete: %d (%s)", first.Code, first.Body)
	}
	created := dataAs[agentapi.FileWriteResult](t, envelopeOf(t, first))
	var state string
	if err := fx.db.SQL().QueryRow(`SELECT state FROM upload_sessions WHERE id = ?`,
		res.UploadID).Scan(&state); err != nil || state != string(uploadrepo.StateDone) {
		t.Fatalf("state after commit = %q, %v", state, err)
	}
	if temp, _ := fx.s.uploads.tempFor(res.UploadID); temp != "" {
		if _, err := os.Lstat(temp); !os.IsNotExist(err) {
			t.Fatal("staging file survived a successful commit")
		}
	}

	second := fx.complete(t, res.UploadID)
	if second.Code != http.StatusOK {
		t.Fatalf("replayed complete: %d (%s)", second.Code, second.Body)
	}
	replayed := dataAs[agentapi.FileWriteResult](t, envelopeOf(t, second))
	if replayed.SHA256 != created.SHA256 || replayed.SnapshotID != created.SnapshotID ||
		replayed.ETag != created.ETag || replayed.Path != created.Path {
		t.Fatalf("replayed result = %+v, want %+v", replayed, created)
	}
	if body, _ := os.ReadFile(target); string(body) != "data" {
		t.Fatalf("target after replay = %q", body)
	}

	fx.clock.at = fx.clock.Now().Add(uploadDoneRetention + time.Minute)
	fx.s.uploads.purgeExpired(context.Background())
	fx.assertClean(t)
	if rec := fx.complete(t, res.UploadID); rec.Code != http.StatusNotFound {
		t.Fatalf("complete after retention: %d (%s)", rec.Code, rec.Body)
	}
}

// TestUploadSessionOverwritePrecondition re-applies the If-Match captured at
// init: a file changed during the transfer is refused and left untouched, and
// an unchanged one is replaced.
func TestUploadSessionOverwritePrecondition(t *testing.T) {
	fx := newUploadFixture(t)
	target := filepath.Join(fx.root, "www", "precondition.bin")
	writeFixture(t, target, "old", 0o644)
	etag := `"file:` + fileSHA("old") + `"`

	res, rec := fx.initUpload(t, agentapi.UploadInitRequest{Path: target, Size: 3},
		map[string]string{"If-Match": etag})
	if rec.Code != http.StatusCreated {
		t.Fatalf("init overwrite: %d (%s)", rec.Code, rec.Body)
	}
	if rec := fx.chunk(t, res.UploadID, 0, []byte("new")); rec.Code != http.StatusOK {
		t.Fatalf("chunk: %d (%s)", rec.Code, rec.Body)
	}
	// Another writer changes the file while the upload is in flight.
	writeFixture(t, target, "mid", 0o644)
	rec = fx.complete(t, res.UploadID)
	if rec.Code != http.StatusConflict {
		t.Fatalf("stale overwrite complete: %d (%s)", rec.Code, rec.Body)
	}
	if code := envelopeOf(t, rec).Error.Code; code != "precondition_failed" {
		t.Fatalf("stale overwrite code = %q", code)
	}
	if body, _ := os.ReadFile(target); string(body) != "mid" {
		t.Fatalf("target after refused commit = %q", body)
	}
	fx.assertClean(t)

	current := `"file:` + fileSHA("mid") + `"`
	res, rec = fx.initUpload(t, agentapi.UploadInitRequest{Path: target, Size: 3},
		map[string]string{"If-Match": current})
	if rec.Code != http.StatusCreated {
		t.Fatalf("init overwrite 2: %d (%s)", rec.Code, rec.Body)
	}
	if rec := fx.chunk(t, res.UploadID, 0, []byte("new")); rec.Code != http.StatusOK {
		t.Fatalf("chunk: %d (%s)", rec.Code, rec.Body)
	}
	if rec := fx.complete(t, res.UploadID); rec.Code != http.StatusOK {
		t.Fatalf("complete overwrite: %d (%s)", rec.Code, rec.Body)
	}
	if body, _ := os.ReadFile(target); string(body) != "new" {
		t.Fatalf("target after overwrite = %q", body)
	}
	fx.assertCommitted(t, res.UploadID)
}

// TestUploadSessionCreatePrecondition refuses a target that appeared after an
// If-None-Match: * init.
func TestUploadSessionCreatePrecondition(t *testing.T) {
	fx := newUploadFixture(t)
	created := filepath.Join(fx.root, "www", "appeared.bin")
	res, rec := fx.initUpload(t, agentapi.UploadInitRequest{Path: created, Size: 4},
		map[string]string{"If-None-Match": "*"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("init create: %d (%s)", rec.Code, rec.Body)
	}
	if rec := fx.chunk(t, res.UploadID, 0, []byte("data")); rec.Code != http.StatusOK {
		t.Fatalf("chunk: %d (%s)", rec.Code, rec.Body)
	}
	writeFixture(t, created, "race", 0o644)
	rec = fx.complete(t, res.UploadID)
	wantAPIError(t, rec, http.StatusConflict, "already_exists")
	fx.assertClean(t)
}
