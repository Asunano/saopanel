package backup

// Deterministic tree hashing and the small path/rate helpers shared by archive
// creation and extraction.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type treeEntry struct {
	path string
	rel  string
	info os.FileInfo
}

// listTree walks a site root in lexical order. A missing root is an empty tree;
// a symlink or special file is refused, because silently dropping data is worse
// than a failed backup.
func listTree(root string) ([]treeEntry, error) {
	if root == "" {
		return nil, nil
	}
	info, err := os.Stat(root)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("%s is not a directory", root)
	}
	var out []treeEntry
	err = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("symlink %s is not supported", path)
		}
		if !info.IsDir() && !info.Mode().IsRegular() {
			return fmt.Errorf("%s is not a regular file or directory", path)
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		out = append(out, treeEntry{path: path, rel: filepath.ToSlash(rel), info: info})
		return nil
	})
	return out, err
}

// EstimateTree is the disk-guard estimator: a stat-only walk.
func EstimateTree(root string) (int64, error) {
	entries, err := listTree(root)
	if err != nil {
		return 0, err
	}
	var total int64
	for _, e := range entries {
		if !e.info.IsDir() {
			total += e.info.Size()
		}
	}
	return total, nil
}

// hashTree is the deterministic tree digest. Directory entries carry their
// mode; regular files carry mode, size and content.
func hashTree(ctx context.Context, root string) (string, int64, int64, error) {
	entries, err := listTree(root)
	if err != nil {
		return "", 0, 0, err
	}
	h := sha256.New()
	var files, bytes int64
	if len(entries) == 0 {
		fmt.Fprintf(h, "d\x00.\x000755\x00")
		return hex.EncodeToString(h.Sum(nil)), 0, 0, nil
	}
	for _, e := range entries {
		if err := ctx.Err(); err != nil {
			return "", 0, 0, err
		}
		if e.info.IsDir() {
			fmt.Fprintf(h, "d\x00%s\x00%04o\x00", e.rel, dirPerm(e.info.Mode()))
			continue
		}
		n, err := hashContent(ctx, h, e)
		if err != nil {
			return "", 0, 0, err
		}
		files++
		bytes += n
	}
	return hex.EncodeToString(h.Sum(nil)), files, bytes, nil
}

func hashContent(ctx context.Context, h io.Writer, e treeEntry) (int64, error) {
	fmt.Fprintf(h, "f\x00%s\x00%04o\x00%d\x00", e.rel, filePerm(e.info.Mode()), e.info.Size())
	f, err := os.Open(e.path)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	var total int64
	buf := make([]byte, 1<<20)
	for {
		if err := ctx.Err(); err != nil {
			return total, err
		}
		n, readErr := f.Read(buf)
		if n > 0 {
			if _, err := h.Write(buf[:n]); err != nil {
				return total, err
			}
			total += int64(n)
		}
		if readErr == io.EOF {
			return total, nil
		}
		if readErr != nil {
			return total, readErr
		}
	}
}

func filePerm(mode os.FileMode) os.FileMode {
	if p := mode.Perm(); p != 0 {
		return p
	}
	return 0o644
}

func dirPerm(mode os.FileMode) os.FileMode {
	if p := mode.Perm(); p != 0 {
		return p
	}
	return 0o755
}

// hashFile returns the size and sha256 of one file.
func hashFile(path string) (int64, string, error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, "", err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return 0, "", err
	}
	return n, hex.EncodeToString(h.Sum(nil)), nil
}

// FileDigest is the exported one-file digest used by modules that hand a dump
// to another module. The archive writer still uses the unexported helper.
func FileDigest(path string) (int64, string, error) {
	return hashFile(path)
}

func fileSHA(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func cleanArchiveName(name string) string {
	name = strings.ReplaceAll(name, "\\", "/")
	if name == "" || strings.HasPrefix(name, "/") || strings.Contains(name, "..") {
		return ""
	}
	clean := filepath.ToSlash(filepath.Clean(name))
	if clean == "." || strings.HasPrefix(clean, "../") {
		return ""
	}
	return strings.TrimSuffix(clean, "/")
}

func absolute(field, path string) error {
	if path == "" {
		return fmt.Errorf("backup: %s is required", field)
	}
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return fmt.Errorf("backup: %s must be a clean absolute path", field)
	}
	if strings.Contains(path, "..") {
		return fmt.Errorf("backup: %s must not contain ..", field)
	}
	return nil
}

// rateWriter paces writes to a byte rate. It is the 50MB/s cap from the design.
type rateWriter struct {
	w     io.Writer
	rate  int64
	start time.Time
	sent  int64
}

func (r *rateWriter) Write(p []byte) (int, error) {
	n, err := r.w.Write(p)
	r.sent += int64(n)
	want := time.Duration(float64(r.sent) / float64(r.rate) * float64(time.Second))
	if delay := want - time.Since(r.start); delay > 0 {
		time.Sleep(delay)
	}
	return n, err
}
