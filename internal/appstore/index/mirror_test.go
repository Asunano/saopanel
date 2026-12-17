package index

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"saopanel/internal/core/mirror"
)

// mirrorTestBase is a GitHub-hosted catalogue URL. Tests route its direct
// requests to a blocking transport and inject local httptest mirrors instead.
const mirrorTestBase = "https://raw.githubusercontent.com/acme/catalog/main/"

func mirrorTestPath(name string) string { return "/" + mirrorTestBase + name }

type mirrorTestServer struct {
	srv   *httptest.Server
	mu    sync.Mutex
	hits  map[string]int
	files map[string][]byte
	fail  map[string]bool
}

func newMirrorTestServer(t *testing.T, src *sourceServer) *mirrorTestServer {
	t.Helper()
	m := &mirrorTestServer{
		hits: map[string]int{},
		files: map[string][]byte{mirrorTestPath(FileName): src.index,
			mirrorTestPath(SignatureName): src.signature},
		fail: map[string]bool{},
	}
	for name, body := range src.files {
		m.files[mirrorTestPath(name)] = body
	}
	m.srv = httptest.NewServer(http.HandlerFunc(m.serve))
	t.Cleanup(m.srv.Close)
	return m
}

func (m *mirrorTestServer) serve(w http.ResponseWriter, r *http.Request) {
	m.mu.Lock()
	m.hits[r.URL.Path]++
	body, ok := m.files[r.URL.Path]
	fail := m.fail[r.URL.Path]
	m.mu.Unlock()
	if fail {
		http.Error(w, "mirror failure", http.StatusBadGateway)
		return
	}
	if !ok {
		http.NotFound(w, r)
		return
	}
	_, _ = w.Write(body)
}

func (m *mirrorTestServer) hit(path string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.hits[path]
}

func (m *mirrorTestServer) failPath(path string) {
	m.mu.Lock()
	m.fail[path] = true
	m.mu.Unlock()
}

// blockGitHubTransport simulates a blocked direct GitHub connection and lets
// loopback mirror requests reach their httptest server.
type blockGitHubTransport struct{ hits atomic.Int64 }

func (t *blockGitHubTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if mirror.IsGitHubURL(req.URL.String()) {
		t.hits.Add(1)
		return &http.Response{
			StatusCode: http.StatusBadGateway, Status: "502 Bad Gateway",
			Body:   io.NopCloser(strings.NewReader("direct blocked")),
			Header: make(http.Header), Request: req,
		}, nil
	}
	return http.DefaultTransport.RoundTrip(req)
}

func mirrorTestConfig(src *sourceServer, dir, mode string, mirrors ...*mirrorTestServer) Config {
	prefixes := make([]string, 0, len(mirrors))
	for _, m := range mirrors {
		prefixes = append(prefixes, m.srv.URL+"/")
	}
	return Config{
		URL: mirrorTestBase + FileName, PublicKey: src.publicKey(), CacheDir: dir,
		Client:     &http.Client{Transport: &blockGitHubTransport{}, Timeout: 10 * time.Second},
		MirrorMode: func() string { return mode },
		Mirrors:    prefixes,
	}
}

func TestMirrorModeRefreshUsesMirrorForAllResources(t *testing.T) {
	src := newSourceServer(t, testApp("nginx", "1.31.9"))
	mirrorSrv := newMirrorTestServer(t, src)
	cfg := mirrorTestConfig(src, t.TempDir(), "mirror", mirrorSrv)
	m := New(cfg, slog.New(slog.NewTextHandler(testWriter{t}, nil)))

	if _, err := m.Refresh(context.Background()); err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	for _, name := range []string{FileName, SignatureName, "nginx.yaml"} {
		if got := mirrorSrv.hit(mirrorTestPath(name)); got != 1 {
			t.Fatalf("mirror hits for %s = %d, want 1", name, got)
		}
	}
}

func TestAutoModeFallsBackToSecondMirror(t *testing.T) {
	src := newSourceServer(t, testApp("nginx", "1.31.9"))
	first := newMirrorTestServer(t, src)
	second := newMirrorTestServer(t, src)
	first.failPath(mirrorTestPath("nginx.yaml"))
	cfg := mirrorTestConfig(src, t.TempDir(), "auto", first, second)
	transport := cfg.Client.Transport.(*blockGitHubTransport)
	m := New(cfg, slog.New(slog.NewTextHandler(testWriter{t}, nil)))

	if _, err := m.Refresh(context.Background()); err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	if first.hit(mirrorTestPath("nginx.yaml")) != 1 || second.hit(mirrorTestPath("nginx.yaml")) != 1 {
		t.Fatalf("manifest hits first=%d second=%d, want 1 and 1",
			first.hit(mirrorTestPath("nginx.yaml")), second.hit(mirrorTestPath("nginx.yaml")))
	}
	if second.hit(mirrorTestPath(FileName)) != 0 || second.hit(mirrorTestPath(SignatureName)) != 0 {
		t.Fatal("index/signature should have come from the first mirror")
	}
	if transport.hits.Load() != 3 {
		t.Fatalf("direct attempts = %d, want one per resource", transport.hits.Load())
	}
}

func TestNilMirrorModeDefaultsAuto(t *testing.T) {
	src := newSourceServer(t, testApp("nginx", "1.31.9"))
	mirrorSrv := newMirrorTestServer(t, src)
	cfg := mirrorTestConfig(src, t.TempDir(), "", mirrorSrv)
	cfg.MirrorMode = nil
	m := New(cfg, slog.New(slog.NewTextHandler(testWriter{t}, nil)))

	if _, err := m.Refresh(context.Background()); err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	if got := mirrorSrv.hit(mirrorTestPath(FileName)); got != 1 {
		t.Fatalf("nil mode mirror hits = %d, want 1", got)
	}
}

func TestDirectModeSkipsInjectedMirrors(t *testing.T) {
	src := newSourceServer(t, testApp("nginx", "1.31.9"))
	mirrorSrv := newMirrorTestServer(t, src)
	cfg := mirrorTestConfig(src, t.TempDir(), "direct", mirrorSrv)
	m := New(cfg, slog.New(slog.NewTextHandler(testWriter{t}, nil)))

	_, err := m.Refresh(context.Background())
	if CodeOf(err) != CodeDownloadFailed {
		t.Fatalf("err = %v, want %s", err, CodeDownloadFailed)
	}
	if mirrorSrv.hit(mirrorTestPath(FileName)) != 0 {
		t.Fatal("direct mode contacted a mirror")
	}
}

func TestMirrorModeLeavesLocalSourceDirect(t *testing.T) {
	src := newSourceServer(t, testApp("nginx", "1.31.9"))
	mirrorSrv := newMirrorTestServer(t, src)
	cfg := src.config(t.TempDir())
	cfg.MirrorMode = func() string { return "mirror" }
	cfg.Mirrors = []string{mirrorSrv.srv.URL + "/"}
	m := New(cfg, slog.New(slog.NewTextHandler(testWriter{t}, nil)))

	if _, err := m.Refresh(context.Background()); err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	if mirrorSrv.hit(mirrorTestPath(FileName)) != 0 {
		t.Fatal("a non-GitHub local source was sent through a mirror")
	}
}

func TestIndexRedirectLeavesIndexPathRejected(t *testing.T) {
	src := newSourceServer(t, testApp("nginx", "1.31.9"))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/index.json" {
			http.Redirect(w, r, "/other.json", http.StatusFound)
			return
		}
		_, _ = w.Write(src.index)
	}))
	defer srv.Close()
	m := New(Config{
		URL: srv.URL + "/index.json", PublicKey: src.publicKey(), CacheDir: t.TempDir(),
	}, slog.New(slog.NewTextHandler(testWriter{t}, nil)))

	_, err := m.Refresh(context.Background())
	if CodeOf(err) != CodeDownloadFailed || !strings.Contains(err.Error(), "redirect") {
		t.Fatalf("err = %v, want redirect download failure", err)
	}
}
