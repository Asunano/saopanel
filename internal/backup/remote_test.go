package backup

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"saopanel/internal/storage"
)

func localRemote(t *testing.T, root string) *Remote {
	t.Helper()
	r, err := NewRemote(storage.Config{
		Provider: "local", Enabled: true, Local: storage.LocalConfig{Root: root},
		AutoUpload: true, RetentionDays: 30, Keep: 7,
	})
	if err != nil || r == nil {
		t.Fatalf("new remote: %v", err)
	}
	return r
}

func TestRemoteUploadAndVerifiedDownload(t *testing.T) {
	root := t.TempDir()
	r := localRemote(t, root)
	dir := t.TempDir()
	archive := filepath.Join(dir, "b1.tar.gz")
	body := []byte("archive bytes")
	if err := os.WriteFile(archive, body, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(archive+SidecarSuffix, []byte(`{"format":1}`), 0o600); err != nil {
		t.Fatal(err)
	}
	key, err := SiteRemoteKey("blog", "b1")
	if err != nil {
		t.Fatal(err)
	}
	if err := r.UploadArtifact(context.Background(), archive, key); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Provider.Stat(context.Background(), key+SidecarSuffix); err != nil {
		t.Fatalf("sidecar missing: %v", err)
	}
	dest := filepath.Join(t.TempDir(), "downloaded.tar.gz")
	_, sha, _ := FileDigest(archive)
	if _, err := r.DownloadVerified(context.Background(), key, dest, sha); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(dest)
	if err != nil || !bytes.Equal(got, body) {
		t.Fatalf("download=%q err=%v", got, err)
	}
	bad := filepath.Join(t.TempDir(), "bad.tar.gz")
	if _, err := r.DownloadVerified(context.Background(), key, bad, "deadbeef"); err == nil {
		t.Fatal("bad digest accepted")
	}
	if _, err := os.Stat(bad); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("partial download left behind: %v", err)
	}
}

func TestRemotePruneOnlyPanelArtifacts(t *testing.T) {
	root := t.TempDir()
	r := localRemote(t, root)
	r.Keep = 1
	put := func(key, body string) {
		t.Helper()
		if err := r.Provider.Put(context.Background(), key, bytes.NewBufferString(body), int64(len(body))); err != nil {
			t.Fatal(err)
		}
	}
	put("site/s1/a.tar.gz", "a")
	put("site/s1/a.tar.gz"+SidecarSuffix, "{}")
	put("site/s1/b.tar.gz", "b")
	put("site/s1/b.tar.gz"+SidecarSuffix, "{}")
	put("site/foreign.txt", "do not delete")
	if !IsPanelArtifact("site/s1/a.tar.gz") || IsPanelArtifact("site/foreign.txt") {
		t.Fatal("artifact allowlist is wrong")
	}
	deleted, err := r.Prune(context.Background(), "site/")
	if err != nil {
		t.Fatal(err)
	}
	if len(deleted) != 1 {
		t.Fatalf("deleted=%v", deleted)
	}
	if _, err := r.Provider.Stat(context.Background(), "site/foreign.txt"); err != nil {
		t.Fatalf("foreign object deleted: %v", err)
	}
	objs, err := r.Provider.List(context.Background(), "site/")
	if err != nil {
		t.Fatal(err)
	}
	archives := 0
	for _, obj := range objs {
		if IsPanelArtifact(obj.Key) && !bytes.HasSuffix([]byte(obj.Key), []byte(SidecarSuffix)) {
			archives++
		}
	}
	if archives != 1 {
		t.Fatalf("archives=%d objects=%v", archives, objs)
	}
}

func TestRemoteTestConnection(t *testing.T) {
	r := localRemote(t, t.TempDir())
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := r.TestConnection(ctx, "test/probe.txt"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Provider.Stat(ctx, "test/probe.txt"); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("probe was not deleted: %v", err)
	}
}
