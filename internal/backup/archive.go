package backup

// Creating one archive. Everything here streams: a site tree is never read into
// memory, and the rate limiter is applied to the bytes the archive writes.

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
	"time"
)

// SidecarSuffix is the manifest beside an archive. The archive is 0600; the
// sidecar is 0644 because it holds metadata only and the panel user needs it.
const SidecarSuffix = ".manifest.json"

// CreateArchive builds one archive atomically: the final path appears only
// after the gzip stream and the file are both closed and synced.
func CreateArchive(ctx context.Context, req CreateRequest) (CreateResult, error) {
	if req.BackupID == "" || req.SiteID == "" {
		return CreateResult{}, errors.New("backup: backup id and site id are required")
	}
	if err := absolute("archive", req.Archive); err != nil {
		return CreateResult{}, err
	}
	if req.Root != "" {
		if err := absolute("root", req.Root); err != nil {
			return CreateResult{}, err
		}
	}
	if req.CreatedAt.IsZero() {
		req.CreatedAt = time.Now().UTC()
	}
	if req.Node == "" {
		req.Node = "local"
	}
	manifest, err := buildManifest(ctx, req)
	if err != nil {
		return CreateResult{}, err
	}
	size, archiveSHA, err := writeArchive(ctx, req, manifest)
	if err != nil {
		return CreateResult{}, err
	}
	side := manifest
	side.ArchiveSHA256 = archiveSHA
	side.ArchiveBytes = size
	if err := WriteSidecar(req.Archive, side); err != nil {
		return CreateResult{}, err
	}
	return CreateResult{Manifest: manifest, Size: size, SHA256: archiveSHA}, nil
}

func buildManifest(ctx context.Context, req CreateRequest) (Manifest, error) {
	filesSHA, files, bytes, err := hashTree(ctx, req.Root)
	if err != nil {
		return Manifest{}, fmt.Errorf("hash site tree: %w", err)
	}
	databases, databaseBytes, err := databaseManifest(req.Databases, req.CreatedAt)
	if err != nil {
		return Manifest{}, err
	}
	manifest := Manifest{
		Format: FormatVersion, SiteID: req.SiteID, SiteName: req.SiteName,
		Domains: append([]string(nil), req.Domains...), Root: req.Root,
		Runtime: req.Runtime, Template: req.Template, TemplateVer: req.TemplateV,
		SiteJSON:     json.RawMessage(req.SiteJSON),
		ConfigSHA256: fileSHA([]byte(req.Conf)), FilesSHA256: filesSHA,
		FilesCount: files, Bytes: bytes, CreatedAt: req.CreatedAt.UTC(),
		Node: req.Node, Actor: req.Actor, Tool: req.Tool,
		DBIncluded: len(databases) > 0, Databases: databases, DatabaseBytes: databaseBytes,
	}
	return manifest, manifest.Validate()
}

func writeArchive(ctx context.Context, req CreateRequest, manifest Manifest) (int64, string, error) {
	if err := os.MkdirAll(filepath.Dir(req.Archive), 0o700); err != nil {
		return 0, "", fmt.Errorf("create backup dir: %w", err)
	}
	tmp := req.Archive + ".tmp"
	_ = os.Remove(tmp)
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o600)
	if err != nil {
		return 0, "", fmt.Errorf("create archive: %w", err)
	}
	published := false
	defer func() {
		_ = f.Close()
		if !published {
			_ = os.Remove(tmp)
		}
	}()
	if err := streamArchive(ctx, f, req, manifest); err != nil {
		return 0, "", err
	}
	if err := f.Sync(); err != nil {
		return 0, "", fmt.Errorf("sync archive: %w", err)
	}
	if err := f.Close(); err != nil {
		return 0, "", fmt.Errorf("close archive: %w", err)
	}
	if err := os.Rename(tmp, req.Archive); err != nil {
		return 0, "", fmt.Errorf("publish archive: %w", err)
	}
	published = true
	return hashFile(req.Archive)
}

func streamArchive(ctx context.Context, f io.Writer, req CreateRequest, manifest Manifest) error {
	w := f
	if req.Rate > 0 {
		w = &rateWriter{w: w, rate: req.Rate, start: time.Now()}
	}
	gz := gzip.NewWriter(w)
	tw := tar.NewWriter(gz)
	if err := writeManifest(tw, manifest); err != nil {
		return err
	}
	if err := writeBytes(tw, "site.conf", []byte(req.Conf), 0o644); err != nil {
		return err
	}
	if err := writeDatabaseDumps(ctx, tw, req.Databases, manifest.Databases); err != nil {
		return err
	}
	if err := writeTree(ctx, tw, req.Root); err != nil {
		return err
	}
	if err := tw.Close(); err != nil {
		return fmt.Errorf("close tar: %w", err)
	}
	if err := gz.Close(); err != nil {
		return fmt.Errorf("close gzip: %w", err)
	}
	return nil
}

// WriteSidecar writes the metadata beside the archive atomically.
func WriteSidecar(archive string, m Manifest) error {
	raw, err := json.Marshal(m)
	if err != nil {
		return err
	}
	path := archive + SidecarSuffix
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// ReadSidecar reads the metadata beside an archive.
func ReadSidecar(archive string) (Manifest, error) {
	raw, err := os.ReadFile(archive + SidecarSuffix)
	if err != nil {
		return Manifest{}, err
	}
	var m Manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return Manifest{}, err
	}
	return m, m.Validate()
}

// RemoveArtifact removes the archive and its sidecar. Missing files are the
// desired state, so a retried delete is idempotent.
func RemoveArtifact(archive string) error {
	if archive == "" {
		return nil
	}
	for _, p := range []string{archive, archive + SidecarSuffix} {
		if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}
