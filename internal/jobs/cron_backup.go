package jobs

// A backup task archives one directory into a destination and keeps the newest
// N archives. It is deliberately a plain tar.gz: the artifact is inspectable,
// restorable with tar, and does not depend on the database or the site module.

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"time"

	cronpkg "saopanel/internal/cron"
	"saopanel/pkg/protocol"
)

func runBackupTask(ctx context.Context, c protocol.CronTask, rep ReportFunc, logw io.Writer) error {
	p, err := cronpkg.NormalizeParams(c)
	if err != nil {
		return fmt.Errorf("backup: %w", err)
	}
	info, err := os.Stat(p.Source)
	if err != nil {
		return fmt.Errorf("backup: source: %w", err)
	}
	if !info.IsDir() {
		return fmt.Errorf("backup: source must be a directory")
	}
	if err := os.MkdirAll(p.Dest, 0o700); err != nil {
		return fmt.Errorf("backup: destination: %w", err)
	}
	stamp := time.Now().UTC().Format("20060102T150405Z")
	archive := filepath.Join(p.Dest, fmt.Sprintf("%s-%s.tar.gz", p.Prefix, stamp))
	tmp := archive + ".part"
	files, err := writeArchive(ctx, p.Source, tmp, logw)
	if err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("backup: %w", err)
	}
	if err := os.Rename(tmp, archive); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("backup: publishing archive: %w", err)
	}
	fmt.Fprintf(logw, "archive %s (%d files)\n", archive, files)
	rep(90, "archive written")
	pruned, err := pruneArchives(p.Dest, p.Prefix, p.Keep, logw)
	if err != nil {
		return fmt.Errorf("backup: retention: %w", err)
	}
	rep(100, fmt.Sprintf("%d files archived, %d old archives removed", files, pruned))
	return nil
}

// writeArchive writes to a temporary file; the caller renames it only after a
// complete, closed archive exists. A crash leaves a .part, never a half archive
// that retention would count as a good backup.
func writeArchive(ctx context.Context, src, tmp string, logw io.Writer) (int, error) {
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return 0, err
	}
	gz, err := gzip.NewWriterLevel(f, gzip.BestSpeed)
	if err != nil {
		f.Close()
		return 0, err
	}
	tw := tar.NewWriter(gz)
	files, walkErr := walkIntoArchive(ctx, src, tw, logw)
	closeErr := tw.Close()
	if closeErr == nil {
		closeErr = gz.Close()
	}
	if err := f.Close(); closeErr == nil {
		closeErr = err
	}
	if walkErr != nil {
		return files, walkErr
	}
	return files, closeErr
}

func walkIntoArchive(ctx context.Context, src string, tw *tar.Writer, logw io.Writer) (int, error) {
	files := 0
	err := filepath.WalkDir(src, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		rel, err := filepath.Rel(src, path)
		if err != nil || rel == "." {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		// A symlink is recorded as nothing: following it can copy a file from
		// outside the tree, and a link header needs a decision this task does
		// not have.
		if info.Mode()&os.ModeSymlink != 0 {
			return nil
		}
		hdr, err := tar.FileInfoHeader(info, "")
		if err != nil {
			return err
		}
		hdr.Name = filepath.ToSlash(rel)
		if d.IsDir() {
			hdr.Name += "/"
		}
		if err := tw.WriteHeader(hdr); err != nil {
			return err
		}
		if d.IsDir() || !info.Mode().IsRegular() {
			return nil
		}
		if err := copyRegular(path, tw); err != nil {
			return err
		}
		files++
		if files%200 == 0 {
			fmt.Fprintf(logw, "archived %d files\n", files)
		}
		return nil
	})
	return files, err
}

func copyRegular(path string, w io.Writer) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(w, f)
	closeErr := f.Close()
	if copyErr != nil {
		return copyErr
	}
	return closeErr
}

// pruneArchives removes the oldest archives that match this task's own naming
// pattern. Anything else in the directory is left alone: a shared destination
// is not a licence to delete a stranger's file.
func pruneArchives(dest, prefix string, keep int, logw io.Writer) (int, error) {
	entries, err := os.ReadDir(dest)
	if err != nil {
		return 0, err
	}
	pattern := regexp.MustCompile(`^` + regexp.QuoteMeta(prefix) + `-\d{8}T\d{6}Z\.tar\.gz$`)
	names := make([]string, 0, 8)
	for _, entry := range entries {
		if !entry.IsDir() && pattern.MatchString(entry.Name()) {
			names = append(names, entry.Name())
		}
	}
	sort.Strings(names)
	if len(names) <= keep {
		return 0, nil
	}
	removed := 0
	for _, name := range names[:len(names)-keep] {
		if err := os.Remove(filepath.Join(dest, name)); err != nil {
			return removed, err
		}
		fmt.Fprintf(logw, "removed old archive %s\n", name)
		removed++
	}
	return removed, nil
}
