package backup

// Tar writing. The archive is built from the deterministic entry list, so the
// digest computed before the write and the bytes written cannot disagree.

import (
	"archive/tar"
	"context"
	"encoding/json"
	"io"
	"os"
	"time"
)

func writeManifest(tw *tar.Writer, m Manifest) error {
	raw, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	return writeBytes(tw, "manifest.json", raw, 0o644)
}

func writeBytes(tw *tar.Writer, name string, data []byte, mode int64) error {
	h := &tar.Header{Name: name, Mode: mode, Size: int64(len(data)),
		Typeflag: tar.TypeReg, ModTime: time.Now().UTC(), Format: tar.FormatPAX}
	if err := tw.WriteHeader(h); err != nil {
		return err
	}
	_, err := tw.Write(data)
	return err
}

// writeTree writes the site root under www/. An empty or missing root still
// gets a www/ directory, so extraction always has a tree to verify.
func writeTree(ctx context.Context, tw *tar.Writer, root string) error {
	entries, err := listTree(root)
	if err != nil {
		return err
	}
	if len(entries) == 0 {
		return writeDir(tw, "www", 0o755)
	}
	for _, e := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		name := "www"
		if e.rel != "." {
			name += "/" + e.rel
		}
		if err := writeEntry(ctx, tw, name, e); err != nil {
			return err
		}
	}
	return nil
}

func writeEntry(ctx context.Context, tw *tar.Writer, name string, e treeEntry) error {
	if e.info.IsDir() {
		return writeDir(tw, name, dirPerm(e.info.Mode()))
	}
	h := &tar.Header{Name: name, Mode: int64(filePerm(e.info.Mode())),
		Size: e.info.Size(), Typeflag: tar.TypeReg,
		ModTime: e.info.ModTime().UTC(), Format: tar.FormatPAX}
	if err := tw.WriteHeader(h); err != nil {
		return err
	}
	f, err := os.Open(e.path)
	if err != nil {
		return err
	}
	defer f.Close()
	buf := make([]byte, 1<<20)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, readErr := f.Read(buf)
		if n > 0 {
			if _, err := tw.Write(buf[:n]); err != nil {
				return err
			}
		}
		if readErr == io.EOF {
			return nil
		}
		if readErr != nil {
			return readErr
		}
	}
}

func writeDir(tw *tar.Writer, name string, mode os.FileMode) error {
	if mode == 0 {
		mode = 0o755
	}
	return tw.WriteHeader(&tar.Header{Name: name + "/", Mode: int64(mode),
		Typeflag: tar.TypeDir, ModTime: time.Now().UTC(), Format: tar.FormatPAX})
}
