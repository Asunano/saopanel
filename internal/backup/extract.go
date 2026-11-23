package backup

// Staging one archive. The archive is opened and verified before the panel
// swaps a single byte; a corrupt or truncated archive leaves the live site
// untouched.

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// StageArchive extracts and validates one archive into a fresh directory.
func StageArchive(ctx context.Context, req StageRequest) (Staged, error) {
	if err := absolute("archive", req.Archive); err != nil {
		return Staged{}, err
	}
	if err := prepareStageDir(req.Dir); err != nil {
		return Staged{}, err
	}
	f, err := os.Open(req.Archive)
	if err != nil {
		return Staged{}, err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return Staged{}, fmt.Errorf("open gzip: %w", err)
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	manifest, err := readArchiveManifest(tr)
	if err != nil {
		return Staged{}, err
	}
	if req.ExpectedSiteID != "" && manifest.SiteID != req.ExpectedSiteID {
		return Staged{}, fmt.Errorf("backup belongs to site %s, not %s", manifest.SiteID, req.ExpectedSiteID)
	}
	conf, err := extractArchive(ctx, tr, req.Dir, manifest)
	if err != nil {
		return Staged{}, err
	}
	if err := verifyStaged(ctx, req.Dir, conf, manifest); err != nil {
		return Staged{}, err
	}
	return Staged{
		Dir: req.Dir, RootDir: filepath.Join(req.Dir, "www"),
		ConfPath: filepath.Join(req.Dir, "site.conf"), Conf: conf,
		Manifest: manifest, Files: manifest.FilesCount, Bytes: manifest.Bytes,
		ArchiveID: req.Archive,
	}, nil
}

func prepareStageDir(dir string) error {
	if dir == "" || filepath.Clean(dir) == "/" || strings.Contains(dir, "..") {
		return fmt.Errorf("backup: staging directory is not a safe name")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create staging dir: %w", err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	if len(entries) != 0 {
		return fmt.Errorf("backup: staging directory %s is not empty", dir)
	}
	return nil
}

func readArchiveManifest(tr *tar.Reader) (Manifest, error) {
	head, err := tr.Next()
	if err != nil {
		return Manifest{}, fmt.Errorf("read manifest header: %w", err)
	}
	if head.Name != "manifest.json" || !head.FileInfo().Mode().IsRegular() {
		return Manifest{}, fmt.Errorf("backup: first entry is %q, want manifest.json", head.Name)
	}
	if head.Size < 0 || head.Size > 4<<20 {
		return Manifest{}, fmt.Errorf("backup: manifest is too large")
	}
	raw, err := io.ReadAll(io.LimitReader(tr, head.Size))
	if err != nil {
		return Manifest{}, fmt.Errorf("read manifest: %w", err)
	}
	var manifest Manifest
	if err := json.Unmarshal(raw, &manifest); err != nil {
		return Manifest{}, fmt.Errorf("parse manifest: %w", err)
	}
	return manifest, manifest.Validate()
}

func extractArchive(ctx context.Context, tr *tar.Reader, dir string, manifest Manifest) (string, error) {
	confPath := filepath.Join(dir, "site.conf")
	seen := map[string]bool{}
	var conf string
	var extractedBytes, extractedFiles int64
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return "", fmt.Errorf("read archive: %w", err)
		}
		if err := ctx.Err(); err != nil {
			return "", err
		}
		name := cleanArchiveName(h.Name)
		if name == "" || seen[name] {
			return "", fmt.Errorf("backup: invalid or duplicate entry %q", h.Name)
		}
		seen[name] = true
		if name == "site.conf" {
			conf, err = extractConf(tr, h, confPath)
			if err != nil {
				return "", err
			}
			continue
		}
		if name != "www" && !strings.HasPrefix(name, "www/") {
			return "", fmt.Errorf("backup: unexpected entry %q", h.Name)
		}
		if h.Typeflag == tar.TypeReg {
			if h.Size < 0 || extractedBytes+h.Size > manifest.Bytes {
				return "", fmt.Errorf("backup: extracted files exceed the manifest size")
			}
			extractedBytes += h.Size
			extractedFiles++
		}
		if err := extractEntry(dir, name, h, tr); err != nil {
			return "", err
		}
	}
	if extractedBytes != manifest.Bytes || extractedFiles != manifest.FilesCount {
		return "", fmt.Errorf("backup: extracted file count/size does not match manifest")
	}
	return conf, nil
}

func extractConf(tr *tar.Reader, h *tar.Header, path string) (string, error) {
	if h.Size < 0 || h.Size > 256<<10 {
		return "", fmt.Errorf("backup: site.conf is too large")
	}
	data, err := io.ReadAll(io.LimitReader(tr, h.Size))
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return "", err
	}
	return string(data), nil
}

func verifyStaged(ctx context.Context, dir, conf string, manifest Manifest) error {
	if fileSHA([]byte(conf)) != manifest.ConfigSHA256 {
		return fmt.Errorf("backup: site.conf digest does not match manifest")
	}
	root := filepath.Join(dir, "www")
	if info, err := os.Stat(root); err != nil || !info.IsDir() {
		return fmt.Errorf("backup: archive has no www directory")
	}
	filesSHA, files, bytes, err := hashTree(ctx, root)
	if err != nil {
		return err
	}
	if filesSHA != manifest.FilesSHA256 || files != manifest.FilesCount || bytes != manifest.Bytes {
		return fmt.Errorf("backup: extracted tree does not match manifest")
	}
	return nil
}

func extractEntry(base, name string, h *tar.Header, r io.Reader) error {
	target := filepath.Join(base, filepath.FromSlash(name))
	if filepath.Clean(target) != target || !strings.HasPrefix(target, base+string(os.PathSeparator)) {
		return fmt.Errorf("backup: entry %q escapes staging", h.Name)
	}
	switch h.Typeflag {
	case tar.TypeDir:
		mode := os.FileMode(h.Mode).Perm()
		if mode == 0 {
			mode = 0o755
		}
		if err := os.MkdirAll(target, mode); err != nil {
			return err
		}
		return os.Chmod(target, mode)
	case tar.TypeReg:
		if h.Size < 0 {
			return fmt.Errorf("backup: negative size for %q", h.Name)
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		mode := os.FileMode(h.Mode).Perm()
		if mode == 0 {
			mode = 0o644
		}
		f, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_EXCL, mode)
		if err != nil {
			return err
		}
		_, copyErr := io.CopyN(f, r, h.Size)
		closeErr := f.Close()
		if copyErr != nil {
			return copyErr
		}
		return closeErr
	default:
		return fmt.Errorf("backup: entry %q is not a file or directory", h.Name)
	}
}
