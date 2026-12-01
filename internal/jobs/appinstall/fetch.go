package appinstall

// Getting the bytes onto disk: mirror fallback, size and checksum, then an
// unpack that refuses anything that would escape the target directory.

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"saopanel/internal/appstore/manifest"
)

// fetch tries the canonical URL and every mirror in order. The size and the
// checksum are the ones of this host's artefact: a release that ships amd64 and
// arm64 has two different files, so one manifest can no longer carry one number.
func (i *Installer) fetch(ctx context.Context, app manifest.Manifest, dst string) error {
	art, ok := app.ArtefactFor(i.env.Arch())
	if !ok {
		return coded(CodeIncompatible, "this release has no artefact for "+i.env.Arch(), nil)
	}
	var lastErr error
	for _, url := range app.Sources(i.env.Arch()) {
		_ = os.Remove(dst)
		n, err := i.env.Fetch(ctx, url, dst, art.Size)
		if err != nil {
			i.log.Warn("download failed, trying next source", "url", url, "err", err)
			lastErr = err
			continue
		}
		if n != art.Size {
			lastErr = fmt.Errorf("got %d bytes, manifest says %d", n, art.Size)
			continue
		}
		sum, err := HashFile(dst)
		if err != nil {
			lastErr = err
			continue
		}
		if !strings.EqualFold(sum, art.SHA256) {
			return coded(CodeChecksum, "artefact checksum does not match the manifest", fmt.Errorf("sha256 %s, want %s", sum, art.SHA256))
		}
		return nil
	}
	return coded(CodeDownload, "no source could be downloaded", lastErr)
}

// unpack extracts a tarball, refusing absolute paths and .. escapes.
func (i *Installer) unpack(archive, dst string) error {
	f, err := os.Open(archive)
	if err != nil {
		return coded(CodeUnpack, "open archive", err)
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return coded(CodeUnpack, "archive is not gzip", err)
	}
	defer gz.Close()

	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return coded(CodeUnpack, "read archive", err)
		}
		clean := filepath.Clean(strings.TrimPrefix(h.Name, "./"))
		if clean == "." {
			continue
		}
		if strings.HasPrefix(clean, "..") || filepath.IsAbs(clean) {
			return coded(CodeUnpack, "archive entry escapes the target: "+h.Name, nil)
		}
		target := filepath.Join(dst, clean)
		switch h.Typeflag {
		case tar.TypeDir:
			if err := ensureAppTreeDir(target); err != nil {
				return coded(CodeUnpack, "mkdir "+clean, err)
			}
		case tar.TypeSymlink:
			// Symlinks inside the package are refused: a link could point the
			// service at a file outside its own tree.
			return coded(CodeUnpack, "archive contains a symlink: "+h.Name, nil)
		case tar.TypeReg:
			if err := unpackRegularFile(tr, target, clean, h); err != nil {
				return err
			}
		}
	}
	if err := ensureAppTreeDir(dst); err != nil {
		return coded(CodeUnpack, "mkdir "+dst, err)
	}
	return nil
}

func unpackRegularFile(tr *tar.Reader, target, clean string, h *tar.Header) error {
	if err := ensureAppTreeDir(filepath.Dir(target)); err != nil {
		return coded(CodeUnpack, "mkdir "+filepath.Dir(clean), err)
	}
	mode := os.FileMode(h.Mode & 0o777)
	if mode == 0 {
		mode = 0o644
	}
	out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return coded(CodeUnpack, "create "+clean, err)
	}
	if _, err := io.Copy(out, io.LimitReader(tr, h.Size)); err != nil {
		out.Close()
		return coded(CodeUnpack, "write "+clean, err)
	}
	out.Close()
	return nil
}
