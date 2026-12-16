package agentcore

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// apiDownload sends one download request with the shared token and optional
// conditional/range headers. The endpoint's success body is raw bytes, so the
// helper does not go through apiGet (which assumes a GET and no headers).
func apiDownload(t *testing.T, s *APIServer, method, path string, hdr map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, apiPathFilesDownload+"?"+pathQuery(path).Encode(), nil)
	req.Header.Set("Authorization", "Bearer "+apiTestToken)
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	return rec
}

// TestFileDownloadServesBody pins the raw success shape: no envelope, the exact
// bytes, and the two headers that make a browser save the file under its name.
func TestFileDownloadServesBody(t *testing.T) {
	fx := newFileFixture(t)
	file := filepath.Join(fx.root, "www", "index.html")

	rec := apiDownload(t, fx.s, http.MethodGet, file, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (%s)", rec.Code, rec.Body)
	}
	if body := rec.Body.String(); body != "<h1>hi</h1>" {
		t.Fatalf("body = %q", body)
	}
	if got := rec.Header().Get("Content-Length"); got != strconv.Itoa(len("<h1>hi</h1>")) {
		t.Fatalf("Content-Length = %q", got)
	}
	disposition := rec.Header().Get("Content-Disposition")
	if !strings.HasPrefix(disposition, "attachment;") || !strings.Contains(disposition, "index.html") {
		t.Fatalf("Content-Disposition = %q", disposition)
	}
	if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Fatalf("X-Content-Type-Options = %q", got)
	}
	if rec.Header().Get("Last-Modified") == "" {
		t.Fatal("Last-Modified is empty")
	}
}

func TestFileDownloadHeadHasNoBody(t *testing.T) {
	fx := newFileFixture(t)
	file := filepath.Join(fx.root, "www", "index.html")

	rec := apiDownload(t, fx.s, http.MethodHead, file, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if rec.Body.Len() != 0 {
		t.Fatalf("HEAD wrote a body: %q", rec.Body.String())
	}
	if got := rec.Header().Get("Content-Length"); got != strconv.Itoa(len("<h1>hi</h1>")) {
		t.Fatalf("HEAD Content-Length = %q", got)
	}
	if got := rec.Header().Get("Content-Disposition"); !strings.Contains(got, "index.html") {
		t.Fatalf("HEAD Content-Disposition = %q", got)
	}
}

func TestFileDownloadRange(t *testing.T) {
	fx := newFileFixture(t)
	file := filepath.Join(fx.root, "www", "index.html")

	rec := apiDownload(t, fx.s, http.MethodGet, file, map[string]string{"Range": "bytes=1-3"})
	if rec.Code != http.StatusPartialContent {
		t.Fatalf("status = %d, want 206 (%s)", rec.Code, rec.Body)
	}
	if body := rec.Body.String(); body != "h1>" {
		t.Fatalf("range body = %q, want %q", body, "h1>")
	}
	if got := rec.Header().Get("Content-Range"); got != "bytes 1-3/11" {
		t.Fatalf("Content-Range = %q", got)
	}
	if got := rec.Header().Get("Content-Length"); got != "3" {
		t.Fatalf("range Content-Length = %q", got)
	}
}

func TestFileDownloadNotModified(t *testing.T) {
	fx := newFileFixture(t)
	file := filepath.Join(fx.root, "www", "index.html")

	first := apiDownload(t, fx.s, http.MethodGet, file, nil)
	lastModified := first.Header().Get("Last-Modified")
	if lastModified == "" {
		t.Fatal("first response has no Last-Modified")
	}
	rec := apiDownload(t, fx.s, http.MethodGet, file,
		map[string]string{"If-Modified-Since": lastModified})
	if rec.Code != http.StatusNotModified {
		t.Fatalf("status = %d, want 304 (%s)", rec.Code, rec.Body)
	}
	if rec.Body.Len() != 0 {
		t.Fatalf("304 wrote a body: %q", rec.Body.String())
	}
}

// TestFileDownloadFailures covers every pre-body failure: a directory is an
// argument error (it exists, the endpoint cannot stream it), a missing path is
// 404, and a path outside the allowlist is 403 — the same codes the JSON reads
// answer, in the same envelope.
func TestFileDownloadFailures(t *testing.T) {
	fx := newFileFixture(t)
	dir := filepath.Join(fx.root, "www", "site")
	cases := []struct {
		name   string
		path   string
		status int
		code   string
	}{
		{"directory", dir, http.StatusUnprocessableEntity, "args_invalid"},
		{"missing", filepath.Join(fx.root, "www", "nope.txt"), http.StatusNotFound, "path_not_found"},
		{"system", "/etc/passwd", http.StatusForbidden, "path_denied"},
		{"dotdot", fx.root + "/www/../data/app.db", http.StatusForbidden, "path_denied"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := apiDownload(t, fx.s, http.MethodGet, tc.path, nil)
			if rec.Code != tc.status {
				t.Fatalf("status = %d, want %d (%s)", rec.Code, tc.status, rec.Body)
			}
			if env := envelopeOf(t, rec); env.Error == nil || env.Error.Code != tc.code {
				t.Fatalf("envelope = %+v", env)
			}
		})
	}
}

// TestFileDownloadRejectsWriteMethods keeps the read-only surface honest: the
// path exists for GET and HEAD, so a write method is a 405, not a 404.
func TestFileDownloadRejectsWriteMethods(t *testing.T) {
	fx := newFileFixture(t)
	file := filepath.Join(fx.root, "www", "index.html")
	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodDelete, http.MethodPatch} {
		rec := apiDownload(t, fx.s, method, file, nil)
		if rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("%s: status = %d, want 405 (%s)", method, rec.Code, rec.Body)
		}
		env := envelopeOf(t, rec)
		if env.Error == nil || env.Error.Code != "method_not_allowed" {
			t.Fatalf("%s: envelope = %+v", method, env)
		}
	}
}

// TestFileDownloadFailClosed keeps the policy gate visible: without a data root
// the endpoint cannot decide about a path, so it must not answer one.
func TestFileDownloadFailClosed(t *testing.T) {
	s, _ := newTestAPIServer(t, APIOptions{})
	rec := apiDo(t, s, http.MethodGet, apiPathFilesDownload+"?path=%2Fetc%2Fpasswd", apiTestToken, "")
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503 (%s)", rec.Code, rec.Body)
	}
	env := envelopeOf(t, rec)
	if env.Error == nil || env.Error.Code != "file_not_wired" {
		t.Fatalf("envelope = %+v", env)
	}
}
