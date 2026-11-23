package agentcore

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSwapFilesAndRollback(t *testing.T) {
	dir := t.TempDir()
	web := filepath.Join(dir, "www")
	m := NewSiteManager(SiteOptions{WebRoot: web}, nil)
	target := filepath.Join(web, "blog")
	stagedRoot := filepath.Join(web, ".saopanel-staging-b1", "www")
	staging := filepath.Dir(stagedRoot)
	old := filepath.Join(web, "blog.saopanel-old-b1")
	failed := filepath.Join(web, "blog.saopanel-failed-b1")
	if err := os.MkdirAll(target, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(stagedRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(target, "index.html"), []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stagedRoot, "index.html"), []byte("new"), 0o644); err != nil {
		t.Fatal(err)
	}

	if res := m.SwapFiles(SiteSwapRequest{
		TargetRoot: target, StagedRoot: stagedRoot, StagingDir: staging,
		OldRoot: old, HadOld: true,
	}); !res.OK {
		t.Fatalf("swap: %+v", res)
	}
	if got, _ := os.ReadFile(filepath.Join(target, "index.html")); string(got) != "new" {
		t.Fatalf("target = %q", got)
	}
	if got, _ := os.ReadFile(filepath.Join(old, "index.html")); string(got) != "old" {
		t.Fatalf("old = %q", got)
	}
	if _, err := os.Stat(staging); !os.IsNotExist(err) {
		t.Fatalf("staging still exists: %v", err)
	}

	if res := m.RollbackSwap(SiteRollbackSwapRequest{
		TargetRoot: target, OldRoot: old, FailedRoot: failed, HadOld: true,
	}); !res.OK {
		t.Fatalf("rollback: %+v", res)
	}
	if got, _ := os.ReadFile(filepath.Join(target, "index.html")); string(got) != "old" {
		t.Fatalf("target after rollback = %q", got)
	}
	if got, _ := os.ReadFile(filepath.Join(failed, "index.html")); string(got) != "new" {
		t.Fatalf("failed = %q", got)
	}
	if res := m.RemoveRoot(SiteRemoveRootRequest{Path: failed}); !res.OK {
		t.Fatalf("remove: %+v", res)
	}
}

func TestSwapFilesRefusesOutsideWebRoot(t *testing.T) {
	dir := t.TempDir()
	m := NewSiteManager(SiteOptions{WebRoot: filepath.Join(dir, "www")}, nil)
	if res := m.SwapFiles(SiteSwapRequest{
		TargetRoot: "/etc/passwd", StagedRoot: filepath.Join(dir, "www", "x"),
	}); res.OK {
		t.Fatal("outside path accepted")
	}
}
