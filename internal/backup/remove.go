package backup

import (
	"errors"
	"os"
)

// RemoveFiles deletes the named files. Missing files are already in the
// desired state, so a retried cleanup is idempotent.
func RemoveFiles(paths ...string) error {
	for _, path := range paths {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

// RemoveEmptyDir removes one empty directory and ignores a missing path. It
// never recurses, and rejecting a non-directory keeps the helper's contract
// even if a caller passes the wrong kind of path.
func RemoveEmptyDir(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	if !info.IsDir() {
		return &os.PathError{Op: "remove empty directory", Path: path, Err: os.ErrInvalid}
	}
	return os.Remove(path)
}
