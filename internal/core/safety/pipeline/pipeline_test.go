package pipeline

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"saopanel/internal/core/policy"
	"saopanel/internal/core/safety/snapshot"
)

func fixture(t *testing.T) (*Pipeline, string, *snapshot.Store) {
	t.Helper()
	dir := t.TempDir()
	pol := policy.New(policy.Options{
		DataDir: dir,
		Extra:   []policy.Grant{{Path: dir, Mode: "rw", Zone: "managed"}},
	})
	snaps := snapshot.New(filepath.Join(dir, "snapshots"), snapshot.Options{})
	p, err := New(Options{Policy: pol, Snapshots: snaps,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		t.Fatal(err)
	}
	return p, dir, snaps
}

func sha(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func TestWriteVerifiesAndAudits(t *testing.T) {
	p, dir, snaps := fixture(t)
	path := filepath.Join(dir, "note.txt")
	res, err := p.Run(context.Background(), Request{Tool: "file.write", Actor: "alice",
		Ops: []Op{{Kind: OpWrite, Path: path, Data: []byte("hello")}}})
	if err != nil {
		t.Fatal(err)
	}
	if res.SHA256 != sha(t, path) || res.Bytes != 5 {
		t.Fatalf("result = %+v, file = %s", res, sha(t, path))
	}
	if _, err := os.Stat(filepath.Join(snaps.Root(), res.SnapshotID, "manifest.json")); err != nil {
		t.Fatalf("manifest missing: %v", err)
	}
}

// TestRollbackRestoresTheOldBytes is acceptance item 2: a write whose read-back
// fails must leave the file exactly as it was, hash included.
func TestRollbackRestoresTheOldBytes(t *testing.T) {
	p, dir, _ := fixture(t)
	path := filepath.Join(dir, "keep.txt")
	if _, err := p.Run(context.Background(), Request{Tool: "file.write",
		Ops: []Op{{Kind: OpWrite, Path: path, Data: []byte("first version")}}}); err != nil {
		t.Fatal(err)
	}
	first := sha(t, path)

	corrupting, err := New(Options{Policy: p.pol, Snapshots: p.snaps,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		AfterExecute: func() {
			_ = os.Truncate(path, 3)
		}})
	if err != nil {
		t.Fatal(err)
	}
	_, err = corrupting.Run(context.Background(), Request{Tool: "file.write",
		Ops: []Op{{Kind: OpWrite, Path: path, Data: []byte("broken replacement")}}})
	if !errors.Is(err, ErrVerify) {
		t.Fatalf("err = %v, want ErrVerify", err)
	}
	after := sha(t, path)
	t.Logf("sha_before=%s sha_after_failed_write_plus_rollback=%s bytes=%d", first, after, len("first version"))
	if after != first {
		t.Fatalf("after rollback sha = %s, want %s", after, first)
	}
}

func TestRollbackDeletesCreatedFiles(t *testing.T) {
	p, dir, _ := fixture(t)
	path := filepath.Join(dir, "brand-new.txt")
	bad := []Op{
		{Kind: OpWrite, Path: path, Data: []byte("x")},
		{Kind: OpRemove, Path: filepath.Join(dir, "does-not-exist")},
	}
	if _, err := p.Run(context.Background(), Request{Tool: "file.write", Ops: bad}); err == nil {
		t.Fatal("expected the second op to fail")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("created file survived rollback: %v", err)
	}
}

func TestPathEscapesAreDenied(t *testing.T) {
	p, dir, _ := fixture(t)
	outside := t.TempDir()
	link := filepath.Join(dir, "escape")
	if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}
	cases := []struct{ name, path string }{
		{"dotdot", dir + "/../etc/passwd"},
		{"relative", "etc/passwd"},
		{"absolute-outside", "/etc/passwd"},
		{"symlink", filepath.Join(link, "x")},
		{"dot-entry", filepath.Join(dir, ".ssh", "authorized_keys")},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := p.Run(context.Background(), Request{Tool: "file.write",
				Ops: []Op{{Kind: OpWrite, Path: c.path, Data: []byte("x")}}})
			if err == nil {
				t.Fatalf("%s was allowed", c.path)
			}
		})
	}
}

func TestMkdirCopyRenameRemove(t *testing.T) {
	p, dir, _ := fixture(t)
	sub := filepath.Join(dir, "a", "b")
	if _, err := p.Run(context.Background(), Request{Tool: "file.mkdir",
		Ops: []Op{{Kind: OpMkdir, Path: sub}}}); err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(sub, "src.txt")
	if _, err := p.Run(context.Background(), Request{Tool: "file.write",
		Ops: []Op{{Kind: OpWrite, Path: src, Data: []byte("payload")}}}); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(sub, "dst.txt")
	if _, err := p.Run(context.Background(), Request{Tool: "file.copy",
		Ops: []Op{{Kind: OpCopy, Path: src, Dest: dst}}}); err != nil {
		t.Fatal(err)
	}
	if sha(t, src) != sha(t, dst) {
		t.Fatal("copy differs")
	}
	moved := filepath.Join(sub, "moved.txt")
	if _, err := p.Run(context.Background(), Request{Tool: "file.rename",
		Ops: []Op{{Kind: OpRename, Path: dst, Dest: moved}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Run(context.Background(), Request{Tool: "file.delete",
		Ops: []Op{{Kind: OpRemove, Path: moved}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(moved); !os.IsNotExist(err) {
		t.Fatal("file still there after delete")
	}
}

// TestBigFileIsMarkedNoRollback pins the 4MB rule: the write succeeds, but a
// later failure cannot pretend it restored the original.
func TestBigFileIsMarkedNoRollback(t *testing.T) {
	p, dir, snaps := fixture(t)
	path := filepath.Join(dir, "big.bin")
	big := make([]byte, snapshot.FullMax+1024)
	if _, err := p.Run(context.Background(), Request{Tool: "file.write",
		Ops: []Op{{Kind: OpWrite, Path: path, Data: big}}}); err != nil {
		t.Fatal(err)
	}

	corrupting, err := New(Options{Policy: p.pol, Snapshots: snaps,
		Logger:       slog.New(slog.NewTextHandler(io.Discard, nil)),
		AfterExecute: func() { _ = os.Truncate(path, 1) }})
	if err != nil {
		t.Fatal(err)
	}
	res, err := corrupting.Run(context.Background(), Request{Tool: "file.write",
		Ops: []Op{{Kind: OpWrite, Path: path, Data: []byte("small")}}})
	if err == nil {
		t.Fatal("expected verification failure")
	}
	if !strings.Contains(err.Error(), "rollback failed") {
		t.Fatalf("err = %v, want a rollback-failed wrapper", err)
	}
	m, lerr := snaps.Load(res.SnapshotID)
	if lerr != nil {
		t.Fatal(lerr)
	}
	if !m.NoRollback || m.Files[0].Stored != "" {
		t.Fatalf("manifest = %+v, want metadata-only", m.Files[0])
	}
	// The file is left as the failed write wrote it (1 byte): a metadata-only
	// snapshot must not pretend it restored 4MB+ of content.
	info, statErr := os.Stat(path)
	if statErr != nil || info.Size() != 1 {
		t.Fatalf("size = %v err=%v, want the untruncated-by-rollback 1 byte", info, statErr)
	}
}
