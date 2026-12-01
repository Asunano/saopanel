package index

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

type catalogSpec struct {
	ID   string
	File string
	Body []byte
}

type sourceServer struct {
	priv      ed25519.PrivateKey
	server    *httptest.Server
	mu        sync.Mutex
	index     []byte
	signature []byte
	files     map[string][]byte
}

func newSourceServer(t *testing.T, apps ...catalogSpec) *sourceServer {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	_ = pub
	f := &sourceServer{priv: priv, files: map[string][]byte{}}
	f.publish(t, apps)
	f.server = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.server.Close)
	return f
}

func (f *sourceServer) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch r.URL.Path {
	case "/index.json":
		_, _ = w.Write(f.index)
	case "/index.json.sig":
		_, _ = w.Write(f.signature)
	default:
		body, ok := f.files[r.URL.Path[1:]]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(body)
	}
}

func (f *sourceServer) publish(t *testing.T, apps []catalogSpec) {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	f.files = map[string][]byte{}
	idx := Index{Version: Version, GeneratedAt: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)}
	for _, app := range apps {
		sum := sha256.Sum256(app.Body)
		idx.Apps = append(idx.Apps, App{
			ID: app.ID, Manifest: app.File, SHA256: hex.EncodeToString(sum[:]),
		})
		f.files[app.File] = app.Body
	}
	f.setSignedLocked(t, idx)
}

func (f *sourceServer) setSigned(t *testing.T, idx Index) {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	f.setSignedLocked(t, idx)
}

func (f *sourceServer) setSignedLocked(t *testing.T, idx Index) {
	t.Helper()
	raw, err := json.Marshal(idx)
	if err != nil {
		t.Fatal(err)
	}
	f.index = raw
	f.signature = []byte(base64.StdEncoding.EncodeToString(ed25519.Sign(f.priv, raw)))
}

func (f *sourceServer) setRaw(index, signature []byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.index, f.signature = index, signature
}

func (f *sourceServer) publicKey() string {
	return base64.StdEncoding.EncodeToString(f.priv.Public().(ed25519.PublicKey))
}

func (f *sourceServer) config(dir string) Config {
	return Config{
		URL:       f.server.URL + "/index.json",
		PublicKey: f.publicKey(),
		CacheDir:  dir,
		Now:       func() time.Time { return time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC) },
	}
}

func testManifest(id, version string) []byte {
	return []byte(fmt.Sprintf(`id: %s
name: %s
version: %s
build: sao-r1
runtime:
  kind: systemd
  executable: sbin/app
install:
  type: tarball
  url: https://example.invalid/%s-%s-sao-r1-linux-amd64.tar.gz
  sha256: "a11c5eeee2e257f4478f0e649f84b0040787d277d2d3e5233952aa6b6dcb80ad"
  size: 1
capabilities: [web-server]
services:
  - unit: saopanel-%s
    ports: [8080]
uninstall:
  remove: ["{prefix}"]
`, id, id, version, id, version, id))
}

func testApp(id, version string) catalogSpec {
	return catalogSpec{ID: id, File: id + ".yaml", Body: testManifest(id, version)}
}

func newTestManager(t *testing.T, f *sourceServer, dir string) *Manager {
	t.Helper()
	return New(f.config(dir), slog.New(slog.NewTextHandler(testWriter{t}, nil)))
}

type testWriter struct{ t *testing.T }

func (w testWriter) Write(p []byte) (int, error) {
	w.t.Log(string(p))
	return len(p), nil
}
