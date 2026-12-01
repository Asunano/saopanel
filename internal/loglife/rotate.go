package loglife

import (
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"saopanel/internal/config"
)

// Run performs one rotation pass. It is safe to call from the scheduler and
// from the manual endpoint; a second call returns ErrBusy immediately.
func (m *Manager) Run(ctx context.Context) (report Report, err error) {
	m.mu.Lock()
	if m.running {
		m.mu.Unlock()
		return Report{}, ErrBusy
	}
	m.running = true
	policy := clonePolicy(m.policy)
	m.mu.Unlock()

	report = Report{StartedAt: m.now(), Dirs: []DirReport{}}
	defer func() {
		report.FinishedAt = m.now()
		m.mu.Lock()
		m.running = false
		m.lastRun = report.FinishedAt
		m.lastReport = &report
		if report.Errors > 0 {
			m.lastError = fmt.Sprintf("%d file(s) failed", report.Errors)
		} else {
			m.lastError = ""
		}
		m.mu.Unlock()
	}()

	if !policy.Enabled {
		report.Disabled = true
		m.log.Info("log lifecycle disabled; run skipped")
		return report, nil
	}
	for _, dir := range policy.Dirs {
		if err := ctx.Err(); err != nil {
			return report, err
		}
		dr := m.rotateDir(dir, policy, report.StartedAt)
		report.Dirs = append(report.Dirs, dr)
		report.Rotated += len(dr.Rotated)
		report.Compressed += dr.Compressed
		report.Deleted += len(dr.Deleted)
		report.Errors += len(dr.Errors)
	}
	m.log.Info("log lifecycle run",
		"rotated", report.Rotated, "compressed", report.Compressed,
		"deleted", report.Deleted, "errors", report.Errors)
	return report, nil
}

// rotateDir resolves one configured directory and walks it without following
// symbolic links. A directory that has escaped its allowed root is reported,
// never silently skipped. Retention runs for every log base seen in the walk,
// not only for the files rotated in this pass: an idle active log must still
// have its stale archives pruned.
func (m *Manager) rotateDir(dir string, policy configPolicy, now time.Time) DirReport {
	out := DirReport{Dir: dir}
	resolved, err := m.resolveDir(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return out
		}
		out.Errors = append(out.Errors, err.Error())
		return out
	}
	bases := map[string]struct{}{}
	err = filepath.WalkDir(resolved, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			out.Errors = append(out.Errors, err.Error())
			return nil
		}
		if d.IsDir() || d.Type()&os.ModeSymlink != 0 || !d.Type().IsRegular() {
			return nil
		}
		if base, ok := archiveBase(path, d.Name()); ok {
			bases[base] = struct{}{}
			return nil
		}
		if !strings.HasSuffix(d.Name(), ".log") {
			return nil
		}
		rotateOne(&out, bases, path, d, policy, now)
		return nil
	})
	if err != nil {
		out.Errors = append(out.Errors, err.Error())
	}
	deleted, pruneErrors := pruneAll(bases, policy, now)
	out.Deleted = append(out.Deleted, deleted...)
	out.Errors = append(out.Errors, pruneErrors...)
	return out
}

// rotateOne accounts for one active ".log" and rotates it when the policy
// matches. The base is registered before the size/date check so retention runs
// even when nothing is rotated this round.
func rotateOne(out *DirReport, bases map[string]struct{}, path string, d os.DirEntry, policy configPolicy, now time.Time) {
	bases[path] = struct{}{}
	out.Scanned++
	info, err := d.Info()
	if err != nil {
		out.Errors = append(out.Errors, err.Error())
		return
	}
	out.Bytes += info.Size()
	if !shouldRotate(info, policy, now) {
		return
	}
	archived, err := rotateFile(path, now, policy.Compress)
	if err != nil {
		out.Errors = append(out.Errors, fmt.Sprintf("%s: %v", path, err))
		return
	}
	out.Rotated = append(out.Rotated, path)
	if policy.Compress {
		out.Compressed++
	}
	_ = archived
}

// configPolicy is a local alias so rotate.go does not import config twice in
// every signature. It is deliberately the resolved struct, not the YAML shape.
type configPolicy = config.LogLifecycleSettings

func shouldRotate(info os.FileInfo, policy configPolicy, now time.Time) bool {
	if info.Size() <= 0 {
		return false
	}
	if info.Size() >= int64(policy.MaxSizeMB)<<20 {
		return true
	}
	y, mo, d := info.ModTime().Date()
	ny, nmo, nd := now.Date()
	return y != ny || mo != nmo || d != nd
}

// rotateFile copies the current bytes to a timestamped sibling and truncates
// the original in place. copytruncate, not rename+create, is deliberate: nginx
// and php-fpm hold an open descriptor, and a rename would leave them writing to
// an unlinked inode (the error log would silently disappear). The panel has no
// privilege to signal those processes, so preserving the descriptor is the only
// safe in-process strategy. The system logrotate fallback uses the same mode.
func rotateFile(path string, now time.Time, compress bool) (string, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("not a regular file")
	}
	in, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return "", err
	}
	defer in.Close()
	archive := uniqueName(path + "." + now.Format("20060102-150405"))
	out, err := os.OpenFile(archive, os.O_CREATE|os.O_WRONLY|os.O_EXCL, info.Mode().Perm())
	if err != nil {
		return "", err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		_ = os.Remove(archive)
		return "", err
	}
	if err := out.Sync(); err != nil {
		out.Close()
		return archive, err
	}
	if err := out.Close(); err != nil {
		return archive, err
	}
	if err := in.Truncate(0); err != nil {
		return archive, err
	}
	if compress {
		if err := gzipFile(archive); err != nil {
			return archive, err
		}
		return archive + ".gz", nil
	}
	return archive, nil
}

func uniqueName(base string) string {
	if _, err := os.Lstat(base); errors.Is(err, os.ErrNotExist) {
		return base
	}
	for i := 1; i < 1000; i++ {
		name := fmt.Sprintf("%s.%d", base, i)
		if _, err := os.Lstat(name); errors.Is(err, os.ErrNotExist) {
			return name
		}
	}
	return base
}

// gzipFile streams the archive into a temporary .gz and renames it into place,
// then removes the uncompressed original. The gzip header is read back before
// the original is dropped.
func gzipFile(path string) error {
	src, err := os.Open(path)
	if err != nil {
		return err
	}
	tmp := path + ".gz.tmp"
	dst, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		src.Close()
		return err
	}
	zw := gzip.NewWriter(dst)
	if _, err := io.Copy(zw, src); err != nil {
		zw.Close()
		dst.Close()
		src.Close()
		os.Remove(tmp)
		return err
	}
	if err := src.Close(); err != nil {
		zw.Close()
		dst.Close()
		os.Remove(tmp)
		return err
	}
	if err := zw.Close(); err != nil {
		dst.Close()
		os.Remove(tmp)
		return err
	}
	if err := dst.Sync(); err != nil {
		dst.Close()
		os.Remove(tmp)
		return err
	}
	if err := dst.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := verifyGzip(tmp); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path+".gz"); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Remove(path); err != nil {
		return err
	}
	return nil
}

func verifyGzip(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	defer zr.Close()
	_, err = io.Copy(io.Discard, io.LimitReader(zr, 1<<10))
	return err
}

// resolveDir resolves a configured directory and proves it still sits under
// one of the manager's allowed roots. Symlinks are resolved, not trusted.
func (m *Manager) resolveDir(dir string) (string, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	resolved, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", fmt.Errorf("resolve %s: %w", dir, err)
	}
	for _, root := range m.allowed {
		rootAbs, err := filepath.Abs(root)
		if err != nil {
			continue
		}
		rootResolved, err := filepath.EvalSymlinks(rootAbs)
		if err != nil {
			continue
		}
		if resolved == rootResolved ||
			strings.HasPrefix(resolved, rootResolved+string(filepath.Separator)) {
			return resolved, nil
		}
	}
	return "", fmt.Errorf("%s resolves outside the allowed log roots", dir)
}
