package index

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"saopanel/internal/appstore/manifest"
)

func TestRefreshRejectsBadSignature(t *testing.T) {
	f := newSourceServer(t, testApp("nginx", "1.31.9"))
	f.mu.Lock()
	f.signature = []byte("AAAA")
	f.mu.Unlock()
	m := newTestManager(t, f, t.TempDir())
	_, err := m.Refresh(context.Background())
	if CodeOf(err) != CodeSignatureInvalid {
		t.Fatalf("err = %v, want %s", err, CodeSignatureInvalid)
	}
	if st := m.Status(); st.Mode != "local" || st.LastErrorCode != CodeSignatureInvalid {
		t.Fatalf("status = %+v", st)
	}
}

func TestRefreshRejectsChecksumMismatchAndKeepsOldCache(t *testing.T) {
	f := newSourceServer(t, testApp("nginx", "1.31.9"))
	cache := t.TempDir()
	m := newTestManager(t, f, cache)
	if _, err := m.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	oldDir := m.ManifestDir("")

	f.mu.Lock()
	f.files["nginx.yaml"] = append([]byte(nil), f.files["nginx.yaml"]...)
	f.files["nginx.yaml"][0] = 'I'
	f.mu.Unlock()
	_, err := m.Refresh(context.Background())
	if CodeOf(err) != CodeManifestChecksum {
		t.Fatalf("err = %v, want %s", err, CodeManifestChecksum)
	}
	if got := m.ManifestDir(""); got != oldDir {
		t.Fatalf("active dir changed to %q, want %q", got, oldDir)
	}
	list, loadErr := manifest.LoadDir(oldDir)
	if loadErr != nil || len(list) != 1 {
		t.Fatalf("old cache no longer readable: %v %+v", loadErr, list)
	}
	if st := m.Status(); st.Mode != "signed" || st.LastErrorCode != CodeManifestChecksum {
		t.Fatalf("status = %+v", st)
	}
}

func TestIndexValidationRejectsUnsafeCatalogue(t *testing.T) {
	sum := sha256.Sum256(testManifest("nginx", "1.0.0"))
	sha := hex.EncodeToString(sum[:])
	generated := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	cases := map[string]Index{
		"empty": {Version: 1, GeneratedAt: generated},
		"path traversal": {Version: 1, GeneratedAt: generated, Apps: []App{
			{ID: "nginx", Manifest: "../nginx.yaml", SHA256: sha},
		}},
		"duplicate id": {Version: 1, GeneratedAt: generated, Apps: []App{
			{ID: "nginx", Manifest: "one.yaml", SHA256: sha},
			{ID: "nginx", Manifest: "two.yaml", SHA256: sha},
		}},
		"duplicate file": {Version: 1, GeneratedAt: generated, Apps: []App{
			{ID: "nginx", Manifest: "one.yaml", SHA256: sha},
			{ID: "redis", Manifest: "one.yaml", SHA256: sha},
		}},
		"bad version": {Version: 2, GeneratedAt: generated, Apps: []App{
			{ID: "nginx", Manifest: "nginx.yaml", SHA256: sha},
		}},
	}
	for name, idx := range cases {
		t.Run(name, func(t *testing.T) {
			f := newSourceServer(t)
			f.setSigned(t, idx)
			m := newTestManager(t, f, t.TempDir())
			_, err := m.Refresh(context.Background())
			if CodeOf(err) != CodeIndexInvalid {
				t.Fatalf("err = %v, want %s", err, CodeIndexInvalid)
			}
		})
	}
}

func TestManifestURLsMustBeHTTPS(t *testing.T) {
	body := bytes.Replace(testManifest("nginx", "1.0.0"),
		[]byte("https://example.invalid/"), []byte("http://example.invalid/"), 1)
	f := newSourceServer(t, catalogSpec{ID: "nginx", File: "nginx.yaml", Body: body})
	m := newTestManager(t, f, t.TempDir())
	_, err := m.Refresh(context.Background())
	if CodeOf(err) != CodeManifestInvalid {
		t.Fatalf("err = %v, want %s", err, CodeManifestInvalid)
	}
}

func TestTooManyAppsIsRejectedBeforeDownload(t *testing.T) {
	idx := Index{Version: 1, GeneratedAt: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)}
	for i := 0; i <= MaxApps; i++ {
		idx.Apps = append(idx.Apps, App{
			ID:       "app" + strconv.Itoa(i),
			Manifest: "app" + strconv.Itoa(i) + ".yaml",
			SHA256:   strings.Repeat("a", 64),
		})
	}
	f := newSourceServer(t)
	f.setSigned(t, idx)
	m := newTestManager(t, f, t.TempDir())
	_, err := m.Refresh(context.Background())
	if CodeOf(err) != CodeIndexInvalid {
		t.Fatalf("err = %v, want %s", err, CodeIndexInvalid)
	}
}

func TestSizeLimitsStopBeforeParsing(t *testing.T) {
	t.Run("index", func(t *testing.T) {
		f := newSourceServer(t, testApp("nginx", "1.0.0"))
		f.setRaw(bytes.Repeat([]byte("x"), MaxIndexBytes+1), []byte("AAAA"))
		m := newTestManager(t, f, t.TempDir())
		if _, err := m.Refresh(context.Background()); CodeOf(err) != CodeDownloadFailed {
			t.Fatalf("err = %v, want %s", err, CodeDownloadFailed)
		}
	})
	t.Run("manifest", func(t *testing.T) {
		f := newSourceServer(t, testApp("nginx", "1.0.0"))
		f.mu.Lock()
		f.files["nginx.yaml"] = bytes.Repeat([]byte("x"), MaxManifestBytes+1)
		f.mu.Unlock()
		m := newTestManager(t, f, t.TempDir())
		if _, err := m.Refresh(context.Background()); CodeOf(err) != CodeManifestDownload {
			t.Fatalf("err = %v, want %s", err, CodeManifestDownload)
		}
	})
}

func TestPublicHTTPIndexIsRejected(t *testing.T) {
	dir := t.TempDir()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	m := New(Config{
		URL: "http://example.com/index.json", PublicKey: base64Key(priv), CacheDir: dir,
	}, nil)
	if m.Configured() {
		t.Fatal("plain HTTP production source was accepted")
	}
	if st := m.Status(); st.Mode != "unconfigured" || st.LastErrorCode != CodeConfigInvalid {
		t.Fatalf("status = %+v", st)
	}
}

func TestCachePathDoesNotEscapeOnTraversal(t *testing.T) {
	f := newSourceServer(t, testApp("nginx", "1.0.0"))
	cache := t.TempDir()
	m := newTestManager(t, f, cache)
	if _, err := m.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	dir := m.ManifestDir("")
	if !strings.HasPrefix(dir, filepath.Clean(cache)) {
		t.Fatalf("active dir %q escaped cache %q", dir, cache)
	}
}

func base64Key(priv ed25519.PrivateKey) string {
	return base64.StdEncoding.EncodeToString(priv.Public().(ed25519.PublicKey))
}
