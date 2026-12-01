package file

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"saopanel/internal/core/approval"
	"saopanel/internal/core/policy"
	"saopanel/internal/core/safety/pipeline"
	"saopanel/internal/core/safety/snapshot"
	"saopanel/pkg/tool"
)

type allow struct{ err error }

func (a allow) Consume(_ context.Context, nonce, _, _ string) (approval.Approval, error) {
	if a.err != nil {
		return approval.Approval{}, a.err
	}
	if nonce == "" {
		return approval.Approval{}, &approval.Error{ErrCode: approval.CodeRequired, Msg: "write tools need an approval nonce"}
	}
	return approval.Approval{ID: "a-test"}, nil
}

func fixture(t *testing.T) (*Module, string) {
	t.Helper()
	dir := t.TempDir()
	pol := policy.New(policy.Options{
		DataDir: dir,
		Extra:   []policy.Grant{{Path: dir, Mode: "rw", Zone: "managed"}},
	})
	snaps := snapshot.New(filepath.Join(dir, "snapshots"), snapshot.Options{})
	pipe, err := pipeline.New(pipeline.Options{Policy: pol, Snapshots: snaps,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		t.Fatal(err)
	}
	m := New(Deps{Policy: pol, Pipeline: pipe, Approvals: allow{}, DataDir: dir,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	return m, dir
}

func toolByName(t *testing.T, m *Module, name string) tool.Tool {
	t.Helper()
	for _, tl := range m.Tools() {
		if tl.Name == name {
			return tl
		}
	}
	t.Fatalf("tool %s not registered", name)
	return tool.Tool{}
}

func TestReadTools(t *testing.T) {
	m, dir := fixture(t)
	path := filepath.Join(dir, "hello.txt")
	if _, err := toolByName(t, m, "file.write").Call(context.Background(), mustRaw(t, map[string]string{
		"path": path, "content": "hello world",
	})); err != nil {
		t.Fatal(err)
	}
	out, err := toolByName(t, m, "file.read").Call(context.Background(), mustRaw(t, map[string]string{"path": path}))
	if err != nil {
		t.Fatal(err)
	}
	if got := out.(map[string]any)["content"]; got != "hello world" {
		t.Fatalf("content = %q", got)
	}
	out, err = toolByName(t, m, "file.list").Call(context.Background(), mustRaw(t, map[string]string{"path": dir}))
	if err != nil {
		t.Fatal(err)
	}
	entries := out.(map[string]any)["entries"].([]entry)
	found := false
	for _, e := range entries {
		if e.Name == "hello.txt" {
			found = true
		}
	}
	if !found {
		t.Fatal("list did not include the new file")
	}
	out, err = toolByName(t, m, "file.search").Call(context.Background(), mustRaw(t, map[string]string{"root": dir, "query": "hello"}))
	if err != nil {
		t.Fatal(err)
	}
	if hits := out.(map[string]any)["hits"].([]entry); len(hits) != 1 {
		t.Fatalf("hits = %d, want 1", len(hits))
	}
}

func TestWriteToolGoesThroughPipeline(t *testing.T) {
	m, dir := fixture(t)
	path := filepath.Join(dir, "out.bin")
	out, err := toolByName(t, m, "file.write").Call(context.Background(), mustRaw(t, map[string]string{
		"path": path, "content": "payload",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if out.(map[string]any)["snapshot_id"] == "" {
		t.Fatal("result carries no snapshot id")
	}
	if raw, _ := os.ReadFile(path); string(raw) != "payload" {
		t.Fatalf("file = %q", raw)
	}
}

func TestUploadStreamsAndChecksApproval(t *testing.T) {
	m, dir := fixture(t)
	path := filepath.Join(dir, "upload.bin")
	body := bytes.Repeat([]byte("x"), 1<<20)

	req := asRole(httptest.NewRequest(http.MethodPost, "/upload?path="+path, bytes.NewReader(body)), "admin")
	rec := httptest.NewRecorder()
	m.HTTP().ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("unapproved upload status = %d body=%s", rec.Code, rec.Body.String())
	}

	req = asRole(httptest.NewRequest(http.MethodPost, "/upload?path="+path+"&approval=n1", bytes.NewReader(body)), "admin")
	rec = httptest.NewRecorder()
	m.HTTP().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("upload status = %d body=%s", rec.Code, rec.Body.String())
	}
	if info, err := os.Stat(path); err != nil || info.Size() != int64(len(body)) {
		t.Fatalf("uploaded size = %v err=%v", info, err)
	}

	dl := asRole(httptest.NewRequest(http.MethodGet, "/download?path="+path, nil), "admin")
	rec = httptest.NewRecorder()
	m.HTTP().ServeHTTP(rec, dl)
	if rec.Code != http.StatusOK || rec.Body.Len() != len(body) {
		t.Fatalf("download status=%d bytes=%d", rec.Code, rec.Body.Len())
	}
	if got := rec.Header().Get("Content-Disposition"); !strings.HasPrefix(got, "attachment;") {
		t.Fatalf("download Content-Disposition = %q, want attachment", got)
	}
}

func TestUploadRefusesOutsidePaths(t *testing.T) {
	m, _ := fixture(t)
	req := asRole(
		httptest.NewRequest(http.MethodPost, "/upload?path=/etc/passwd&approval=n1", strings.NewReader("x")),
		"admin",
	)
	rec := httptest.NewRecorder()
	m.HTTP().ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", rec.Code)
	}
}

// TestStreamingEndpointsRequireAdmin pins the role gate the page has always
// assumed. A session alone is not enough to guess a path and stream it.
func TestStreamingEndpointsRequireAdmin(t *testing.T) {
	m, dir := fixture(t)
	path := filepath.Join(dir, "private.txt")
	if err := os.WriteFile(path, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		req  *http.Request
	}{
		{"download", httptest.NewRequest(http.MethodGet, "/download?path="+path, nil)},
		{"upload", httptest.NewRequest(http.MethodPost, "/upload?path="+path+"&approval=n1", strings.NewReader("x"))},
	} {
		req := asRole(tc.req, "viewer")
		rec := httptest.NewRecorder()
		m.HTTP().ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("%s as viewer status = %d, want 403 body=%s", tc.name, rec.Code, rec.Body.String())
		}
		var body struct {
			Error struct {
				Code string `json:"code"`
			} `json:"error"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("%s body is not JSON: %v (%s)", tc.name, err, rec.Body.String())
		}
		if body.Error.Code != "file_admin_required" {
			t.Fatalf("%s code = %q, want file_admin_required", tc.name, body.Error.Code)
		}
	}
}

// rootsRequest builds the admin-gated request the way the router does: the
// role travels in the context, never in a header the client could forge.
func rootsRequest(role string) *http.Request {
	return asRole(httptest.NewRequest(http.MethodGet, "/roots", nil), role)
}

func asRole(req *http.Request, role string) *http.Request {
	return req.WithContext(approval.WithRole(req.Context(), role))
}

func decodeRoots(t *testing.T, rec *httptest.ResponseRecorder) []fileRoot {
	t.Helper()
	var body struct {
		Roots []fileRoot `json:"roots"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("roots body is not JSON: %v (%s)", err, rec.Body.String())
	}
	return body.Roots
}

func TestRootsListsPolicyRootsForAdmin(t *testing.T) {
	m, dir := fixture(t)
	rec := httptest.NewRecorder()
	m.HTTP().ServeHTTP(rec, rootsRequest("admin"))
	if rec.Code != http.StatusOK {
		t.Fatalf("roots status = %d body=%s", rec.Code, rec.Body.String())
	}
	roots := decodeRoots(t, rec)
	if len(roots) == 0 {
		t.Fatal("roots is empty")
	}
	var granted *fileRoot
	for i := range roots {
		r := roots[i]
		if i > 0 && roots[i-1].Path > r.Path {
			t.Fatalf("roots are not sorted by path: %q before %q", roots[i-1].Path, r.Path)
		}
		if r.Zone != "managed" && r.Zone != "workspace" {
			t.Fatalf("root %q has zone %q", r.Path, r.Zone)
		}
		if r.Path == dir {
			granted = &roots[i]
		}
	}
	if granted == nil {
		t.Fatalf("roots do not include the rw grant %s: %+v", dir, roots)
	}
	if !granted.Write {
		t.Fatalf("rw grant %s reports write=false: %+v", dir, *granted)
	}
	// A read-only grant is listed but must not advertise write.
	ro := policy.New(policy.Options{DataDir: dir, Extra: []policy.Grant{
		{Path: filepath.Join(dir, "ro"), Mode: "ro", Zone: "workspace"},
	}})
	m2 := New(Deps{Policy: ro, Pipeline: m.deps.Pipeline, Approvals: allow{}, DataDir: dir})
	rec = httptest.NewRecorder()
	m2.HTTP().ServeHTTP(rec, rootsRequest("admin"))
	if rec.Code != http.StatusOK {
		t.Fatalf("roots status = %d body=%s", rec.Code, rec.Body.String())
	}
	found := false
	for _, r := range decodeRoots(t, rec) {
		if r.Path == filepath.Join(dir, "ro") {
			found = true
			if r.Write || r.Zone != "workspace" {
				t.Fatalf("ro grant reports write=%v zone=%s", r.Write, r.Zone)
			}
		}
	}
	if !found {
		t.Fatalf("roots do not include the ro grant under %s", dir)
	}
}

func TestRootsRequiresAdmin(t *testing.T) {
	m, _ := fixture(t)
	rec := httptest.NewRecorder()
	m.HTTP().ServeHTTP(rec, rootsRequest("operator"))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", rec.Code)
	}
	var body struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Error.Code != "file_admin_required" {
		t.Fatalf("code = %q, want file_admin_required", body.Error.Code)
	}
}

func TestRootsWithoutPolicyIs503(t *testing.T) {
	m := New(Deps{})
	rec := httptest.NewRecorder()
	m.HTTP().ServeHTTP(rec, rootsRequest("admin"))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", rec.Code)
	}
}

func mustRaw(t *testing.T, v any) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}
