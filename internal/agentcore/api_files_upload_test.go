package agentcore

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"

	"saopanel/pkg/agentapi"
	"saopanel/pkg/approvaltoken"
)

func uploadURL(path string) string {
	return apiPathFilesUpload + "?" + url.Values{"path": {path}}.Encode()
}

func uploadFile(t *testing.T, fx *fileFixture, path, content string) agentapi.FileWriteResult {
	t.Helper()
	rec := apiWriteBody(t, fx.s, http.MethodPost, uploadURL(path), apiTestToken,
		[]byte(content), map[string]string{"If-None-Match": "*"})
	if rec.Code != http.StatusOK {
		t.Fatalf("upload %s: status = %d (%s)", path, rec.Code, rec.Body)
	}
	return dataAs[agentapi.FileWriteResult](t, envelopeOf(t, rec))
}

func TestFileUploadCreateAndOverwrite(t *testing.T) {
	fx := newFileFixture(t)
	target := filepath.Join(fx.root, "www", "upload.txt")

	created := uploadFile(t, fx, target, "one")
	if created.Path != target || created.SHA256 != fileSHA("one") || created.Bytes != 3 {
		t.Fatalf("created = %+v", created)
	}
	if created.ETag != `"file:`+fileSHA("one")+`"` {
		t.Fatalf("etag = %q", created.ETag)
	}
	if created.SnapshotID == "" {
		t.Fatal("upload did not report a snapshot id")
	}
	if body, err := os.ReadFile(target); err != nil || string(body) != "one" {
		t.Fatalf("file content = %q, %v", body, err)
	}

	rec := apiWriteBody(t, fx.s, http.MethodPost, uploadURL(target), apiTestToken,
		[]byte("two"), nil)
	wantAPIError(t, rec, http.StatusPreconditionRequired, "precondition_required")

	rec = apiWriteBody(t, fx.s, http.MethodPost, uploadURL(target), apiTestToken,
		[]byte("two"), map[string]string{"If-None-Match": "*"})
	wantAPIError(t, rec, http.StatusConflict, "already_exists")

	rec = apiWriteBody(t, fx.s, http.MethodPost, uploadURL(target), apiTestToken,
		[]byte("two"), map[string]string{"If-Match": `"file:stale"`})
	wantAPIError(t, rec, http.StatusConflict, "precondition_failed")

	rec = apiWriteBody(t, fx.s, http.MethodPost, uploadURL(target), apiTestToken,
		[]byte("two"), map[string]string{"If-Match": created.ETag})
	if rec.Code != http.StatusOK {
		t.Fatalf("overwrite: status = %d (%s)", rec.Code, rec.Body)
	}
	updated := dataAs[agentapi.FileWriteResult](t, envelopeOf(t, rec))
	if updated.SHA256 != fileSHA("two") || updated.ETag == created.ETag {
		t.Fatalf("updated = %+v (old etag %q)", updated, created.ETag)
	}
	if body, _ := os.ReadFile(target); string(body) != "two" {
		t.Fatalf("file content after overwrite = %q", body)
	}
}

// An upload is one body, so a zero-byte file is a valid request rather than an
// empty-body argument error.
func TestFileUploadEmptyBody(t *testing.T) {
	fx := newFileFixture(t)
	target := filepath.Join(fx.root, "www", "empty.bin")
	res := uploadFile(t, fx, target, "")
	if res.Bytes != 0 || res.SHA256 != fileSHA("") {
		t.Fatalf("empty upload = %+v", res)
	}
	info, err := os.Stat(target)
	if err != nil {
		t.Fatalf("stat empty file: %v", err)
	}
	if info.Size() != 0 {
		t.Fatalf("empty file size = %d", info.Size())
	}
}

func TestFileUploadRejectsNonRegularAndPolicy(t *testing.T) {
	fx := newFileFixture(t)
	dir := filepath.Join(fx.root, "www", "site")
	rec := apiWriteBody(t, fx.s, http.MethodPost, uploadURL(dir), apiTestToken,
		[]byte("x"), nil)
	wantAPIError(t, rec, http.StatusUnprocessableEntity, "args_invalid")

	rec = apiWriteBody(t, fx.s, http.MethodPost,
		uploadURL("/etc/saopanel-upload-test"), apiTestToken, []byte("x"), nil)
	wantAPIError(t, rec, http.StatusForbidden, "path_denied")
}

// TestFileUploadBodyBounds proves the upload bound is not the 4 MiB write
// bound, and that the 64 MiB limit is inclusive. A real 64 MiB body would make
// the suite slow and memory-hungry, so the ceiling is pinned through
// ContentLength; the 4 MiB+1 request below is a real body.
func TestFileUploadBodyBounds(t *testing.T) {
	fx := newFileFixture(t)
	target := filepath.Join(fx.root, "www", "big-upload.bin")
	body := bytes.Repeat([]byte("a"), maxFileWriteBytes+1)
	res := uploadFile(t, fx, target, string(body))
	if res.Bytes != int64(len(body)) || res.SHA256 != fileSHA(string(body)) {
		t.Fatalf("4 MiB+1 upload = %+v", res)
	}

	atLimit := filepath.Join(fx.root, "www", "at-limit.bin")
	req := httptest.NewRequest(http.MethodPost, uploadURL(atLimit), bytes.NewReader([]byte("edge")))
	req.Header.Set("Authorization", "Bearer "+apiTestToken)
	req.ContentLength = fileUploadMaxBytes
	rec := httptest.NewRecorder()
	fx.s.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("exact-limit upload: status = %d (%s)", rec.Code, rec.Body)
	}

	over := filepath.Join(fx.root, "www", "over-limit.bin")
	req = httptest.NewRequest(http.MethodPost, uploadURL(over), bytes.NewReader([]byte("x")))
	req.Header.Set("Authorization", "Bearer "+apiTestToken)
	req.ContentLength = fileUploadMaxBytes + 1
	rec = httptest.NewRecorder()
	fx.s.ServeHTTP(rec, req)
	wantAPIError(t, rec, http.StatusRequestEntityTooLarge, "payload_too_large")
	if _, err := os.Lstat(over); !os.IsNotExist(err) {
		t.Fatalf("oversized upload created %s", over)
	}
}

// TestFileUploadApproval covers the two gates that read the body before the
// handler: a 4 MiB+1 upload must survive the approval hash, and its token must
// name files.upload rather than files.write.
func TestFileUploadApproval(t *testing.T) {
	fx := newApprovalFixture(t)
	target := filepath.Join(fx.root, "www", "approved-upload.bin")
	body := bytes.Repeat([]byte("a"), maxFileWriteBytes+1)
	u := uploadURL(target)
	token := fx.mint(t, apiToolFilesUpload, http.MethodPost, u, body, nil)

	rec := fx.do(t, http.MethodPost, u, body, token)
	if rec.Code != http.StatusOK {
		t.Fatalf("approved upload: status = %d (%s)", rec.Code, rec.Body)
	}
	res := dataAs[agentapi.FileWriteResult](t, envelopeOf(t, rec))
	if res.Bytes != int64(len(body)) || res.Path != target {
		t.Fatalf("result = %+v", res)
	}
	row := fx.lastConsumed(t)
	if row.tool != apiToolFilesUpload {
		t.Fatalf("consumed tool = %q, want %q", row.tool, apiToolFilesUpload)
	}
	if row.argsHash != approvaltoken.ArgsHash(http.MethodPost, u, body) {
		t.Fatalf("args_hash does not bind the upload body")
	}

	wrong := filepath.Join(fx.root, "www", "wrong-tool.bin")
	wrongURL := uploadURL(wrong)
	wrongToken := fx.mint(t, apiToolFilesWrite, http.MethodPost, wrongURL, []byte("x"), nil)
	wantAPIError(t, fx.do(t, http.MethodPost, wrongURL, []byte("x"), wrongToken),
		http.StatusForbidden, codeApprovalToolMismatch)
}

// The idempotency table buffers the upload body too. A replay must return the
// first response without spending the approval a second time.
func TestFileUploadIdempotentReplay(t *testing.T) {
	fx := newApprovalFixture(t)
	target := filepath.Join(fx.root, "www", "idem-upload.bin")
	u := uploadURL(target)
	body := []byte("idempotent upload")
	token := fx.mint(t, apiToolFilesUpload, http.MethodPost, u, body, nil)
	headers := map[string]string{apiApprovalHeader: token, apiIdemHeader: "upload-key-1"}

	first := apiWriteBody(t, fx.s, http.MethodPost, u, apiTestToken, body, headers)
	if first.Code != http.StatusOK {
		t.Fatalf("first upload: status = %d (%s)", first.Code, first.Body)
	}
	second := apiWriteBody(t, fx.s, http.MethodPost, u, apiTestToken, body, headers)
	if second.Code != http.StatusOK || second.Header().Get(apiIdemReplayedHeader) != "true" {
		t.Fatalf("replay = %d %q", second.Code, second.Header().Get(apiIdemReplayedHeader))
	}
	if second.Body.String() != first.Body.String() {
		t.Fatalf("replay body = %q, want %q", second.Body, first.Body)
	}
	if n := fx.consumedCount(t); n != 1 {
		t.Fatalf("replay consumed %d approval tokens, want 1", n)
	}
}
