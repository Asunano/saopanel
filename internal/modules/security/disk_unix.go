//go:build !windows

package security

import (
	"math"
	"os"
	"path/filepath"
	"syscall"
)

// diskUsage reads the filesystem that holds path. A missing data directory is
// walked up to its nearest existing parent: the panel may legitimately start
// before all slots are created, and "unknown" is more useful than a hard error.
func diskUsage(path string) DiskStatus {
	probe := existingDir(path)
	var stat syscall.Statfs_t
	if err := syscall.Statfs(probe, &stat); err != nil {
		return DiskStatus{Available: false, Path: probe, Reason: err.Error()}
	}
	block := uint64(stat.Bsize)
	total := stat.Blocks * block
	free := stat.Bfree * block
	used := total - free
	pct := 0.0
	if total > 0 {
		pct = math.Round(float64(used)/float64(total)*1000) / 10
	}
	return DiskStatus{
		Available: true, Path: probe, Total: total, Used: used, Free: free,
		UsedPct: pct, Severity: diskSeverity(pct),
	}
}

func existingDir(path string) string {
	if path == "" {
		return "/"
	}
	probe := filepath.Clean(path)
	for i := 0; i < 16; i++ {
		if info, err := os.Stat(probe); err == nil && info.IsDir() {
			return probe
		}
		parent := filepath.Dir(probe)
		if parent == probe {
			break
		}
		probe = parent
	}
	return "/"
}

func diskSeverity(pct float64) string {
	switch {
	case pct >= 95:
		return SeverityHigh
	case pct >= 85:
		return SeverityMedium
	case pct >= 75:
		return SeverityLow
	default:
		return SeverityInfo
	}
}
