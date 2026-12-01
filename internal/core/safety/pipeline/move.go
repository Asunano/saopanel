package pipeline

// Move primitives for the two panel-boundary operations: a user path moving
// into trash and a panel payload moving back into an allowlisted path. os.Rename
// is atomic on one filesystem; the copy fallback covers a data directory and a
// site root that live on different mounts.

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

func movePath(ctx context.Context, src, dst string) error {
	info, err := os.Lstat(src)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	renameErr := os.Rename(src, dst)
	if renameErr == nil {
		return nil
	}
	// Copy first and remove the source only after the whole tree landed: a
	// failure leaves the original intact instead of a half-moved directory.
	if err := copyTree(ctx, src, dst, info); err != nil {
		return fmt.Errorf("%w (copy fallback: %v)", renameErr, err)
	}
	return os.RemoveAll(src)
}

func copyTree(ctx context.Context, src, dst string, info os.FileInfo) error {
	switch {
	case info.Mode()&os.ModeSymlink != 0:
		link, err := os.Readlink(src)
		if err != nil {
			return err
		}
		return os.Symlink(link, dst)
	case info.IsDir():
		return copyDir(ctx, src, dst, info)
	case info.Mode().IsRegular():
		return copyFile(ctx, src, dst, info.Mode().Perm())
	default:
		return fmt.Errorf("unsupported file type %v", info.Mode())
	}
}

func copyDir(ctx context.Context, src, dst string, info os.FileInfo) error {
	if err := os.MkdirAll(dst, info.Mode().Perm()); err != nil {
		return err
	}
	entries, err := os.ReadDir(src)
	if err != nil {
		return err
	}
	for _, e := range entries {
		child, err := e.Info()
		if err != nil {
			return err
		}
		from := filepath.Join(src, e.Name())
		to := filepath.Join(dst, e.Name())
		if err := copyTree(ctx, from, to, child); err != nil {
			return err
		}
	}
	return nil
}

func copyFile(ctx context.Context, src, dst string, mode os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	_, err = copyHashed(ctx, out, in, io.Discard)
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(dst)
		return err
	}
	return nil
}
