package backup

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCreateAndStageRoundTrip(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "www", "blog")
	if err := os.MkdirAll(filepath.Join(root, "assets"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "index.html"), []byte("<h1>blog</h1>"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "assets", "app.css"), []byte("body{}"), 0o640); err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(dir, "backups", "blog", "b1.tar.gz")
	conf := "server { listen 80; server_name blog.test; }\n"
	res, err := CreateArchive(context.Background(), CreateRequest{
		BackupID: "b1", SiteID: "blog", SiteName: "Blog",
		Domains: []string{"blog.test"}, Runtime: "static", Template: "static", TemplateV: 2,
		SiteJSON: `{"id":"blog","name":"Blog"}`, Conf: conf, Root: root,
		Archive: archive, Node: "local", Actor: "admin", Tool: "site.backup",
		Rate: 50 << 20,
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.SHA256 == "" || res.Size == 0 || res.Manifest.FilesCount != 2 {
		t.Fatalf("result = %+v", res)
	}
	side, err := ReadSidecar(archive)
	if err != nil {
		t.Fatal(err)
	}
	if side.SiteID != "blog" || side.ConfigSHA256 != res.Manifest.ConfigSHA256 {
		t.Fatalf("sidecar = %+v", side)
	}

	stage := filepath.Join(dir, "stage")
	staged, err := StageArchive(context.Background(), StageRequest{
		Archive: archive, Dir: stage, ExpectedSiteID: "blog",
	})
	if err != nil {
		t.Fatal(err)
	}
	if staged.Conf != conf {
		t.Fatalf("conf = %q", staged.Conf)
	}
	got, err := os.ReadFile(filepath.Join(staged.RootDir, "assets", "app.css"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "body{}" {
		t.Fatalf("file = %q", got)
	}
	info, err := os.Stat(filepath.Join(staged.RootDir, "assets", "app.css"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o640 {
		t.Fatalf("mode = %v", info.Mode().Perm())
	}
}

func TestStageRejectsWrongSiteAndTraversal(t *testing.T) {
	dir := t.TempDir()
	archive := filepath.Join(dir, "bad.tar.gz")
	f, err := os.Create(archive)
	if err != nil {
		t.Fatal(err)
	}
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	manifest := `{"format":1,"site_id":"blog","site":{"id":"blog"},"config_sha256":"x","files_sha256":"y"}`
	if err := writeBytes(tw, "manifest.json", []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := writeBytes(tw, "../escape", []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	_ = tw.Close()
	_ = gz.Close()
	_ = f.Close()

	if _, err := StageArchive(context.Background(), StageRequest{
		Archive: archive, Dir: filepath.Join(dir, "s1"), ExpectedSiteID: "other",
	}); err == nil {
		t.Fatal("wrong site id accepted")
	}
	// The first failure leaves the staging directory; use a new one for the
	// traversal check.
	if _, err := StageArchive(context.Background(), StageRequest{
		Archive: archive, Dir: filepath.Join(dir, "s2"),
	}); err == nil || !strings.Contains(err.Error(), "escape") && !strings.Contains(err.Error(), "invalid") {
		t.Fatalf("traversal error = %v", err)
	}
}

func TestCheckDiskRejectsImpossibleEstimate(t *testing.T) {
	if err := CheckDisk(t.TempDir(), 1<<20); err != nil {
		t.Fatalf("small estimate rejected: %v", err)
	}
	if err := CheckDisk(t.TempDir(), 1<<60); err == nil {
		t.Fatal("impossible estimate accepted")
	}
}
