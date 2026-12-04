package archive

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// Extract unpacks into a fresh, empty directory. Any unsafe entry aborts the
// whole job: a partially trusted archive is not worth a per-entry decision.
func Extract(ctx context.Context, r io.ReaderAt, size int64, format Format, dest string) (Stats, error) {
	if err := os.MkdirAll(dest, 0o755); err != nil {
		return Stats{}, err
	}
	q := &quota{}
	switch format {
	case FormatZip:
		return extractZip(ctx, r, size, dest, q)
	case FormatTarGz:
		return extractTarGz(ctx, r, size, dest, q)
	default:
		return Stats{}, fmt.Errorf("%w: %q", ErrFormat, format)
	}
}

func extractZip(ctx context.Context, r io.ReaderAt, size int64, dest string, q *quota) (Stats, error) {
	zr, err := zip.NewReader(r, size)
	if err != nil {
		return Stats{}, fmt.Errorf("archive: read zip: %w", err)
	}
	st := Stats{Format: string(FormatZip)}
	for _, f := range zr.File {
		if err := ctx.Err(); err != nil {
			return st, err
		}
		if err := q.addEntry(); err != nil {
			return st, err
		}
		rel, err := SafeRelative(f.Name)
		if err != nil {
			return st, err
		}
		if rel == "" {
			continue // the archive root entry
		}
		mode := f.Mode()
		if strings.HasSuffix(f.Name, "/") || f.FileInfo().IsDir() {
			if err := os.MkdirAll(joinRel(dest, rel), 0o755); err != nil {
				return st, err
			}
			st.Dirs++
			continue
		}
		if mode&os.ModeSymlink != 0 || (mode != 0 && !mode.IsRegular()) {
			return st, fmt.Errorf("%w: non-regular entry %q", ErrUnsafeEntry, f.Name)
		}
		rc, err := f.Open()
		if err != nil {
			return st, err
		}
		n, err := writeEntry(dest, rel, rc, int64(f.UncompressedSize64), mode)
		rc.Close()
		if err != nil {
			return st, err
		}
		st.Files++
		st.Bytes += n
		if err := q.addBytes(n); err != nil {
			return st, err
		}
	}
	return st, nil
}

func extractTarGz(ctx context.Context, r io.ReaderAt, size int64, dest string, q *quota) (Stats, error) {
	gz, err := gzip.NewReader(io.NewSectionReader(r, 0, size))
	if err != nil {
		return Stats{}, fmt.Errorf("archive: read gzip: %w", err)
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	st := Stats{Format: string(FormatTarGz)}
	for {
		if err := ctx.Err(); err != nil {
			return st, err
		}
		hdr, err := tr.Next()
		if err == io.EOF {
			return st, nil
		}
		if err != nil {
			return st, fmt.Errorf("archive: read tar: %w", err)
		}
		if err := q.addEntry(); err != nil {
			return st, err
		}
		rel, err := SafeRelative(hdr.Name)
		if err != nil {
			return st, err
		}
		if rel == "" {
			continue // the archive root entry
		}
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(joinRel(dest, rel), 0o755); err != nil {
				return st, err
			}
			st.Dirs++
		case tar.TypeReg, tar.TypeRegA:
			n, err := writeEntry(dest, rel, tr, hdr.Size, os.FileMode(hdr.Mode))
			if err != nil {
				return st, err
			}
			st.Files++
			st.Bytes += n
			if err := q.addBytes(n); err != nil {
				return st, err
			}
		default:
			return st, fmt.Errorf("%w: entry %q has type %q", ErrUnsafeEntry, hdr.Name, string(hdr.Typeflag))
		}
	}
}

// writeEntry streams one file while enforcing the per-file cap. The declared
// size is only a hint for zip/tar; the copied byte count is what is enforced.
func writeEntry(dest, rel string, r io.Reader, declared int64, mode os.FileMode) (int64, error) {
	if declared > MaxFileBytes {
		return 0, fmt.Errorf("%w: %s declares %d bytes", ErrLimit, rel, declared)
	}
	target := joinRel(dest, rel)
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return 0, err
	}
	perm := mode.Perm()
	if perm == 0 {
		perm = 0o644
	}
	out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, perm)
	if err != nil {
		return 0, err
	}
	n, err := io.Copy(out, io.LimitReader(r, MaxFileBytes+1))
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err == nil && n > MaxFileBytes {
		err = fmt.Errorf("%w: %s exceeds %d bytes", ErrLimit, rel, MaxFileBytes)
	}
	if err != nil {
		os.Remove(target)
		return n, err
	}
	return n, nil
}

func joinRel(dest, rel string) string {
	return filepath.Join(dest, filepath.FromSlash(rel))
}
