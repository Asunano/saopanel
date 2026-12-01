package jobs

// A site restore is staged by the root agent but the panel must read the
// database dumps to hand them to the database module. The dump directory is
// made group-readable by the panel account without exposing it to other local
// users. When the panel is already root (the container deployment) the lookup
// may not exist and the files are already readable.

import (
	"errors"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
)

func allowPanelDatabaseRead(staging string) error {
	account, err := user.Lookup(RunAsService)
	if err != nil {
		return nil
	}
	gid, err := strconv.Atoi(account.Gid)
	if err != nil {
		return nil
	}
	if err := os.Chown(staging, -1, gid); err != nil && !errors.Is(err, os.ErrPermission) {
		return err
	}
	if err := os.Chmod(staging, 0o710); err != nil {
		return err
	}
	dir := filepath.Join(staging, "databases")
	return filepath.WalkDir(dir, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if err := os.Chown(path, -1, gid); err != nil && !errors.Is(err, os.ErrPermission) {
			return err
		}
		if entry.IsDir() {
			return os.Chmod(path, 0o750)
		}
		return os.Chmod(path, 0o640)
	})
}
