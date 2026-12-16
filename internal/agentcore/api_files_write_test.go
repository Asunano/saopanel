package agentcore

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"

	"saopanel/pkg/agentapi"
)

// apiWriteBody runs one request with a raw body and optional headers. The
// fixture token is used unless token is empty (the 401 case).
func apiWriteBody(t *testing.T, s *APIServer, method, path, token string, body []byte, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, bytes.NewReader(body))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	return rec
}

func apiWriteJSON(t *testing.T, s *APIServer, path string, v any) *httptest.ResponseRecorder {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal body: %v", err)
	}
	return apiWriteBody(t, s, http.MethodPost, path, apiTestToken, raw,
		map[string]string{"Content-Type": "application/json"})
}

func wantAPIError(t *testing.T, rec *httptest.ResponseRecorder, status int, code string) *agentapi.Error {
	t.Helper()
	if rec.Code != status {
		t.Fatalf("status = %d, want %d (%s)", rec.Code, status, rec.Body)
	}
	env := envelopeOf(t, rec)
	if env.Error == nil || env.Error.Code != code {
		t.Fatalf("error = %+v, want code %q", env.Error, code)
	}
	return env.Error
}

func contentURL(path string) string {
	return apiPathFilesContent + "?" + url.Values{"path": {path}}.Encode()
}

func fileSHA(content string) string {
	sum := sha256.Sum256([]byte(content))
	return hex.EncodeToString(sum[:])
}

// putNewFile creates a file through the API and returns the result. It makes
// the write fixtures obvious: every one of them is a real HTTP request.
func putNewFile(t *testing.T, fx *fileFixture, path, content string) agentapi.FileWriteResult {
	t.Helper()
	rec := apiWriteBody(t, fx.s, http.MethodPut, contentURL(path), apiTestToken,
		[]byte(content), map[string]string{"If-None-Match": "*"})
	if rec.Code != http.StatusOK {
		t.Fatalf("create %s: status = %d (%s)", path, rec.Code, rec.Body)
	}
	return dataAs[agentapi.FileWriteResult](t, envelopeOf(t, rec))
}

func TestFileWriteCreateAndOverwrite(t *testing.T) {
	fx := newFileFixture(t)
	target := filepath.Join(fx.root, "www", "new.txt")

	rec := apiWriteBody(t, fx.s, http.MethodPut, contentURL(target), apiTestToken,
		[]byte("one"), map[string]string{"If-None-Match": "*"})
	if rec.Code != http.StatusOK {
		t.Fatalf("create: status = %d (%s)", rec.Code, rec.Body)
	}
	created := dataAs[agentapi.FileWriteResult](t, envelopeOf(t, rec))
	if created.Path != target || created.SHA256 != fileSHA("one") || created.Bytes != 3 {
		t.Fatalf("created = %+v", created)
	}
	if created.ETag != `"file:`+fileSHA("one")+`"` {
		t.Fatalf("etag = %q", created.ETag)
	}
	if got := rec.Header().Get("ETag"); got != created.ETag {
		t.Fatalf("ETag header = %q, want %q", got, created.ETag)
	}
	if created.SnapshotID == "" {
		t.Fatal("create did not report a snapshot id")
	}
	if body, err := os.ReadFile(target); err != nil || string(body) != "one" {
		t.Fatalf("file content = %q, %v", body, err)
	}

	// Overwrite requires the etag returned by the create.
	rec = apiWriteBody(t, fx.s, http.MethodPut, contentURL(target), apiTestToken,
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

// The stat etag and the write etag are the same value: a client must be able
// to read a file's stat and go straight to an If-Match overwrite.
func TestFileStatETagMatchesWrite(t *testing.T) {
	fx := newFileFixture(t)
	target := filepath.Join(fx.root, "www", "stat-etag.txt")
	created := putNewFile(t, fx, target, "hello")

	rec := apiGet(t, fx.s, apiPathFilesStat, pathQuery(target))
	if rec.Code != http.StatusOK {
		t.Fatalf("stat: status = %d (%s)", rec.Code, rec.Body)
	}
	entry := dataAs[agentapi.FileEntry](t, envelopeOf(t, rec))
	if entry.ETag != created.ETag {
		t.Fatalf("stat etag = %q, write etag = %q", entry.ETag, created.ETag)
	}

	// The stat etag is usable as a precondition with no extra read.
	rec = apiWriteBody(t, fx.s, http.MethodPut, contentURL(target), apiTestToken,
		[]byte("hello world"), map[string]string{"If-Match": entry.ETag})
	if rec.Code != http.StatusOK {
		t.Fatalf("overwrite with stat etag: status = %d (%s)", rec.Code, rec.Body)
	}
	updated := dataAs[agentapi.FileWriteResult](t, envelopeOf(t, rec))

	rec = apiGet(t, fx.s, apiPathFilesStat, pathQuery(target))
	entry = dataAs[agentapi.FileEntry](t, envelopeOf(t, rec))
	if entry.ETag != updated.ETag || entry.ETag == created.ETag {
		t.Fatalf("stat etag after write = %q, write etag = %q (old %q)",
			entry.ETag, updated.ETag, created.ETag)
	}

	// A file that predates the API has the same shape: hash of its content.
	plain := filepath.Join(fx.root, "data", "b.txt")
	rec = apiGet(t, fx.s, apiPathFilesStat, pathQuery(plain))
	entry = dataAs[agentapi.FileEntry](t, envelopeOf(t, rec))
	if want := `"file:` + fileSHA("b") + `"`; entry.ETag != want {
		t.Fatalf("pre-existing file etag = %q, want %q", entry.ETag, want)
	}
}

func TestFileWritePreconditions(t *testing.T) {
	fx := newFileFixture(t)
	target := filepath.Join(fx.root, "www", "precondition.txt")
	created := putNewFile(t, fx, target, "one")

	rec := apiWriteBody(t, fx.s, http.MethodPut, contentURL(target), apiTestToken,
		[]byte("x"), map[string]string{"If-None-Match": "*"})
	wantAPIError(t, rec, http.StatusConflict, "already_exists")

	rec = apiWriteBody(t, fx.s, http.MethodPut, contentURL(target), apiTestToken, []byte("x"), nil)
	wantAPIError(t, rec, http.StatusPreconditionRequired, "precondition_required")

	rec = apiWriteBody(t, fx.s, http.MethodPut, contentURL(target), apiTestToken,
		[]byte("x"), map[string]string{"If-Match": `"file:deadbeef"`})
	err := wantAPIError(t, rec, http.StatusConflict, "precondition_failed")
	if err.Details["current_etag"] != created.ETag {
		t.Fatalf("details = %+v, want current_etag %q", err.Details, created.ETag)
	}

	// If-Match on a path that does not exist can never be satisfied.
	missing := filepath.Join(fx.root, "www", "missing.txt")
	rec = apiWriteBody(t, fx.s, http.MethodPut, contentURL(missing), apiTestToken,
		[]byte("x"), map[string]string{"If-Match": `"file:deadbeef"`})
	wantAPIError(t, rec, http.StatusConflict, "precondition_failed")

	rec = apiWriteBody(t, fx.s, http.MethodPut, contentURL(target), apiTestToken,
		[]byte("x"), map[string]string{"If-Match": "*"})
	wantAPIError(t, rec, http.StatusUnprocessableEntity, "args_invalid")
}

func TestFileWriteBodyTooLarge(t *testing.T) {
	fx := newFileFixture(t)
	target := filepath.Join(fx.root, "www", "big.txt")
	body := bytes.Repeat([]byte("a"), maxFileWriteBytes+1)
	rec := apiWriteBody(t, fx.s, http.MethodPut, contentURL(target), apiTestToken,
		body, map[string]string{"If-None-Match": "*"})
	wantAPIError(t, rec, http.StatusRequestEntityTooLarge, "payload_too_large")
	if _, err := os.Lstat(target); !os.IsNotExist(err) {
		t.Fatalf("oversized write created %s", target)
	}
}

func TestFileWritePolicyDenied(t *testing.T) {
	fx := newFileFixture(t)
	for _, target := range []string{"/etc/saopanel-write-test", filepath.Join(fx.root, "www", ".ssh", "new")} {
		rec := apiWriteBody(t, fx.s, http.MethodPut, contentURL(target), apiTestToken,
			[]byte("x"), map[string]string{"If-None-Match": "*"})
		wantAPIError(t, rec, http.StatusForbidden, "path_denied")
	}
	rec := apiWriteJSON(t, fx.s, apiPathFilesDirectories, agentapi.FileMkdirRequest{Path: "/etc/saopanel-mkdir-test"})
	wantAPIError(t, rec, http.StatusForbidden, "path_denied")
}

func TestFileWriteAuthAndWiring(t *testing.T) {
	fx := newFileFixture(t)
	target := filepath.Join(fx.root, "www", "auth.txt")
	rec := apiWriteBody(t, fx.s, http.MethodPut, contentURL(target), "", []byte("x"), nil)
	wantAPIError(t, rec, http.StatusUnauthorized, "unauthenticated")

	plain, _ := newTestAPIServer(t, APIOptions{})
	rec = apiWriteBody(t, plain, http.MethodPut, contentURL(target), apiTestToken, []byte("x"), nil)
	wantAPIError(t, rec, http.StatusServiceUnavailable, "file_not_wired")
	rec = apiWriteJSON(t, plain, apiPathFilesDirectories, agentapi.FileMkdirRequest{Path: target})
	wantAPIError(t, rec, http.StatusServiceUnavailable, "file_not_wired")
	rec = apiDo(t, plain, http.MethodGet, apiPathFilesTrash, apiTestToken, "")
	wantAPIError(t, rec, http.StatusServiceUnavailable, "file_not_wired")
	if rec := apiDo(t, plain, http.MethodGet, apiPathHealth, apiTestToken, ""); rec.Code != http.StatusOK {
		t.Fatalf("health without root: status = %d", rec.Code)
	}
}

func TestFileMkdir(t *testing.T) {
	fx := newFileFixture(t)
	target := filepath.Join(fx.root, "www", "created")
	rec := apiWriteJSON(t, fx.s, apiPathFilesDirectories, agentapi.FileMkdirRequest{Path: target, Mode: "0750"})
	if rec.Code != http.StatusOK {
		t.Fatalf("mkdir: status = %d (%s)", rec.Code, rec.Body)
	}
	out := dataAs[agentapi.FileMkdirResult](t, envelopeOf(t, rec))
	if out.Path != target || out.SnapshotID == "" {
		t.Fatalf("mkdir result = %+v", out)
	}
	info, err := os.Stat(target)
	if err != nil || !info.IsDir() {
		t.Fatalf("stat %s: %v", target, err)
	}
	if info.Mode().Perm() != 0o750 {
		t.Fatalf("mode = %v, want 0750", info.Mode().Perm())
	}
	rec = apiWriteJSON(t, fx.s, apiPathFilesDirectories, agentapi.FileMkdirRequest{Path: target})
	wantAPIError(t, rec, http.StatusConflict, "path_exists")
	rec = apiWriteJSON(t, fx.s, apiPathFilesDirectories, agentapi.FileMkdirRequest{Path: target, Mode: "9"})
	wantAPIError(t, rec, http.StatusUnprocessableEntity, "args_invalid")

	sticky := filepath.Join(fx.root, "www", "sticky")
	rec = apiWriteJSON(t, fx.s, apiPathFilesDirectories, agentapi.FileMkdirRequest{Path: sticky, Mode: "1777"})
	if rec.Code != http.StatusOK {
		t.Fatalf("sticky mkdir: status = %d (%s)", rec.Code, rec.Body)
	}
	if info, err := os.Stat(sticky); err != nil || info.Mode()&os.ModeSticky == 0 {
		t.Fatalf("sticky bit not applied: %v, %v", info.Mode(), err)
	}
}

func TestFileRenameAndCopy(t *testing.T) {
	fx := newFileFixture(t)
	src := filepath.Join(fx.root, "www", "src.txt")
	dst := filepath.Join(fx.root, "www", "dst.txt")
	copied := filepath.Join(fx.root, "www", "copy.txt")
	putNewFile(t, fx, src, "payload")

	rec := apiWriteJSON(t, fx.s, apiPathFilesRename, agentapi.FilePathPair{Path: src, Dest: dst})
	if rec.Code != http.StatusOK {
		t.Fatalf("rename: status = %d (%s)", rec.Code, rec.Body)
	}
	renamed := dataAs[agentapi.FileRenameResult](t, envelopeOf(t, rec))
	if renamed.Path != src || renamed.Dest != dst || renamed.SnapshotID == "" {
		t.Fatalf("rename result = %+v", renamed)
	}
	if _, err := os.Lstat(src); !os.IsNotExist(err) {
		t.Fatalf("rename left the source behind: %v", err)
	}

	rec = apiWriteJSON(t, fx.s, apiPathFilesRename, agentapi.FilePathPair{Path: dst, Dest: filepath.Join(fx.root, "www", "index.html")})
	wantAPIError(t, rec, http.StatusConflict, "dest_exists")

	rec = apiWriteJSON(t, fx.s, apiPathFilesCopy, agentapi.FilePathPair{Path: dst, Dest: copied})
	if rec.Code != http.StatusOK {
		t.Fatalf("copy: status = %d (%s)", rec.Code, rec.Body)
	}
	out := dataAs[agentapi.FileCopyResult](t, envelopeOf(t, rec))
	if out.SHA256 != fileSHA("payload") || out.Bytes != 7 || out.SnapshotID == "" {
		t.Fatalf("copy result = %+v", out)
	}
	if body, _ := os.ReadFile(copied); string(body) != "payload" {
		t.Fatalf("copy content = %q", body)
	}
	rec = apiWriteJSON(t, fx.s, apiPathFilesCopy, agentapi.FilePathPair{Path: dst, Dest: copied})
	wantAPIError(t, rec, http.StatusConflict, "dest_exists")
}

func TestFileChmod(t *testing.T) {
	fx := newFileFixture(t)
	target := filepath.Join(fx.root, "www", "mode.txt")
	putNewFile(t, fx, target, "x")

	rec := apiWriteJSON(t, fx.s, apiPathFilesChmod, agentapi.FileChmodRequest{Path: target, Mode: "0600"})
	if rec.Code != http.StatusOK {
		t.Fatalf("chmod: status = %d (%s)", rec.Code, rec.Body)
	}
	out := dataAs[agentapi.FileChmodResult](t, envelopeOf(t, rec))
	if out.Mode != "0600" || out.SnapshotID == "" {
		t.Fatalf("chmod result = %+v", out)
	}
	info, err := os.Stat(target)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %v, err = %v", info.Mode().Perm(), err)
	}
	rec = apiWriteJSON(t, fx.s, apiPathFilesChmod, agentapi.FileChmodRequest{Path: target, Mode: "888"})
	wantAPIError(t, rec, http.StatusUnprocessableEntity, "args_invalid")
}

func TestFileOpsMissingPath(t *testing.T) {
	fx := newFileFixture(t)
	missing := filepath.Join(fx.root, "www", "no-such-file.txt")
	other := filepath.Join(fx.root, "www", "other.txt")

	rec := apiWriteJSON(t, fx.s, apiPathFilesChmod, agentapi.FileChmodRequest{Path: missing, Mode: "0644"})
	wantAPIError(t, rec, http.StatusNotFound, "path_not_found")
	rec = apiWriteJSON(t, fx.s, apiPathFilesRename, agentapi.FilePathPair{Path: missing, Dest: other})
	wantAPIError(t, rec, http.StatusNotFound, "path_not_found")
	rec = apiWriteJSON(t, fx.s, apiPathFilesCopy, agentapi.FilePathPair{Path: missing, Dest: other})
	wantAPIError(t, rec, http.StatusNotFound, "path_not_found")
}
