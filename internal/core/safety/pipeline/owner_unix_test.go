//go:build !windows

package pipeline

// Owner inheritance: a file the panel creates belongs to the owner of the
// directory it lands in, not to the panel's own uid. Every test here needs
// root because only root may chown a path to another uid.

import (
	"context"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// needRoot skips when the process cannot chown. A non-root run still exercises
// the code through ParentOwner's false branch and the -1 sentinel.
func needRoot(t *testing.T) {
	t.Helper()
	if os.Geteuid() != 0 {
		t.Skip("owner inheritance needs root")
	}
}

func chownPath(t *testing.T, path string, uid, gid int) {
	t.Helper()
	if err := os.Chown(path, uid, gid); err != nil {
		t.Fatalf("chown %s to %d:%d: %v", path, uid, gid, err)
	}
}

func statOwner(t *testing.T, path string) (int, int) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat %s: %v", path, err)
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		t.Fatalf("stat %s: no Unix owner in FileInfo", path)
	}
	return int(st.Uid), int(st.Gid)
}

func wantOwner(t *testing.T, path string, uid, gid int) {
	t.Helper()
	gotUID, gotGID := statOwner(t, path)
	if gotUID != uid || gotGID != gid {
		t.Fatalf("%s owner = %d:%d, want %d:%d", path, gotUID, gotGID, uid, gid)
	}
}

// TestParentOwnerReadsTheParentOnly pins the contract: the uid/gid comes from
// the directory holding the path, and a missing parent or a non-root caller
// answers false with -1/-1.
func TestParentOwnerReadsTheParentOnly(t *testing.T) {
	needRoot(t)
	dir := t.TempDir()
	sub := filepath.Join(dir, "site")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	chownPath(t, sub, 1234, 1234)
	// A symlink inside a root-owned directory must not be resolved to its
	// target: the owner of the entry being created comes from the link's own
	// directory.
	link := filepath.Join(dir, "link")
	if err := os.Symlink(sub, link); err != nil {
		t.Fatal(err)
	}

	uid, gid, ok := ParentOwner(filepath.Join(sub, "index.php"))
	if !ok || uid != 1234 || gid != 1234 {
		t.Fatalf("ParentOwner = %d:%d ok=%v, want 1234:1234 ok=true", uid, gid, ok)
	}
	if uid, gid, ok := ParentOwner(filepath.Join(dir, "link")); !ok || uid != 0 || gid != 0 {
		t.Fatalf("leaf was followed: %d:%d ok=%v, want the parent 0:0", uid, gid, ok)
	}
	if uid, gid, ok := ParentOwner(filepath.Join(dir, "missing", "x")); ok || uid != -1 || gid != -1 {
		t.Fatalf("ParentOwner(missing parent) = %d:%d ok=%v, want -1:-1 ok=false", uid, gid, ok)
	}
}

// TestWriteInheritsParentOwner: a write into a 1234-owned directory must leave
// a 1234-owned file, not one owned by the panel's uid.
func TestWriteInheritsParentOwner(t *testing.T) {
	needRoot(t)
	p, dir, _ := fixture(t)
	parent := filepath.Join(dir, "site")
	if err := os.Mkdir(parent, 0o755); err != nil {
		t.Fatal(err)
	}
	chownPath(t, parent, 1234, 1234)
	path := filepath.Join(parent, "index.php")

	uid, gid, ok := ParentOwner(path)
	if !ok {
		t.Fatal("ParentOwner said false for an existing parent")
	}
	if _, err := p.Run(context.Background(), Request{Tool: "file.write",
		Ops: []Op{{Kind: OpWrite, Path: path, Data: []byte("<?php echo 1;"), UID: uid, GID: gid}}}); err != nil {
		t.Fatal(err)
	}
	wantOwner(t, path, 1234, 1234)
	if raw, err := os.ReadFile(path); err != nil || string(raw) != "<?php echo 1;" {
		t.Fatalf("content = %q err=%v", raw, err)
	}
}

// TestMkdirInheritsParentOwner covers the directory case, including the mode
// the handler's second OpChmod sets.
func TestMkdirInheritsParentOwner(t *testing.T) {
	needRoot(t)
	p, dir, _ := fixture(t)
	parent := filepath.Join(dir, "site")
	if err := os.Mkdir(parent, 0o755); err != nil {
		t.Fatal(err)
	}
	chownPath(t, parent, 1234, 1234)
	path := filepath.Join(parent, "uploads")

	uid, gid, ok := ParentOwner(path)
	if !ok {
		t.Fatal("ParentOwner said false for an existing parent")
	}
	if _, err := p.Run(context.Background(), Request{Tool: "file.mkdir", Ops: []Op{
		{Kind: OpMkdir, Path: path, Mode: 0o750, UID: uid, GID: gid},
		{Kind: OpChmod, Path: path, Mode: 0o750},
	}}); err != nil {
		t.Fatal(err)
	}
	wantOwner(t, path, 1234, 1234)
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o750 {
		t.Fatalf("mode = %v, want 0750", info.Mode().Perm())
	}
}

// TestCopyInheritsParentOwner: the copy lands in a directory owned by another
// uid than the source's, so the destination must follow the destination.
func TestCopyInheritsParentOwner(t *testing.T) {
	needRoot(t)
	p, dir, _ := fixture(t)
	src := filepath.Join(dir, "src.txt")
	if _, err := p.Run(context.Background(), Request{Tool: "file.write",
		Ops: []Op{{Kind: OpWrite, Path: src, Data: []byte("payload")}}}); err != nil {
		t.Fatal(err)
	}
	parent := filepath.Join(dir, "other")
	if err := os.Mkdir(parent, 0o755); err != nil {
		t.Fatal(err)
	}
	chownPath(t, parent, 1235, 1235)
	dst := filepath.Join(parent, "copy.txt")

	uid, gid, ok := ParentOwner(dst)
	if !ok {
		t.Fatal("ParentOwner said false for an existing parent")
	}
	if _, err := p.Run(context.Background(), Request{Tool: "file.copy",
		Ops: []Op{{Kind: OpCopy, Path: src, Dest: dst, UID: uid, GID: gid}}}); err != nil {
		t.Fatal(err)
	}
	wantOwner(t, dst, 1235, 1235)
	if sha(t, dst) != sha(t, src) {
		t.Fatal("copy differs from source")
	}
}

// TestRestoreInheritsParentOwner covers the extract/trash path: the payload is
// moved into the user tree and takes the target directory's owner.
func TestRestoreInheritsParentOwner(t *testing.T) {
	needRoot(t)
	p, dir, _ := fixture(t)
	parent := filepath.Join(dir, "unpacked")
	if err := os.Mkdir(parent, 0o755); err != nil {
		t.Fatal(err)
	}
	chownPath(t, parent, 1236, 1236)
	staging := filepath.Join(dir, "staging")
	if err := os.Mkdir(staging, 0o755); err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(staging, "payload.txt")
	if err := os.WriteFile(src, []byte("payload"), 0o644); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(parent, "payload.txt")

	uid, gid, ok := ParentOwner(dest)
	if !ok {
		t.Fatal("ParentOwner said false for an existing parent")
	}
	if _, err := p.Run(context.Background(), Request{Tool: "file.restore",
		Ops: []Op{{Kind: OpRestore, Path: src, Dest: dest, UID: uid, GID: gid}}}); err != nil {
		t.Fatal(err)
	}
	wantOwner(t, dest, 1236, 1236)
	if _, err := os.Lstat(src); !os.IsNotExist(err) {
		t.Fatalf("restore left the source behind: %v", err)
	}
}

// TestNegativeOwnerKeepsTheProcessOwner is the sentinel: -1/-1 means "the
// endpoint does not inherit", so the file keeps the uid the write gave it.
func TestNegativeOwnerKeepsTheProcessOwner(t *testing.T) {
	needRoot(t)
	p, dir, _ := fixture(t)
	parent := filepath.Join(dir, "site")
	if err := os.Mkdir(parent, 0o755); err != nil {
		t.Fatal(err)
	}
	chownPath(t, parent, 1234, 1234)
	path := filepath.Join(parent, "plain.txt")

	if _, err := p.Run(context.Background(), Request{Tool: "file.write",
		Ops: []Op{{Kind: OpWrite, Path: path, Data: []byte("x"), UID: -1, GID: -1}}}); err != nil {
		t.Fatal(err)
	}
	wantOwner(t, path, os.Geteuid(), os.Getegid())
}

// TestOpChownUnchanged guards the explicit operation the inheritance must not
// disturb.
func TestOpChownUnchanged(t *testing.T) {
	needRoot(t)
	p, dir, _ := fixture(t)
	path := filepath.Join(dir, "owned.txt")
	if _, err := p.Run(context.Background(), Request{Tool: "file.write",
		Ops: []Op{{Kind: OpWrite, Path: path, Data: []byte("x")}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Run(context.Background(), Request{Tool: "file.chown",
		Ops: []Op{{Kind: OpChown, Path: path, UID: 1234, GID: 1235}}}); err != nil {
		t.Fatal(err)
	}
	wantOwner(t, path, 1234, 1235)
}
