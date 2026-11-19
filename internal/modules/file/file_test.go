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

	req := httptest.NewRequest(http.MethodPost, "/upload?path="+path, bytes.NewReader(body))
	rec := httptest.NewRecorder()
	m.HTTP().ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("unapproved upload status = %d body=%s", rec.Code, rec.Body.String())
	}

	req = httptest.NewRequest(http.MethodPost, "/upload?path="+path+"&approval=n1", bytes.NewReader(body))
	rec = httptest.NewRecorder()
	m.HTTP().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("upload status = %d body=%s", rec.Code, rec.Body.String())
	}
	if info, err := os.Stat(path); err != nil || info.Size() != int64(len(body)) {
		t.Fatalf("uploaded size = %v err=%v", info, err)
	}

	dl := httptest.NewRequest(http.MethodGet, "/download?path="+path, nil)
	rec = httptest.NewRecorder()
	m.HTTP().ServeHTTP(rec, dl)
	if rec.Code != http.StatusOK || rec.Body.Len() != len(body) {
		t.Fatalf("download status=%d bytes=%d", rec.Code, rec.Body.Len())
	}
}

func TestUploadRefusesOutsidePaths(t *testing.T) {
	m, _ := fixture(t)
	req := httptest.NewRequest(http.MethodPost, "/upload?path=/etc/passwd&approval=n1", strings.NewReader("x"))
	rec := httptest.NewRecorder()
	m.HTTP().ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", rec.Code)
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
