package jobs

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

type rateWriter struct {
	ctx context.Context
	w   io.Writer
	lim *limiter
}

func (w *rateWriter) Write(p []byte) (int, error) {
	n, err := w.w.Write(p)
	if err != nil {
		return n, err
	}
	if w.lim != nil {
		if err := w.lim.wait(w.ctx, n); err != nil {
			return n, err
		}
	}
	return n, nil
}

type rateReader struct {
	ctx context.Context
	r   io.Reader
	lim *limiter
}

func (r *rateReader) Read(p []byte) (int, error) {
	n, err := r.r.Read(p)
	if n > 0 && r.lim != nil {
		if waitErr := r.lim.wait(r.ctx, n); waitErr != nil {
			return n, waitErr
		}
	}
	return n, err
}

func pruneDatabaseBackups(dir, prefix string, keep int) {
	if keep <= 0 {
		return
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	type file struct {
		path string
		mod  time.Time
	}
	var files []file
	for _, e := range entries {
		if e.IsDir() || !strings.HasPrefix(e.Name(), prefix) || strings.HasSuffix(e.Name(), ".tmp") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		files = append(files, file{path: filepath.Join(dir, e.Name()), mod: info.ModTime()})
	}
	sort.Slice(files, func(i, j int) bool { return files[i].mod.After(files[j].mod) })
	if len(files) <= keep {
		return
	}
	for _, f := range files[keep:] {
		_ = os.Remove(f.path)
	}
}

func fileSize(path string) int64 {
	if info, err := os.Stat(path); err == nil {
		return info.Size()
	}
	return 1 << 20
}

func noopReport(int, string) {}

func copyRestoreFile(ctx context.Context, src, dst string) error {
	info, err := os.Stat(src)
	if err != nil {
		return err
	}
	var copied int64
	return copyFile(ctx, src, dst, 0o600, noopReport, &copied, info.Size(), newLimiter(databaseRate))
}
