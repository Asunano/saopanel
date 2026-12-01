package backup

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"saopanel/internal/storage"
)

// Remote is the backup package's adapter over storage.Provider. It owns the
// artifact naming convention and retention, while the provider owns transport.
type Remote struct {
	Provider      storage.Provider
	AutoUpload    bool
	RetentionDays int
	Keep          int
	MaxBytes      int64
	Now           func() time.Time
}

// NewRemote opens the configured provider. A disabled config returns (nil, nil)
// so callers keep local-only backups.
func NewRemote(cfg storage.Config) (*Remote, error) {
	p, err := storage.New(cfg)
	if err != nil || p == nil {
		return nil, err
	}
	return &Remote{
		Provider: p, AutoUpload: cfg.AutoUpload, RetentionDays: cfg.RetentionDays, Keep: cfg.Keep,
		MaxBytes: cfg.MaxBytes, Now: time.Now,
	}, nil
}

// Name is safe for logs and status; it never contains credentials.
func (r *Remote) Name() string {
	if r == nil || r.Provider == nil {
		return ""
	}
	return r.Provider.Name()
}

// UploadFile sends one local file. The caller keeps the local file on error.
func (r *Remote) UploadFile(ctx context.Context, path, key string) (storage.Object, error) {
	if r == nil || r.Provider == nil {
		return storage.Object{}, storage.ErrNotConfigured
	}
	if err := storage.ValidateKey(key); err != nil {
		return storage.Object{}, err
	}
	f, err := os.Open(path)
	if err != nil {
		return storage.Object{}, fmt.Errorf("backup: open remote upload: %w", err)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return storage.Object{}, fmt.Errorf("backup: remote upload is not a regular file")
	}
	if r.MaxBytes > 0 && info.Size() > r.MaxBytes {
		return storage.Object{}, storage.ErrTooLarge
	}
	if err := r.Provider.Put(ctx, key, f, info.Size()); err != nil {
		return storage.Object{}, err
	}
	return storage.Object{Key: key, Size: info.Size(), Modified: info.ModTime()}, nil
}

// UploadArtifact uploads the archive and its sidecar. A sidecar is optional for
// callers such as database dumps.
func (r *Remote) UploadArtifact(ctx context.Context, archive, key string) error {
	if _, err := r.UploadFile(ctx, archive, key); err != nil {
		return err
	}
	side := archive + SidecarSuffix
	if _, err := os.Stat(side); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	_, err := r.UploadFile(ctx, side, key+SidecarSuffix)
	return err
}

// DownloadVerified writes one object to dest and refuses a digest mismatch.
// The partial file is removed on every failure path.
func (r *Remote) DownloadVerified(ctx context.Context, key, dest, wantSHA string) (storage.Object, error) {
	if r == nil || r.Provider == nil {
		return storage.Object{}, storage.ErrNotConfigured
	}
	if err := storage.ValidateKey(key); err != nil {
		return storage.Object{}, err
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0o700); err != nil {
		return storage.Object{}, err
	}
	f, err := os.OpenFile(dest, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return storage.Object{}, fmt.Errorf("backup: create remote download: %w", err)
	}
	ok := false
	defer func() {
		_ = f.Close()
		if !ok {
			_ = os.Remove(dest)
		}
	}()
	if err := r.Provider.Get(ctx, key, f); err != nil {
		return storage.Object{}, err
	}
	if err := f.Sync(); err != nil {
		return storage.Object{}, err
	}
	if err := f.Close(); err != nil {
		return storage.Object{}, err
	}
	info, err := os.Stat(dest)
	if err != nil || !info.Mode().IsRegular() {
		return storage.Object{}, fmt.Errorf("backup: remote download is not a regular file")
	}
	if wantSHA != "" {
		_, got, err := FileDigest(dest)
		if err != nil {
			return storage.Object{}, err
		}
		if !strings.EqualFold(got, wantSHA) {
			return storage.Object{}, fmt.Errorf("backup: remote object sha256 mismatch")
		}
	}
	ok = true
	return storage.Object{Key: key, Size: info.Size(), Modified: info.ModTime()}, nil
}

// DeleteArtifact removes an archive and its sidecar. Missing objects are a
// successful delete, so a retry is safe.
func (r *Remote) DeleteArtifact(ctx context.Context, key string) error {
	if r == nil || r.Provider == nil {
		return storage.ErrNotConfigured
	}
	if err := storage.ValidateKey(key); err != nil {
		return err
	}
	err1 := ignoreNotFound(r.Provider.Delete(ctx, key))
	err2 := ignoreNotFound(r.Provider.Delete(ctx, key+SidecarSuffix))
	return errors.Join(err1, err2)
}

func ignoreNotFound(err error) error {
	if errors.Is(err, storage.ErrNotFound) {
		return nil
	}
	return err
}

// Prune removes only names produced by this panel. Foreign objects under the
// same prefix are deliberately left alone.
func (r *Remote) Prune(ctx context.Context, prefix string) ([]string, error) {
	if r == nil || r.Provider == nil {
		return nil, nil
	}
	if r.RetentionDays <= 0 && r.Keep <= 0 {
		return nil, nil
	}
	objects, err := r.Provider.List(ctx, prefix)
	if err != nil {
		return nil, err
	}
	candidates := make([]storage.Object, 0, len(objects))
	for _, obj := range objects {
		if IsPanelArtifact(obj.Key) && !strings.HasSuffix(obj.Key, SidecarSuffix) {
			candidates = append(candidates, obj)
		}
	}
	sort.Slice(candidates, func(i, j int) bool {
		return candidates[i].Modified.After(candidates[j].Modified)
	})
	now := time.Now().UTC()
	if r.Now != nil {
		now = r.Now().UTC()
	}
	cutoff := now.Add(-time.Duration(r.RetentionDays) * 24 * time.Hour)
	var deleted []string
	for i, obj := range candidates {
		remove := r.Keep > 0 && i >= r.Keep
		if !remove && r.RetentionDays > 0 && !obj.Modified.IsZero() && obj.Modified.Before(cutoff) {
			remove = true
		}
		if !remove {
			continue
		}
		if err := r.DeleteArtifact(ctx, obj.Key); err != nil {
			return deleted, err
		}
		deleted = append(deleted, obj.Key)
	}
	return deleted, nil
}

// TestConnection writes, reads and removes a small probe. It is used by the
// CLI and never prints credentials.
func (r *Remote) TestConnection(ctx context.Context, key string) error {
	if r == nil || r.Provider == nil {
		return storage.ErrNotConfigured
	}
	body := []byte("saopanel remote storage probe\n")
	if err := r.Provider.Put(ctx, key, strings.NewReader(string(body)), int64(len(body))); err != nil {
		return err
	}
	defer func() { _ = r.Provider.Delete(context.WithoutCancel(ctx), key) }()
	got := &strings.Builder{}
	if err := r.Provider.Get(ctx, key, got); err != nil {
		return err
	}
	if got.String() != string(body) {
		return fmt.Errorf("backup: remote storage probe content mismatch")
	}
	return nil
}
