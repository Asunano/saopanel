//go:build !windows

package agentcore

// P2b-3 owner inheritance at the API boundary: every create endpoint hands the
// pipeline the owner of the target's parent directory, so a file written into a
// site user's directory does not end up owned by the panel's uid. These tests
// need root because only root may chown to another uid.

import (
	"net/http"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"saopanel/pkg/agentapi"
)

func needRootAgent(t *testing.T) {
	t.Helper()
	if os.Geteuid() != 0 {
		t.Skip("owner inheritance needs root")
	}
}

func wantFileOwner(t *testing.T, path string, uid, gid int) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat %s: %v", path, err)
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		t.Fatalf("stat %s: no Unix owner in FileInfo", path)
	}
	if int(st.Uid) != uid || int(st.Gid) != gid {
		t.Fatalf("%s owner = %d:%d, want %d:%d", path, st.Uid, st.Gid, uid, gid)
	}
}

// ownedFixture is a file fixture with one extra directory owned by 1234:1234,
// the stand-in for a site user's docroot.
func ownedFixture(t *testing.T) (*fileFixture, string) {
	t.Helper()
	fx := newFileFixture(t)
	owned := filepath.Join(fx.root, "www", "owned")
	if err := os.Mkdir(owned, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chown(owned, 1234, 1234); err != nil {
		t.Fatal(err)
	}
	return fx, owned
}

// TestFileWritesInheritParentOwner covers the three byte-writing endpoints.
func TestFileWritesInheritParentOwner(t *testing.T) {
	needRootAgent(t)
	fx, owned := ownedFixture(t)

	writePath := filepath.Join(owned, "index.php")
	putNewFile(t, fx, writePath, "<?php echo 1;")
	wantFileOwner(t, writePath, 1234, 1234)

	uploadPath := filepath.Join(owned, "payload.bin")
	uploadFile(t, fx, uploadPath, "bytes")
	wantFileOwner(t, uploadPath, 1234, 1234)

	copyPath := filepath.Join(owned, "index-copy.html")
	rec := apiWriteJSON(t, fx.s, apiPathFilesCopy,
		agentapi.FilePathPair{Path: filepath.Join(fx.root, "www", "index.html"), Dest: copyPath})
	if rec.Code != http.StatusOK {
		t.Fatalf("copy: status = %d (%s)", rec.Code, rec.Body)
	}
	wantFileOwner(t, copyPath, 1234, 1234)
}

// TestFileDirsInheritParentOwner covers the directory endpoints: mkdir, and the
// compress + extract pair whose destination lives in the owned directory.
func TestFileDirsInheritParentOwner(t *testing.T) {
	needRootAgent(t)
	fx, owned := ownedFixture(t)

	mkdirPath := filepath.Join(owned, "cache")
	rec := apiWriteJSON(t, fx.s, apiPathFilesDirectories,
		agentapi.FileMkdirRequest{Path: mkdirPath, Mode: "0750"})
	if rec.Code != http.StatusOK {
		t.Fatalf("mkdir: status = %d (%s)", rec.Code, rec.Body)
	}
	wantFileOwner(t, mkdirPath, 1234, 1234)
	if info, err := os.Stat(mkdirPath); err != nil || info.Mode().Perm() != 0o750 {
		t.Fatalf("mkdir mode = %v err=%v, want 0750", info.Mode().Perm(), err)
	}

	zipPath := filepath.Join(owned, "site.zip")
	rec = postArchive(t, fx.s, apiPathFilesCompress,
		archiveCompressBody(t, []string{filepath.Join(fx.root, "www", "site")}, zipPath, "zip"))
	if rec.Code != http.StatusOK {
		t.Fatalf("compress: status = %d (%s)", rec.Code, rec.Body)
	}
	wantFileOwner(t, zipPath, 1234, 1234)

	// The directory the extract creates and the tree moved into it both belong
	// to the owner of "owned".
	out := filepath.Join(owned, "out")
	rec = postArchive(t, fx.s, apiPathFilesExtract, archiveExtractBody(t, zipPath, out))
	if rec.Code != http.StatusOK {
		t.Fatalf("extract: status = %d (%s)", rec.Code, rec.Body)
	}
	wantFileOwner(t, out, 1234, 1234)
	wantFileOwner(t, filepath.Join(out, "site"), 1234, 1234)
}
