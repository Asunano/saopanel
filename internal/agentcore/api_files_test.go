package agentcore

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"saopanel/internal/core/policy"
	"saopanel/pkg/agentapi"
)

// newRootedAPIServer is newTestAPIServer plus the data root the file/log
// endpoints derive their policy and source directories from.
func newRootedAPIServer(t *testing.T, root string) *APIServer {
	t.Helper()
	clock := &apiTestClock{at: apiTestNow}
	a := &Agent{opts: Options{Version: "0.2.0", Root: root}, id: "n_test", name: "test-host"}
	s, err := NewAPIServer(a, APIOptions{
		TokenFile: writeTokenFile(t, apiTestToken, 0o600),
		Now:       clock.Now,
		Logger:    discardLogger(),
		// The file fixtures exercise paths and the pipeline. Approval tokens
		// have their own fixture in api_approval_test.go.
		DisableApproval: true,
	})
	if err != nil {
		t.Fatalf("NewAPIServer: %v", err)
	}
	return s
}

func writeFixture(t *testing.T, path, body string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(path, []byte(body), mode); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
	// The process umask must not decide what the test asserts.
	if err := os.Chmod(path, mode); err != nil {
		t.Fatalf("chmod %s: %v", path, err)
	}
}

// newFileFixture builds a temp data root with the three rings the tests use.
// TempDir is EvalSymlinks'd because policy resolves parents before matching.
type fileFixture struct {
	root string
	s    *APIServer
}

func newFileFixture(t *testing.T) *fileFixture {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatalf("eval tempdir: %v", err)
	}
	writeFixture(t, filepath.Join(root, "www", "index.html"), "<h1>hi</h1>", 0o644)
	writeFixture(t, filepath.Join(root, "www", "site", "app.js"), "console.log(1)", 0o644)
	writeFixture(t, filepath.Join(root, "www", ".secret"), "hidden", 0o600)
	writeFixture(t, filepath.Join(root, "www", ".ssh", "id"), "key", 0o600)
	writeFixture(t, filepath.Join(root, "data", "app.db"), "db", 0o600)
	writeFixture(t, filepath.Join(root, "data", "b.txt"), "b", 0o644)
	writeFixture(t, filepath.Join(root, "data", "c.txt"), "c", 0o644)
	writeFixture(t, filepath.Join(root, "log", "sites", "site.log"), "one\ntwo\nthree\n", 0o644)
	writeFixture(t, filepath.Join(root, "log", "apps", "app.log"), "app one\napp two\n", 0o644)
	return &fileFixture{root: root, s: newRootedAPIServer(t, root)}
}

func apiGet(t *testing.T, s *APIServer, path string, q url.Values) *httptest.ResponseRecorder {
	t.Helper()
	if len(q) > 0 {
		path += "?" + q.Encode()
	}
	return apiDo(t, s, http.MethodGet, path, apiTestToken, "")
}

func pathQuery(path string) url.Values { return url.Values{"path": {path}} }

func TestFileRootsExcludeSystem(t *testing.T) {
	fx := newFileFixture(t)
	rec := apiGet(t, fx.s, apiPathFilesRoots, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (%s)", rec.Code, rec.Body)
	}
	roots := dataAs[agentapi.FileRoots](t, envelopeOf(t, rec))
	byPath := make(map[string]agentapi.FileRoot)
	for _, r := range roots.Roots {
		byPath[r.Path] = r
		if r.Write {
			t.Fatalf("P2a root %q advertises write=true", r.Path)
		}
		if r.Zone != string(policy.ZoneManaged) && r.Zone != string(policy.ZoneWorkspace) {
			t.Fatalf("root %q has non-browsable zone %q", r.Path, r.Zone)
		}
	}
	for _, want := range []string{filepath.Join(fx.root, "www"), filepath.Join(fx.root, "data")} {
		r, ok := byPath[want]
		if !ok || r.Zone != string(policy.ZoneManaged) {
			t.Fatalf("managed root %q missing or wrong zone: %+v", want, r)
		}
	}
	if _, ok := byPath["/etc"]; ok {
		t.Fatal("system ring leaked into the root list")
	}
}

func TestFileListHidesDotEntriesAndSorts(t *testing.T) {
	fx := newFileFixture(t)
	rec := apiGet(t, fx.s, apiPathFiles, pathQuery(filepath.Join(fx.root, "www")))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (%s)", rec.Code, rec.Body)
	}
	list := dataAs[agentapi.FileList](t, envelopeOf(t, rec))
	if list.Path != filepath.Join(fx.root, "www") {
		t.Fatalf("path = %q", list.Path)
	}
	var names []string
	for _, e := range list.Items {
		names = append(names, e.Name)
		if strings.HasPrefix(e.Name, ".") {
			t.Fatalf("dot entry %q was listed", e.Name)
		}
		if !strings.HasPrefix(e.Path, filepath.Join(fx.root, "www")+string(filepath.Separator)) {
			t.Fatalf("entry path %q is outside the listing root", e.Path)
		}
		if e.ETag != "" {
			t.Fatalf("listing entry %q carries etag %q; a list must not hash", e.Name, e.ETag)
		}
	}
	if !sort.StringsAreSorted(names) {
		t.Fatalf("names are not sorted: %v", names)
	}
	if len(names) != 2 || names[0] != "index.html" || names[1] != "site" {
		t.Fatalf("names = %v, want [index.html site]", names)
	}
	if list.HiddenCount != 2 {
		t.Fatalf("hidden_count = %d, want 2", list.HiddenCount)
	}
}

func TestFileListLimitAndNonDirectory(t *testing.T) {
	fx := newFileFixture(t)
	q := pathQuery(filepath.Join(fx.root, "data"))
	q.Set("limit", "2")
	rec := apiGet(t, fx.s, apiPathFiles, q)
	list := dataAs[agentapi.FileList](t, envelopeOf(t, rec))
	if len(list.Items) != 2 || !list.HasMore || list.Limit != 2 {
		t.Fatalf("limit=2 -> %d items, more=%v limit=%d", len(list.Items), list.HasMore, list.Limit)
	}

	q = pathQuery(filepath.Join(fx.root, "www", "index.html"))
	rec = apiGet(t, fx.s, apiPathFiles, q)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("list a file: status = %d, want 422", rec.Code)
	}
}

func TestFileStatAndContent(t *testing.T) {
	fx := newFileFixture(t)
	file := filepath.Join(fx.root, "www", "index.html")

	rec := apiGet(t, fx.s, apiPathFilesStat, pathQuery(file))
	if rec.Code != http.StatusOK {
		t.Fatalf("stat status = %d (%s)", rec.Code, rec.Body)
	}
	entry := dataAs[agentapi.FileEntry](t, envelopeOf(t, rec))
	if entry.Dir || entry.Size != int64(len("<h1>hi</h1>")) || entry.Perm != "0644" || entry.ModTime.IsZero() {
		t.Fatalf("stat = %+v", entry)
	}
	if want := `"file:` + fileSHA("<h1>hi</h1>") + `"`; entry.ETag != want {
		t.Fatalf("stat etag = %q, want %q", entry.ETag, want)
	}

	rec = apiGet(t, fx.s, apiPathFilesContent, pathQuery(file))
	if rec.Code != http.StatusOK {
		t.Fatalf("content status = %d (%s)", rec.Code, rec.Body)
	}
	if got := rec.Header().Get("Content-Type"); got != "application/octet-stream" {
		t.Fatalf("Content-Type = %q", got)
	}
	if rec.Body.String() != "<h1>hi</h1>" {
		t.Fatalf("body = %q", rec.Body.String())
	}

	dir := filepath.Join(fx.root, "www", "site")
	rec = apiGet(t, fx.s, apiPathFilesStat, pathQuery(dir))
	entry = dataAs[agentapi.FileEntry](t, envelopeOf(t, rec))
	if !entry.Dir {
		t.Fatalf("stat dir = %+v", entry)
	}
	if entry.ETag != "" {
		t.Fatalf("directory stat carries etag %q", entry.ETag)
	}
	rec = apiGet(t, fx.s, apiPathFilesContent, pathQuery(dir))
	if rec.Code != http.StatusUnprocessableEntity || envelopeOf(t, rec).Error.Code != "args_invalid" {
		t.Fatalf("content dir: status = %d body=%s", rec.Code, rec.Body)
	}
}

func TestFileContentLimit(t *testing.T) {
	fx := newFileFixture(t)
	maxFile := filepath.Join(fx.root, "www", "max.bin")
	overFile := filepath.Join(fx.root, "www", "over.bin")
	writeFixture(t, maxFile, string(bytes.Repeat([]byte("x"), fileContentMaxBytes)), 0o644)
	writeFixture(t, overFile, string(bytes.Repeat([]byte("x"), fileContentMaxBytes+1)), 0o644)

	if rec := apiGet(t, fx.s, apiPathFilesContent, pathQuery(maxFile)); rec.Code != http.StatusOK {
		t.Fatalf("4 MiB file: status = %d (%s)", rec.Code, rec.Body)
	}
	// A file past the read bound is still stat-able: metadata is cheap, the
	// content hash is not, so the etag is simply absent.
	rec := apiGet(t, fx.s, apiPathFilesStat, pathQuery(overFile))
	if rec.Code != http.StatusOK {
		t.Fatalf("over-limit stat: status = %d (%s)", rec.Code, rec.Body)
	}
	if entry := dataAs[agentapi.FileEntry](t, envelopeOf(t, rec)); entry.ETag != "" {
		t.Fatalf("over-limit stat etag = %q, want empty", entry.ETag)
	}
	rec = apiGet(t, fx.s, apiPathFilesContent, pathQuery(overFile))
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("4 MiB+1: status = %d, want 413", rec.Code)
	}
	if env := envelopeOf(t, rec); env.Error == nil || env.Error.Code != "payload_too_large" {
		t.Fatalf("envelope = %+v", env)
	}
}

func TestFilePathRejectsBadInput(t *testing.T) {
	fx := newFileFixture(t)
	cases := []struct {
		name   string
		path   string
		status int
		code   string
	}{
		{"missing", "", http.StatusUnprocessableEntity, "args_invalid"},
		{"relative", "www/index.html", http.StatusUnprocessableEntity, "args_invalid"},
		{"nul", filepath.Join(fx.root, "www", "a") + "\x00b", http.StatusUnprocessableEntity, "args_invalid"},
		{"dotdot", fx.root + "/www/../data/app.db", http.StatusForbidden, "path_denied"},
		{"system", "/etc/passwd", http.StatusForbidden, "path_denied"},
		{"outside", filepath.Join(fx.root, "..", "outside"), http.StatusForbidden, "path_denied"},
		{"gone", filepath.Join(fx.root, "www", "nope.txt"), http.StatusNotFound, "path_not_found"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := apiGet(t, fx.s, apiPathFilesStat, pathQuery(tc.path))
			if rec.Code != tc.status {
				t.Fatalf("status = %d, want %d (%s)", rec.Code, tc.status, rec.Body)
			}
			if env := envelopeOf(t, rec); env.Error == nil || env.Error.Code != tc.code {
				t.Fatalf("envelope = %+v", env)
			}
		})
	}
}

func TestFileAPIProtectsPanelCredentials(t *testing.T) {
	fx := newFileFixture(t)
	for _, rel := range []string{"state/saopanel.db", "state/node.token"} {
		path := filepath.Join(fx.root, rel)
		writeFixture(t, path, "secret", 0o600)
		for _, endpoint := range []string{apiPathFilesStat, apiPathFilesContent} {
			rec := apiGet(t, fx.s, endpoint, pathQuery(path))
			if rec.Code != http.StatusForbidden || envelopeOf(t, rec).Error.Code != "path_denied" {
				t.Fatalf("%s %s: status = %d body=%s", endpoint, rel, rec.Code, rec.Body)
			}
			if strings.Contains(rec.Body.String(), "secret") {
				t.Fatalf("%s %s leaked file content", endpoint, rel)
			}
		}
	}
}

func TestFileAPIFailClosedWithoutRoot(t *testing.T) {
	s, _ := newTestAPIServer(t, APIOptions{})
	rec := apiDo(t, s, http.MethodGet, apiPathFilesRoots, apiTestToken, "")
	if rec.Code != http.StatusServiceUnavailable || envelopeOf(t, rec).Error.Code != "file_not_wired" {
		t.Fatalf("roots without root: status = %d body=%s", rec.Code, rec.Body)
	}
	rec = apiDo(t, s, http.MethodGet, apiPathFiles+"?path=%2Fetc", apiTestToken, "")
	if rec.Code != http.StatusServiceUnavailable || envelopeOf(t, rec).Error.Code != "file_not_wired" {
		t.Fatalf("list without root: status = %d body=%s", rec.Code, rec.Body)
	}
}

func TestFileAPIAuthAndMethod(t *testing.T) {
	fx := newFileFixture(t)
	rec := apiDo(t, fx.s, http.MethodGet, apiPathFiles, "", "")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated status = %d, want 401", rec.Code)
	}
	// content is GET/HEAD/PUT only: other methods are a 405, while a PUT
	// without a path is an argument error on the write endpoint.
	for _, method := range []string{http.MethodPost, http.MethodPatch} {
		rec := apiDo(t, fx.s, method, apiPathFilesContent, apiTestToken, "")
		if rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("%s: status = %d, want 405", method, rec.Code)
		}
		if env := envelopeOf(t, rec); env.Error == nil || env.Error.Code != "method_not_allowed" {
			t.Fatalf("%s: envelope = %+v", method, env)
		}
	}
	rec = apiDo(t, fx.s, http.MethodPut, apiPathFilesContent, apiTestToken, "")
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("PUT without path: status = %d, want 422 (%s)", rec.Code, rec.Body)
	}
	rec = apiDo(t, fx.s, http.MethodPost, apiPathFiles, apiTestToken, "")
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST /v1/files: status = %d, want 405 (%s)", rec.Code, rec.Body)
	}
}
