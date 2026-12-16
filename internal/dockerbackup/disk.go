package dockerbackup

// Disk guard: statfs, not a shelled-out df. The import decision is "no fixed
// product cap, but never fill the target filesystem", so every write path
// probes free space through this one function (tests replace it in Limits).

import (
	"os"
	"path/filepath"
	"syscall"
)

// DiskFree reports the bytes available to an unprivileged writer on the
// filesystem holding path. A missing path probes its nearest existing parent.
func DiskFree(path string) (int64, error) {
	probe := nearestExisting(path)
	var stat syscall.Statfs_t
	if err := syscall.Statfs(probe, &stat); err != nil {
		return 0, err
	}
	return int64(stat.Bavail) * int64(stat.Bsize), nil
}

func nearestExisting(path string) string {
	current := filepath.Clean(path)
	for {
		if _, err := os.Stat(current); err == nil {
			return current
		}
		parent := filepath.Dir(current)
		if parent == current {
			return current
		}
		current = parent
	}
}
