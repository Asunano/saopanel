package archive

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
)

// Compress writes every source (files and directory trees) into one archive.
// Symlinks are skipped and counted: following them could archive a file the
// operator never selected, and refusing the whole job over a stray link is
// worse for a backup workflow.
func Compress(ctx context.Context, w io.Writer, format Format, sources []Source) (Stats, error) {
	if len(sources) == 0 {
		return Stats{}, fmt.Errorf("archive: no sources")
	}
	switch format {
	case FormatZip:
		return compressZip(ctx, w, sources)
	case FormatTarGz:
		return compressTarGz(ctx, w, sources)
	default:
		return Stats{}, fmt.Errorf("%w: %q", ErrFormat, format)
	}
}

func compressTarGz(ctx context.Context, w io.Writer, sources []Source) (Stats, error) {
	gw := gzip.NewWriter(w)
	tw := tar.NewWriter(gw)
	st := Stats{Format: string(FormatTarGz)}
	for _, src := range sources {
		if err := tarTree(ctx, tw, src, &st); err != nil {
			tw.Close()
			gw.Close()
			return st, err
		}
	}
	if err := tw.Close(); err != nil {
		return st, err
	}
	return st, gw.Close()
}

func tarTree(ctx context.Context, tw *tar.Writer, src Source, st *Stats) error {
	return filepath.WalkDir(src.Path, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		name, fi, err := archiveName(src, p, d)
		if err != nil || name == "" {
			return err
		}
		if fi.Mode()&os.ModeSymlink != 0 || !(fi.IsDir() || fi.Mode().IsRegular()) {
			st.Skipped++
			return nil
		}
		st.Entries++
		if st.Entries > MaxCompressEnt {
			return fmt.Errorf("%w: more than %d entries", ErrLimit, MaxCompressEnt)
		}
		if fi.IsDir() {
			st.Dirs++
			return tw.WriteHeader(&tar.Header{
				Name: name + "/", Typeflag: tar.TypeDir, Mode: int64(fi.Mode().Perm()), ModTime: fi.ModTime(),
			})
		}
		st.Files++
		st.Bytes += fi.Size()
		if err := tw.WriteHeader(&tar.Header{
			Name: name, Typeflag: tar.TypeReg, Mode: int64(fi.Mode().Perm()), Size: fi.Size(), ModTime: fi.ModTime(),
		}); err != nil {
			return err
		}
		return writeFileTo(tw, p)
	})
}

func compressZip(ctx context.Context, w io.Writer, sources []Source) (Stats, error) {
	zw := zip.NewWriter(w)
	st := Stats{Format: string(FormatZip)}
	for _, src := range sources {
		if err := zipTree(ctx, zw, src, &st); err != nil {
			zw.Close()
			return st, err
		}
	}
	return st, zw.Close()
}

func zipTree(ctx context.Context, zw *zip.Writer, src Source, st *Stats) error {
	return filepath.WalkDir(src.Path, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		name, fi, err := archiveName(src, p, d)
		if err != nil || name == "" {
			return err
		}
		if fi.Mode()&os.ModeSymlink != 0 || !(fi.IsDir() || fi.Mode().IsRegular()) {
			st.Skipped++
			return nil
		}
		st.Entries++
		if st.Entries > MaxCompressEnt {
			return fmt.Errorf("%w: more than %d entries", ErrLimit, MaxCompressEnt)
		}
		if fi.IsDir() {
			st.Dirs++
			hdr := &zip.FileHeader{Name: name + "/", Method: zip.Store, Modified: fi.ModTime()}
			hdr.SetMode(fi.Mode() | os.ModeDir)
			_, err := zw.CreateHeader(hdr)
			return err
		}
		st.Files++
		st.Bytes += fi.Size()
		hdr := &zip.FileHeader{Name: name, Method: zip.Deflate, Modified: fi.ModTime()}
		hdr.SetMode(fi.Mode())
		out, err := zw.CreateHeader(hdr)
		if err != nil {
			return err
		}
		return writeFileTo(out, p)
	})
}

func archiveName(src Source, p string, d os.DirEntry) (string, os.FileInfo, error) {
	fi, err := d.Info()
	if err != nil {
		return "", nil, err
	}
	rel, err := filepath.Rel(src.Path, p)
	if err != nil {
		return "", nil, err
	}
	if rel == "." {
		return src.Name, fi, nil
	}
	return path.Join(src.Name, filepath.ToSlash(rel)), fi, nil
}

func writeFileTo(w io.Writer, p string) error {
	f, err := os.Open(p)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = io.Copy(w, f)
	return err
}
