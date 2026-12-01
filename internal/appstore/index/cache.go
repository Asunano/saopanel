package index

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const currentFile = "current.json"

func (m *Manager) loadCache() (string, cacheMeta, error) {
	raw, err := readFileLimited(filepath.Join(m.cfg.cacheDir, currentFile), 64<<10)
	if err != nil {
		return "", cacheMeta{}, err
	}
	var meta cacheMeta
	if err := json.Unmarshal(raw, &meta); err != nil {
		return "", cacheMeta{}, err
	}
	if !validGeneration(meta.Generation) {
		return "", cacheMeta{}, errors.New("cached generation name is invalid")
	}
	dir := filepath.Join(m.cfg.cacheDir, "generations", meta.Generation)
	indexBytes, err := readFileLimited(filepath.Join(dir, FileName), MaxIndexBytes)
	if err != nil {
		return "", cacheMeta{}, err
	}
	sigBytes, err := readFileLimited(filepath.Join(dir, SignatureName), MaxSignatureBytes)
	if err != nil {
		return "", cacheMeta{}, err
	}
	if err := verifySignature(m.cfg.key, indexBytes, sigBytes); err != nil {
		return "", cacheMeta{}, err
	}
	idx, err := parseIndex(indexBytes)
	if err != nil {
		return "", cacheMeta{}, err
	}
	manifests := filepath.Join(dir, "manifests")
	for _, app := range idx.Apps {
		if err := validateCachedManifest(manifests, app); err != nil {
			return "", cacheMeta{}, err
		}
	}
	if meta.Count != len(idx.Apps) {
		return "", cacheMeta{}, errors.New("cached app count does not match its index")
	}
	refreshed, err := cacheTime(meta.RefreshedAt)
	if err != nil {
		return "", cacheMeta{}, err
	}
	meta.GeneratedAt = idx.GeneratedAt.UTC().Format(time.RFC3339)
	meta.RefreshedAt = refreshed
	return manifests, meta, nil
}

func validateCachedManifest(dir string, app App) error {
	file := filepath.Join(dir, app.Manifest)
	if err := withinDir(dir, file); err != nil {
		return err
	}
	raw, err := readFileLimited(file, MaxManifestBytes)
	if err != nil {
		return err
	}
	if sha256Hex(raw) != app.SHA256 {
		return fmt.Errorf("cached manifest %s does not match its checksum", app.Manifest)
	}
	if _, err := validateManifestFile(file, app.ID); err != nil {
		return fmt.Errorf("cached manifest %s is invalid: %w", app.Manifest, err)
	}
	return nil
}

func (m *Manager) stageGeneration(ctx context.Context, idx Index, indexBytes, sigBytes []byte,
	base *url.URL) (cacheMeta, string, error) {
	gen, err := newGeneration()
	if err != nil {
		return cacheMeta{}, "", coded(CodeCacheWriteFailed, "cannot name a cache generation", err)
	}
	if err := os.MkdirAll(m.cfg.cacheDir, 0o700); err != nil {
		return cacheMeta{}, "", coded(CodeCacheWriteFailed, "cannot create the cache directory", err)
	}
	staging, err := os.MkdirTemp(m.cfg.cacheDir, ".staging-")
	if err != nil {
		return cacheMeta{}, "", coded(CodeCacheWriteFailed, "cannot create a staging directory", err)
	}
	keep := false
	defer func() {
		if !keep {
			_ = os.RemoveAll(staging)
		}
	}()
	if err := os.Chmod(staging, 0o700); err != nil {
		return cacheMeta{}, "", coded(CodeCacheWriteFailed, "cannot secure the staging directory", err)
	}
	manifests := filepath.Join(staging, "manifests")
	if err := os.Mkdir(manifests, 0o700); err != nil {
		return cacheMeta{}, "", coded(CodeCacheWriteFailed, "cannot create the manifest directory", err)
	}
	if err := writeFile(filepath.Join(staging, FileName), indexBytes); err != nil {
		return cacheMeta{}, "", coded(CodeCacheWriteFailed, "cannot cache the index", err)
	}
	if err := writeFile(filepath.Join(staging, SignatureName), sigBytes); err != nil {
		return cacheMeta{}, "", coded(CodeCacheWriteFailed, "cannot cache the index signature", err)
	}
	if err := m.downloadManifests(ctx, idx, base, manifests); err != nil {
		return cacheMeta{}, "", err
	}
	now := m.now().UTC()
	meta := cacheMeta{
		Generation: gen, Source: m.cfg.source,
		GeneratedAt: idx.GeneratedAt.UTC().Format(time.RFC3339),
		RefreshedAt: now.Format(time.RFC3339), Count: len(idx.Apps),
	}
	if err := writeJSONFile(filepath.Join(staging, "meta.json"), meta); err != nil {
		return cacheMeta{}, "", coded(CodeCacheWriteFailed, "cannot cache index metadata", err)
	}
	generations := filepath.Join(m.cfg.cacheDir, "generations")
	if err := os.MkdirAll(generations, 0o700); err != nil {
		return cacheMeta{}, "", coded(CodeCacheWriteFailed, "cannot create the generation directory", err)
	}
	final := filepath.Join(generations, gen)
	if err := os.Rename(staging, final); err != nil {
		return cacheMeta{}, "", coded(CodeCacheWriteFailed, "cannot publish the cache generation", err)
	}
	keep = true
	return meta, filepath.Join(final, "manifests"), nil
}

func (m *Manager) downloadManifests(ctx context.Context, idx Index, base *url.URL, dir string) error {
	for _, app := range idx.Apps {
		target := resolveManifestURL(base, app.Manifest)
		raw, _, err := m.fetch(ctx, target, MaxManifestBytes, CodeManifestDownload,
			"manifest "+app.Manifest+" download failed")
		if err != nil {
			return err
		}
		if sha256Hex(raw) != app.SHA256 {
			return coded(CodeManifestChecksum,
				"manifest "+app.Manifest+" does not match its checksum", nil)
		}
		path := filepath.Join(dir, app.Manifest)
		if err := writeFile(path, raw); err != nil {
			return coded(CodeCacheWriteFailed, "cannot cache manifest "+app.Manifest, err)
		}
		if _, err := validateManifestFile(path, app.ID); err != nil {
			return coded(CodeManifestInvalid, "manifest "+app.Manifest+" is invalid", err)
		}
	}
	return nil
}

func resolveManifestURL(base *url.URL, name string) *url.URL {
	out := *base
	dir := "/"
	if i := strings.LastIndex(base.Path, "/"); i >= 0 {
		dir = base.Path[:i+1]
	}
	out.Path = dir + name
	out.RawPath, out.Fragment, out.RawQuery = "", "", ""
	return &out
}

func (m *Manager) commitCurrent(meta cacheMeta) error {
	body, err := json.Marshal(meta)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(m.cfg.cacheDir, ".current-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	ok := false
	defer func() {
		_ = tmp.Close()
		if !ok {
			_ = os.RemoveAll(name)
		}
	}()
	if err := tmp.Chmod(0o600); err != nil {
		return err
	}
	if _, err := tmp.Write(body); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(name, filepath.Join(m.cfg.cacheDir, currentFile)); err != nil {
		return err
	}
	ok = true
	return nil
}

func readFileLimited(path string, max int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, max+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > max {
		return nil, errors.New("file is larger than the configured limit")
	}
	return b, nil
}

func writeFile(path string, raw []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(raw); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

func writeJSONFile(path string, value any) error {
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return writeFile(path, raw)
}

func withinDir(dir, file string) error {
	rel, err := filepath.Rel(dir, file)
	if err != nil {
		return err
	}
	if rel == "." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return errors.New("manifest path escapes the cache directory")
	}
	return nil
}

var generationPattern = regexp.MustCompile(`^g-[0-9A-Za-z._-]{1,80}$`)

func validGeneration(name string) bool { return generationPattern.MatchString(name) }

func newGeneration() (string, error) {
	var suffix [8]byte
	if _, err := rand.Read(suffix[:]); err != nil {
		return "", err
	}
	return "g-" + time.Now().UTC().Format("20060102T150405") + "-" +
		hex.EncodeToString(suffix[:]), nil
}
