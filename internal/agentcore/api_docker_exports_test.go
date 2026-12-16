package agentcore

// P4a-8 route tests: the save action and the export download. The fake manager
// records the request and supplies the export path, so the handler's own checks
// (action shape, local-path stripping, regular-file-only downloads, name
// grammar) are what these cases pin.

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"saopanel/internal/dockerctl"
	"saopanel/pkg/protocol"
)

// p4aDockerExportManager is the fixture backend for the export pair. It answers Do
// like the other Docker fakes and resolves ExportPath separately, which is the
// optional interface the download handler asserts.
type p4aDockerExportManager struct {
	calls   []protocol.DockerManageRequest
	data    any
	err     error
	path    string
	pathErr error
	names   []string
	// delay makes Do as slow as a `docker save` of a large image.
	delay time.Duration
}

func (f *p4aDockerExportManager) Do(_ context.Context, req protocol.DockerManageRequest) (any, error) {
	f.calls = append(f.calls, req)
	if f.delay > 0 {
		time.Sleep(f.delay)
	}
	if f.err != nil {
		return nil, f.err
	}
	return f.data, nil
}

func (f *p4aDockerExportManager) ExportPath(name string) (string, error) {
	f.names = append(f.names, name)
	if f.pathErr != nil {
		return "", f.pathErr
	}
	return f.path, nil
}

func newP4aDockerExportServer(t *testing.T, mgr dockerManager) *APIServer {
	t.Helper()
	s, _ := newTestAPIServer(t, APIOptions{})
	s.docker = mgr
	return s
}

func p4aDockerExportGet(t *testing.T, s *APIServer, method, target string,
	hdr map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, target, nil)
	req.Header.Set("Authorization", "Bearer "+apiTestToken)
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	return rec
}

func p4aDockerExportName(t *testing.T) string {
	t.Helper()
	return "nginx_1.25-20261204T070000Z.tar"
}

func writeP4aDockerExport(t *testing.T, dir, name, content string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("mkdir exports: %v", err)
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write export: %v", err)
	}
	return path
}

func TestP4aDockerImageSave(t *testing.T) {
	mgr := &p4aDockerExportManager{data: protocol.DockerImageSaveResult{
		Reference: "nginx:1.25",
		Name:      p4aDockerExportName(t),
		Bytes:     4096,
		Path:      "/srv/saopanel/state/images/exports/" + p4aDockerExportName(t),
	}}
	s := newP4aDockerExportServer(t, mgr)
	body := jsonBytes(t, map[string]string{"reference": "nginx:1.25"})
	rec := apiWriteBody(t, s, http.MethodPost, apiPathImagesSave, apiTestToken, body,
		map[string]string{"Content-Type": "application/json"})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
	}
	if len(mgr.calls) != 1 {
		t.Fatalf("manager calls = %d, want 1", len(mgr.calls))
	}
	call := mgr.calls[0]
	if call.Action != protocol.DockerActionImageSave || call.Reference != "nginx:1.25" {
		t.Fatalf("request = %+v", call)
	}
	out := dataAs[protocol.DockerImageSaveResult](t, envelopeOf(t, rec))
	if out.Reference != "nginx:1.25" || out.Name != p4aDockerExportName(t) || out.Bytes != 4096 {
		t.Fatalf("payload = %+v", out)
	}
	// The manager's local path is implementation detail, not API surface.
	if out.Path != "" {
		t.Fatalf("save leaked local path %q", out.Path)
	}
	if strings.Contains(rec.Body.String(), `"path"`) {
		t.Fatalf("save body carries a path field: %s", rec.Body)
	}
	if got := rec.Header().Get("Content-Type"); !strings.Contains(got, "application/json") {
		t.Fatalf("Content-Type = %q", got)
	}
}

func TestP4aDockerImageSaveRejects(t *testing.T) {
	mgr := &p4aDockerExportManager{data: protocol.DockerImageSaveResult{
		Reference: "nginx:1.25", Name: p4aDockerExportName(t), Bytes: 1,
	}}
	s := newP4aDockerExportServer(t, mgr)

	// Auth runs before the route.
	if rec := apiDo(t, s, http.MethodPost, apiPathImagesSave, "", ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated status = %d, want 401", rec.Code)
	}
	// The path exists for POST only.
	if rec := apiDo(t, s, http.MethodGet, apiPathImagesSave, apiTestToken, ""); rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET status = %d, want 405", rec.Code)
	}
	// A malformed body and an invalid reference are both protocol errors, and
	// neither reaches the manager.
	body := jsonBytes(t, map[string]string{"reference": "nginx:1.25"})
	for _, tc := range []struct {
		name string
		body []byte
		code string
	}{
		{"malformed json", []byte("{"), protocol.CodeDockerRequestInvalid},
		{"invalid reference", []byte(`{"reference":"../evil"}`), protocol.CodeDockerImageInvalid},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mgr.calls = nil
			rec := apiWriteBody(t, s, http.MethodPost, apiPathImagesSave,
				apiTestToken, tc.body, nil)
			wantAPIError(t, rec, http.StatusUnprocessableEntity, tc.code)
			if len(mgr.calls) != 0 {
				t.Fatalf("manager calls = %d, want 0", len(mgr.calls))
			}
		})
	}
	if len(body) == 0 {
		t.Fatal("fixture body is empty")
	}

	// A manager failure keeps its docker_* mapping and never turns into 200.
	mgr.err = dockerctl.Coded(protocol.CodeDockerImageNotFound, "镜像不存在")
	rec := apiWriteBody(t, s, http.MethodPost, apiPathImagesSave, apiTestToken,
		jsonBytes(t, map[string]string{"reference": "missing:1"}), nil)
	wantAPIError(t, rec, http.StatusNotFound, protocol.CodeDockerImageNotFound)

	// A missing backend is a 503, not an approval or a panic.
	noManager := newP4aDockerExportServer(t, nil)
	if rec := apiWriteBody(t, noManager, http.MethodPost, apiPathImagesSave,
		apiTestToken, body, nil); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("no manager status = %d, want 503", rec.Code)
	}
}

func TestP4aDockerImageExportDownload(t *testing.T) {
	const content = "docker-save-tar-bytes"
	dir := t.TempDir()
	name := p4aDockerExportName(t)
	path := writeP4aDockerExport(t, dir, name, content)
	mgr := &p4aDockerExportManager{path: path}
	s := newP4aDockerExportServer(t, mgr)

	rec := p4aDockerExportGet(t, s, http.MethodGet,
		apiPathImagesExports+"/"+name+"/download", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
	}
	if rec.Body.String() != content {
		t.Fatalf("body = %q, want %q", rec.Body.String(), content)
	}
	if got := rec.Header().Get("Content-Type"); got != dockerImageExportContentType {
		t.Fatalf("Content-Type = %q", got)
	}
	if got := rec.Header().Get("Content-Length"); got != strconv.Itoa(len(content)) {
		t.Fatalf("Content-Length = %q", got)
	}
	if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Fatalf("X-Content-Type-Options = %q", got)
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control = %q", got)
	}
	if got := rec.Header().Get("Content-Disposition"); !strings.Contains(got, name) {
		t.Fatalf("Content-Disposition = %q", got)
	}
	if rec.Header().Get("Last-Modified") == "" {
		t.Fatal("Last-Modified is empty")
	}
	if len(mgr.names) != 1 || mgr.names[0] != name {
		t.Fatalf("ExportPath names = %v, want [%s]", mgr.names, name)
	}
}

func TestP4aDockerImageExportDownloadHeadAndRange(t *testing.T) {
	const content = "0123456789"
	path := writeP4aDockerExport(t, t.TempDir(), p4aDockerExportName(t), content)
	s := newP4aDockerExportServer(t, &p4aDockerExportManager{path: path})
	target := apiPathImagesExports + "/" + p4aDockerExportName(t) + "/download"

	rec := p4aDockerExportGet(t, s, http.MethodHead, target, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("HEAD status = %d", rec.Code)
	}
	if rec.Body.Len() != 0 {
		t.Fatalf("HEAD wrote a body: %q", rec.Body.String())
	}
	if got := rec.Header().Get("Content-Length"); got != strconv.Itoa(len(content)) {
		t.Fatalf("HEAD Content-Length = %q", got)
	}

	rec = p4aDockerExportGet(t, s, http.MethodGet, target, map[string]string{
		"Range": "bytes=2-5",
	})
	if rec.Code != http.StatusPartialContent {
		t.Fatalf("range status = %d, want 206 (%s)", rec.Code, rec.Body)
	}
	if rec.Body.String() != content[2:6] {
		t.Fatalf("range body = %q, want %q", rec.Body.String(), content[2:6])
	}
}

func TestP4aDockerImageExportDownloadFailures(t *testing.T) {
	name := p4aDockerExportName(t)
	target := apiPathImagesExports + "/" + name + "/download"

	cases := []struct {
		name    string
		path    string
		pathErr error
		status  int
		code    string
	}{
		{"missing", "", dockerctl.Coded(protocol.CodeDockerError, "文件不存在"),
			http.StatusNotFound, protocol.CodeDockerImageNotFound},
		{"bad name", "", dockerctl.Coded(protocol.CodeDockerRequestInvalid, "文件不在面板目录内"),
			http.StatusConflict, protocol.CodeDockerImageInvalid},
		{"not regular", t.TempDir(), nil, http.StatusConflict, protocol.CodeDockerImageInvalid},
		{"backend failure", "", errors.New("boom"),
			http.StatusBadGateway, protocol.CodeDockerError},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := newP4aDockerExportServer(t, &p4aDockerExportManager{path: tc.path, pathErr: tc.pathErr})
			rec := p4aDockerExportGet(t, s, http.MethodGet, target, nil)
			wantAPIError(t, rec, tc.status, tc.code)
		})
	}

	// A backend that only answers Do has no export directory: 503, not a
	// panic and not a 404 that would look like an expired artifact.
	s := newP4aDockerExportServer(t, &dockerObjectManager{})
	wantAPIError(t, p4aDockerExportGet(t, s, http.MethodGet, target, nil),
		http.StatusServiceUnavailable, protocol.CodeDockerUnavailable)
}

func TestP4aDockerImageExportDownloadRejects(t *testing.T) {
	mgr := &p4aDockerExportManager{}
	s := newP4aDockerExportServer(t, mgr)
	name := p4aDockerExportName(t)

	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodDelete, http.MethodPatch} {
		rec := p4aDockerExportGet(t, s, method,
			apiPathImagesExports+"/"+name+"/download", nil)
		if rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("%s status = %d, want 405", method, rec.Code)
		}
		if rec.Header().Get("Allow") != "GET, HEAD" {
			t.Fatalf("%s Allow = %q", method, rec.Header().Get("Allow"))
		}
	}
	// Auth covers the download too.
	req := httptest.NewRequest(http.MethodGet,
		apiPathImagesExports+"/"+name+"/download", nil)
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated status = %d, want 401", rec.Code)
	}
	if len(mgr.names) != 0 {
		t.Fatalf("ExportPath called before auth/method checks: %v", mgr.names)
	}
}

// TestP4aDockerImageExportNameShape proves a name that is not one segment never
// reaches the manager. "..", an encoded slash and a deeper action all name no
// artifact.
func TestP4aDockerImageExportNameShape(t *testing.T) {
	targets := []string{
		apiPathImagesExports + "/../download",
		apiPathImagesExports + "/%2e%2e/download",
		apiPathImagesExports + "/a%2Fb/download",
		apiPathImagesExports + "/a%5Cb/download",
		apiPathImagesExports + "//download",
		apiPathImagesExports + "/foo",
		apiPathImagesExports + "/foo/download/extra",
		apiPathImagesExports,
	}
	for _, target := range targets {
		t.Run(target, func(t *testing.T) {
			mgr := &p4aDockerExportManager{}
			s := newP4aDockerExportServer(t, mgr)
			rec := p4aDockerExportGet(t, s, http.MethodGet, target, nil)
			if rec.Code != http.StatusNotFound {
				t.Fatalf("status = %d, want 404 (%s)", rec.Code, rec.Body)
			}
			if len(mgr.names) != 0 {
				t.Fatalf("ExportPath received %v", mgr.names)
			}
		})
	}
}

// TestP4aDockerImageExportDownloadProduction exercises the HTTP route through
// the real *agentDocker adapter and imageManager, not a fake path.
func TestP4aDockerImageExportDownloadProduction(t *testing.T) {
	dir := t.TempDir()
	name := p4aDockerExportName(t)
	writeP4aDockerExport(t, dir, name, "real-tar")
	s := newP4aDockerExportServer(t, &agentDocker{
		images: &imageManager{exports: dir},
	})
	rec := p4aDockerExportGet(t, s, http.MethodGet,
		apiPathImagesExports+"/"+name+"/download", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
	}
	if rec.Body.String() != "real-tar" {
		t.Fatalf("body = %q", rec.Body.String())
	}
}

// TestP4aAgentDockerExportPath pins the production adapter: it turns the API's
// bare name into the manager's expected path and keeps traversal inside the
// export directory.
func TestP4aAgentDockerExportPath(t *testing.T) {
	var _ dockerImageExporter = (*agentDocker)(nil)
	dir := t.TempDir()
	name := p4aDockerExportName(t)
	path := writeP4aDockerExport(t, dir, name, "tar")
	a := &agentDocker{images: &imageManager{exports: dir}}

	got, err := a.ExportPath(name)
	if err != nil || got != path {
		t.Fatalf("ExportPath(%q) = %q, %v; want %q", name, got, err, path)
	}
	if _, err := a.ExportPath("../escape.tar"); dockerctl.CodeOf(err) != protocol.CodeDockerRequestInvalid {
		t.Fatalf("traversal error = %v, want docker_request_invalid", err)
	}
	if _, err := a.ExportPath("missing.tar"); dockerctl.CodeOf(err) != protocol.CodeDockerImageNotFound {
		t.Fatalf("missing error = %v, want docker_image_not_found", err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "directory.tar"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := a.ExportPath("directory.tar"); dockerctl.CodeOf(err) != protocol.CodeDockerImageInvalid {
		t.Fatalf("directory error = %v, want docker_image_invalid", err)
	}
	if _, err := (&agentDocker{}).ExportPath(name); dockerctl.CodeOf(err) != protocol.CodeDockerUnavailable {
		t.Fatalf("nil images error = %v, want docker_unavailable", err)
	}
}
