package appstore

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"saopanel/internal/appstore/index"
	"saopanel/internal/appstore/state"
	"saopanel/internal/core/approval"
	"saopanel/internal/jobs"
	"saopanel/internal/paths"
)

type remoteIndexServer struct {
	server    *httptest.Server
	publicKey string
	mu        sync.Mutex
	index     []byte
	signature []byte
	files     map[string][]byte
	requests  int
}

func newRemoteIndex(t *testing.T, version string) *remoteIndexServer {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	_ = pub
	f := &remoteIndexServer{files: map[string][]byte{}}
	f.publish(t, priv, version)
	f.server = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.server.Close)
	return f
}

func (f *remoteIndexServer) publish(t *testing.T, priv ed25519.PrivateKey, version string) {
	t.Helper()
	body := remoteManifest("nginx", version)
	sum := sha256.Sum256(body)
	idx := index.Index{
		Version: index.Version, GeneratedAt: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC),
		Apps: []index.App{{
			ID: "nginx", Manifest: "nginx.yaml", SHA256: hex.EncodeToString(sum[:]),
		}},
	}
	raw, err := json.Marshal(idx)
	if err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	f.index = raw
	f.signature = []byte(base64.StdEncoding.EncodeToString(ed25519.Sign(priv, raw)))
	f.files["nginx.yaml"] = body
	f.mu.Unlock()
	f.publicKey = base64.StdEncoding.EncodeToString(priv.Public().(ed25519.PublicKey))
}

func (f *remoteIndexServer) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.requests++
	switch r.URL.Path {
	case "/index.json":
		_, _ = w.Write(f.index)
	case "/index.json.sig":
		_, _ = w.Write(f.signature)
	case "/nginx.yaml":
		_, _ = w.Write(f.files["nginx.yaml"])
	default:
		http.NotFound(w, r)
	}
}

func remoteManifest(id, version string) []byte {
	return []byte(fmt.Sprintf(`id: %s
name: Nginx
version: %s
build: sao-r1
runtime:
  kind: systemd
  executable: sbin/nginx
install:
  type: tarball
  url: https://example.invalid/%s-%s-sao-r1-linux-amd64.tar.gz
  sha256: "a11c5eeee2e257f4478f0e649f84b0040787d277d2d3e5233952aa6b6dcb80ad"
  size: 1
capabilities: [web-server]
services:
  - unit: saopanel-nginx
    ports: [80]
uninstall:
  remove: ["{prefix}"]
`, id, version, id, version))
}

func remoteModule(t *testing.T, src *remoteIndexServer, st *memoryState, q *fakeQueue) *Module {
	t.Helper()
	t.Setenv(index.EnvURL, src.server.URL+"/index.json")
	t.Setenv(index.EnvPublicKey, src.publicKey)
	return New(Deps{
		State: st, Jobs: q, CacheDir: t.TempDir(),
		AppsRoot: t.TempDir(), UnitDir: t.TempDir(),
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
}

func adminRequest(method, path, body string) *http.Request {
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, reader)
	ctx := approval.WithRole(context.Background(), "admin")
	return req.WithContext(ctx)
}

func decodeErrorCode(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	var body struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode error: %v (%s)", err, rec.Body.String())
	}
	return body.Error.Code
}

func TestRemoteIndexRefreshIsAdminOnlyAndHotSwapsManifests(t *testing.T) {
	src := newRemoteIndex(t, "1.0.0")
	st := newMemoryState()
	m := remoteModule(t, src, st, &fakeQueue{})

	rec := httptest.NewRecorder()
	m.HTTP().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/index", nil))
	if rec.Code != http.StatusForbidden || decodeErrorCode(t, rec) != codeAppstoreAdmin {
		t.Fatalf("non-admin status = %d %s", rec.Code, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	m.HTTP().ServeHTTP(rec, adminRequest(http.MethodGet, "/index", ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("index status = %d %s", rec.Code, rec.Body.String())
	}
	var stBefore index.Status
	if err := json.Unmarshal(rec.Body.Bytes(), &stBefore); err != nil {
		t.Fatal(err)
	}
	if !stBefore.Configured || stBefore.Mode != "local" {
		t.Fatalf("before refresh = %+v", stBefore)
	}

	rec = httptest.NewRecorder()
	m.HTTP().ServeHTTP(rec, adminRequest(http.MethodPost, "/refresh", ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("refresh = %d %s", rec.Code, rec.Body.String())
	}
	var refreshed struct {
		index.Status
		Apps []View `json:"apps"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &refreshed); err != nil {
		t.Fatal(err)
	}
	if refreshed.Mode != "signed" || refreshed.ManifestCount != 1 {
		t.Fatalf("refreshed = %+v", refreshed)
	}
	if len(refreshed.Apps) != 1 || refreshed.Apps[0].Version != "1.0.0" {
		t.Fatalf("apps = %+v", refreshed.Apps)
	}
}

func TestFailedRefreshKeepsPreviousSignedCache(t *testing.T) {
	src := newRemoteIndex(t, "1.0.0")
	st := newMemoryState()
	m := remoteModule(t, src, st, &fakeQueue{})
	if _, err := m.refreshIndex(context.Background()); err != nil {
		t.Fatal(err)
	}
	oldDir := m.manifestDir()

	src.mu.Lock()
	src.signature = []byte("AAAA")
	src.mu.Unlock()
	rec := httptest.NewRecorder()
	m.HTTP().ServeHTTP(rec, adminRequest(http.MethodPost, "/refresh", ""))
	if rec.Code != http.StatusUnprocessableEntity ||
		decodeErrorCode(t, rec) != index.CodeSignatureInvalid {
		t.Fatalf("refresh = %d %s", rec.Code, rec.Body.String())
	}
	if got := m.manifestDir(); got != oldDir {
		t.Fatalf("active dir = %q, want %q", got, oldDir)
	}
	apps, err := m.List(context.Background())
	if err != nil || len(apps) != 1 || apps[0].Version != "1.0.0" {
		t.Fatalf("old cache list = %+v, err=%v", apps, err)
	}
}

func TestUpgradeSubmitsInstallJobAndRejectsAdminAndVersionErrors(t *testing.T) {
	src := newRemoteIndex(t, "1.0.1")
	st := newMemoryState()
	st.rec["nginx"] = state.Record{
		ID: "nginx", Version: "1.0.0", Build: "sao-r1", State: state.Running,
		Capabilities: []string{"web-server"},
	}
	q := &fakeQueue{
		created: true,
		job:     jobs.Job{ID: "jupgrade", Kind: jobs.KindAppInstall, Target: "nginx"},
	}
	m := remoteModule(t, src, st, q)
	if _, err := m.refreshIndex(context.Background()); err != nil {
		t.Fatal(err)
	}

	rec := httptest.NewRecorder()
	m.HTTP().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/upgrade",
		strings.NewReader(`{"id":"nginx"}`)))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("non-admin = %d %s", rec.Code, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	m.HTTP().ServeHTTP(rec, adminRequest(http.MethodPost, "/upgrade", `{"id":"nginx"}`))
	if rec.Code != http.StatusOK {
		t.Fatalf("upgrade = %d %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Job jobs.Job `json:"job"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Job.ID != "jupgrade" || q.lastSpec.Kind != jobs.KindAppInstall {
		t.Fatalf("job = %+v spec = %+v", body.Job, q.lastSpec)
	}
	if q.lastSpec.ManifestDir != m.manifestDir() {
		t.Fatalf("job manifest dir = %q, want %q", q.lastSpec.ManifestDir, m.manifestDir())
	}
	if got := st.rec["nginx"].State; got != state.Installing {
		t.Fatalf("state = %q, want installing", got)
	}
	if got := st.rec["nginx"].Version; got != "1.0.0" {
		t.Fatalf("state version changed before the job: %q", got)
	}

	st.rec["nginx"] = state.Record{
		ID: "nginx", Version: "1.0.1", Build: "sao-r1", State: state.Running,
	}
	rec = httptest.NewRecorder()
	m.HTTP().ServeHTTP(rec, adminRequest(http.MethodPost, "/upgrade", `{"id":"nginx"}`))
	if rec.Code != http.StatusConflict || decodeErrorCode(t, rec) != "app_up_to_date" {
		t.Fatalf("up-to-date = %d %s", rec.Code, rec.Body.String())
	}
}

func TestListMarksInstalledOlderVersionAsUpdatable(t *testing.T) {
	src := newRemoteIndex(t, "1.0.1")
	st := newMemoryState()
	st.rec["nginx"] = state.Record{
		ID: "nginx", Version: "1.0.0", Build: "sao-r1", State: state.Running,
	}
	m := remoteModule(t, src, st, &fakeQueue{})
	if _, err := m.refreshIndex(context.Background()); err != nil {
		t.Fatal(err)
	}
	apps, err := m.List(context.Background())
	if err != nil || len(apps) != 1 || !apps[0].UpdateAvailable {
		t.Fatalf("apps = %+v err=%v", apps, err)
	}
}

func TestIndexToolsAreDeclaredAsApprovedWrites(t *testing.T) {
	m := New(Deps{Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	tools := map[string]bool{}
	for _, tl := range m.Tools() {
		tools[tl.Name] = true
		if (tl.Name == "appstore.refresh" || tl.Name == "appstore.upgrade") && !tl.Risk.NeedsApproval() {
			t.Fatalf("%s risk = %v, want approval", tl.Name, tl.Risk)
		}
	}
	if !tools["appstore.refresh"] || !tools["appstore.upgrade"] {
		t.Fatalf("tools = %+v", tools)
	}
}

func TestDefaultCacheDirUsesStateAppstoreManifests(t *testing.T) {
	root := t.TempDir()
	previous := paths.Root()
	paths.SetRoot(root)
	t.Cleanup(func() { paths.SetRoot(previous) })
	manager := newCatalog(Deps{Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	want := filepath.Join(root, "state", "appstore", "manifests")
	if got := manager.CacheDir(); got != want {
		t.Fatalf("cache dir = %q, want %q", got, want)
	}
}

func TestFailedUpgradeRestoresVersionFromCurrentSymlink(t *testing.T) {
	src := newRemoteIndex(t, "1.0.1")
	st := newMemoryState()
	st.rec["nginx"] = state.Record{
		ID: "nginx", Version: "1.0.1", Build: "sao-r1", State: state.Stopped,
	}
	q := &fakeQueue{job: jobs.Job{
		ID: "jfailed", Kind: jobs.KindAppInstall, Target: "nginx",
		Status: jobs.StatusFailed, Message: "unit_failed: old version restored",
	}}
	m := remoteModule(t, src, st, q)
	if _, err := m.refreshIndex(context.Background()); err != nil {
		t.Fatal(err)
	}
	oldDir := filepath.Join(m.deps.AppsRoot, "nginx", "1.0.0-sao-r1")
	if err := os.MkdirAll(filepath.Join(oldDir, "sbin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(oldDir, "sbin", "nginx"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(oldDir, filepath.Join(m.deps.AppsRoot, "nginx", "current")); err != nil {
		t.Fatal(err)
	}
	apps, err := m.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if apps[0].InstalledVer != "1.0.0-sao-r1" || !apps[0].UpdateAvailable {
		t.Fatalf("view = %+v, want old installed version with update", apps[0])
	}
	if got := st.rec["nginx"].Version; got != "1.0.0" {
		t.Fatalf("state version = %q, want 1.0.0", got)
	}
}
