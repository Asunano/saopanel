package jobs

// A log task deletes files older than N days inside one of the panel's allowed
// log roots. It never follows a symlink and never scans outside the roots it was
// handed, because the thing it does is irreversible.

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	cronpkg "saopanel/internal/cron"
	"saopanel/pkg/protocol"
)

// logDeleteCap bounds one run. A wrong pattern on a huge tree should not turn a
// scheduled task into a ten-minute delete storm; the next run continues.
const logDeleteCap = 10000

func runLogTask(ctx context.Context, c protocol.CronTask, rep ReportFunc, logw io.Writer) error {
	if len(c.LogRoots) == 0 {
		return fmt.Errorf("log_cleanup: the panel sent no allowed roots")
	}
	p, err := cronpkg.NormalizeLogParams(c, c.LogRoots)
	if err != nil {
		return fmt.Errorf("log_cleanup: %w", err)
	}
	info, err := os.Lstat(p.Path)
	if err != nil {
		return fmt.Errorf("log_cleanup: %w", err)
	}
	if !info.IsDir() {
		return fmt.Errorf("log_cleanup: path must be a directory")
	}
	cutoff := time.Now().AddDate(0, 0, -p.OlderThanDays)
	result, err := cleanLogDir(ctx, p.Path, p.Pattern, cutoff, p.Recursive, p.DryRun, rep, logw)
	if err != nil {
		return fmt.Errorf("log_cleanup: %w", err)
	}
	outcome := "deleted"
	if p.DryRun {
		outcome = "would delete"
	}
	fmt.Fprintf(logw, "%s %d files, %d bytes older than %d days\n",
		outcome, result.Files, result.Bytes, p.OlderThanDays)
	rep(100, fmt.Sprintf("%s %d files (%d bytes)", outcome, result.Files, result.Bytes))
	return nil
}

type logCleanup struct {
	Files int
	Bytes int64
}

func cleanLogDir(ctx context.Context, root, pattern string, cutoff time.Time,
	recursive, dry bool, rep ReportFunc, logw io.Writer) (logCleanup, error) {
	var out logCleanup
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if d.IsDir() {
			if path == root {
				return nil
			}
			if !recursive {
				return filepath.SkipDir
			}
			return nil
		}
		if out.Files >= logDeleteCap {
			return filepath.SkipAll
		}
		return cleanOne(path, d, pattern, cutoff, dry, &out, rep, logw)
	})
	return out, err
}

func cleanOne(path string, d os.DirEntry, pattern string, cutoff time.Time,
	dry bool, out *logCleanup, rep ReportFunc, logw io.Writer) error {
	if d.Type()&os.ModeSymlink != 0 {
		return nil
	}
	matched, err := filepath.Match(pattern, d.Name())
	if err != nil || !matched {
		return err
	}
	info, err := d.Info()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || !info.ModTime().Before(cutoff) {
		return nil
	}
	if !dry {
		if err := os.Remove(path); err != nil {
			return err
		}
	}
	out.Files++
	out.Bytes += info.Size()
	if out.Files%200 == 0 {
		rep(50, fmt.Sprintf("processed %d files", out.Files))
	}
	if out.Files <= 100 {
		action := "deleted"
		if dry {
			action = "would delete"
		}
		fmt.Fprintf(logw, "%s %s (%d bytes)\n", action, path, info.Size())
	}
	return nil
}
