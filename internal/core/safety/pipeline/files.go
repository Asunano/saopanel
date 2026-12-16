package pipeline

// Filesystem primitives. The orchestration lives in pipeline.go; this file is
// the only place that actually writes or deletes bytes.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// write streams to a temporary file in the target directory, hashes while
// copying, fsyncs and renames. The destination is therefore either the old
// file or the complete new one, never a half-written one.
func (p *Pipeline) write(ctx context.Context, op Op) (string, int64, error) {
	return writeStream(ctx, op.Path, op.Reader, op.Data, modeOf(op.Mode, 0o644))
}

// copyTree is the directory-capable copy. It refuses an existing destination:
// the caller that wants overwrite removes it in a prior op, so the no-clobber
// rule stays one explicit decision instead of an implicit merge.
func (p *Pipeline) copyTree(ctx context.Context, op Op) error {
	info, err := os.Lstat(op.Path)
	if err != nil {
		return err
	}
	if _, err := os.Lstat(op.Dest); err == nil {
		if !op.Overwrite {
			return fmt.Errorf("%w: destination already exists: %s", ErrBadOp, op.Dest)
		}
		if err := os.RemoveAll(op.Dest); err != nil {
			return err
		}
	}
	return copyTree(ctx, op.Path, op.Dest, info)
}

// move is OpMove plus the explicit overwrite decision. os.Rename replaces a
// file but refuses a non-empty directory, so removing first is what keeps the
// two cases one contract.
func (p *Pipeline) move(ctx context.Context, op Op) error {
	if op.Overwrite {
		if _, err := os.Lstat(op.Dest); err == nil {
			if err := os.RemoveAll(op.Dest); err != nil {
				return err
			}
		}
	}
	return movePath(ctx, op.Path, op.Dest)
}

func (p *Pipeline) copy(ctx context.Context, op Op) (string, int64, error) {
	in, err := os.Open(op.Path)
	if err != nil {
		return "", 0, err
	}
	defer in.Close()
	info, err := in.Stat()
	if err != nil {
		return "", 0, err
	}
	return writeStream(ctx, op.Dest, in, nil, info.Mode().Perm())
}

func writeStream(ctx context.Context, path string, r io.Reader, data []byte, mode os.FileMode) (string, int64, error) {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", 0, err
	}
	tmp, err := os.CreateTemp(dir, ".saopanel-*.tmp")
	if err != nil {
		return "", 0, err
	}
	name := tmp.Name()
	defer func() {
		tmp.Close()
		os.Remove(name) // no-op after a successful rename
	}()

	h := sha256.New()
	var n int64
	if data != nil {
		if _, err := tmp.Write(data); err != nil {
			return "", 0, err
		}
		h.Write(data)
		n = int64(len(data))
	} else {
		n, err = copyHashed(ctx, tmp, r, h)
		if err != nil {
			return "", 0, err
		}
	}
	sum := hex.EncodeToString(h.Sum(nil))
	if err := tmp.Chmod(mode); err != nil {
		return "", 0, err
	}
	if err := tmp.Sync(); err != nil {
		return "", 0, err
	}
	if err := tmp.Close(); err != nil {
		return "", 0, err
	}
	if err := os.Rename(name, path); err != nil {
		return "", 0, err
	}
	return sum, n, nil
}

// copyHashed streams r into dst while feeding h. It is the only copy loop in
// the pipeline, which is what keeps a 1GB upload at 256KB of memory.
func copyHashed(ctx context.Context, dst io.Writer, r io.Reader, h io.Writer) (int64, error) {
	buf := make([]byte, 256<<10)
	var n int64
	for {
		if err := ctx.Err(); err != nil {
			return n, err
		}
		read, rerr := r.Read(buf)
		if read > 0 {
			if _, err := dst.Write(buf[:read]); err != nil {
				return n, err
			}
			h.Write(buf[:read])
			n += int64(read)
		}
		if rerr == io.EOF {
			return n, nil
		}
		if rerr != nil {
			return n, rerr
		}
	}
}

// hashFile re-reads a file for post-write verification.
func hashFile(ctx context.Context, path string) (string, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	buf := make([]byte, 256<<10)
	var n int64
	for {
		if err := ctx.Err(); err != nil {
			return "", 0, err
		}
		r, rerr := f.Read(buf)
		if r > 0 {
			h.Write(buf[:r])
			n += int64(r)
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return "", 0, rerr
		}
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

func mustOpen(path string) io.Reader {
	f, err := os.Open(path)
	if err != nil {
		return errReader{err}
	}
	return f
}

type errReader struct{ err error }

func (e errReader) Read([]byte) (int, error) { return 0, e.err }

func modeOf(m, fallback os.FileMode) os.FileMode {
	if m == 0 {
		return fallback
	}
	return m.Perm()
}

// createdPath is the path a create operation produced, or "" for every kind
// that does not create one. OpChown keeps its own path: its owner is the
// operation itself, not an inherited default.
func createdPath(op Op) string {
	switch op.Kind {
	case OpWrite, OpMkdir:
		return op.Path
	case OpCopy, OpCopyTree, OpRestore:
		return op.Dest
	default:
		return ""
	}
}

// applyCreateOwner gives a newly created path the owner a caller asked it to
// inherit. Both fields negative means "leave the owner alone" — the endpoint
// does not inherit or the agent is not root. A non-root process cannot chown at
// all, so it skips instead of failing a write it is otherwise able to do.
func applyCreateOwner(path string, op Op) error {
	if path == "" || (op.UID < 0 && op.GID < 0) || os.Geteuid() != 0 {
		return nil
	}
	return restoreOwner(path, op.UID, op.GID)
}
