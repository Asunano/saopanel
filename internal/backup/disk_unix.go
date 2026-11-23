//go:build !windows

package backup

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

// ErrDiskLow is returned when a backup must not start.
var ErrDiskLow = errors.New("insufficient disk for backup")

// CheckDisk enforces the design's two rules: free space must cover the
// estimate with 20% headroom, and a filesystem below 5% free refuses new work.
func CheckDisk(dir string, estimate int64) error {
	if estimate < 0 {
		return fmt.Errorf("backup: negative size estimate")
	}
	if estimate == 0 {
		estimate = 1
	}
	probe := nearestExisting(dir)
	var st syscall.Statfs_t
	if err := syscall.Statfs(probe, &st); err != nil {
		return fmt.Errorf("statfs %s: %w", probe, err)
	}
	free := int64(st.Bavail) * int64(st.Bsize)
	total := int64(st.Blocks) * int64(st.Bsize)
	need := estimate + estimate/5
	if free < need {
		return fmt.Errorf("%w: free=%d need=%d", ErrDiskLow, free, need)
	}
	if total > 0 && free*20 < total {
		return fmt.Errorf("%w: free=%d is below 5%% of %d", ErrDiskLow, free, total)
	}
	return nil
}

func nearestExisting(dir string) string {
	for {
		if _, err := os.Stat(dir); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "."
		}
		dir = parent
	}
}
