package index

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"saopanel/internal/appstore/manifest"
)

func TestRefreshActivatesVerifiedGeneration(t *testing.T) {
	f := newSourceServer(t, testApp("nginx", "1.31.9"))
	cache := t.TempDir()
	m := newTestManager(t, f, cache)

	status, err := m.Refresh(context.Background())
	if err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	if !status.Configured || status.Mode != "signed" || !status.Cached {
		t.Fatalf("status = %+v", status)
	}
	if status.ManifestCount != 1 || status.GeneratedAt == "" || status.LastRefreshAt == "" {
		t.Fatalf("status metadata = %+v", status)
	}
	dir := m.ManifestDir(t.TempDir())
	list, err := manifest.LoadDir(dir)
	if err != nil {
		t.Fatalf("LoadDir: %v", err)
	}
	if len(list) != 1 || list[0].ID != "nginx" || list[0].Version != "1.31.9" {
		t.Fatalf("manifests = %+v", list)
	}
	if _, err := os.Stat(filepath.Join(cache, "current.json")); err != nil {
		t.Fatalf("current pointer: %v", err)
	}
}

func TestVerifiedCacheReloadsAfterRestart(t *testing.T) {
	f := newSourceServer(t, testApp("nginx", "1.31.9"))
	cache := t.TempDir()
	first := newTestManager(t, f, cache)
	if _, err := first.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	firstDir := first.ManifestDir("")

	second := newTestManager(t, f, cache)
	if err := second.Load(context.Background()); err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got := second.ManifestDir("fallback"); got != firstDir {
		t.Fatalf("reloaded dir = %q, want %q", got, firstDir)
	}
	if st := second.Status(); st.Mode != "signed" || st.ManifestCount != 1 {
		t.Fatalf("reloaded status = %+v", st)
	}
}

func TestLocalModeNeedsNoConfiguration(t *testing.T) {
	m := New(Config{}, nil)
	if m.Configured() {
		t.Fatal("empty config reported configured")
	}
	if st := m.Status(); st.Mode != "local" || st.Source != "local" || st.Cached {
		t.Fatalf("status = %+v", st)
	}
	if got := m.ManifestDir("/tmp/local"); got != "/tmp/local" {
		t.Fatalf("manifest dir = %q", got)
	}
	_, err := m.Refresh(context.Background())
	if CodeOf(err) != CodeUnconfigured {
		t.Fatalf("refresh err = %v, want %s", err, CodeUnconfigured)
	}
}
