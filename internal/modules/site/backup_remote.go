package site

import (
	"context"
	"os"
	"path/filepath"
	"time"

	"saopanel/internal/backup"
	sitemodel "saopanel/internal/site"
)

type remoteBackupCatalog interface {
	MarkBackupUploaded(ctx context.Context, id, provider, key string, now time.Time) error
	MarkBackupRemoteError(ctx context.Context, id, message string) error
}

// uploadBackupToRemote is best effort: a failed upload must never turn a valid
// local backup into a failed one. The catalog records the retry hint.
func (m *Module) uploadBackupToRemote(ctx context.Context, bs BackupStore,
	id, siteID, archive string) {
	if m.deps.Remote == nil || !m.deps.Remote.AutoUpload {
		return
	}
	catalog, ok := bs.(remoteBackupCatalog)
	if !ok {
		return
	}
	key, err := backup.SiteRemoteKey(siteID, id)
	if err != nil {
		m.log().Warn("site.backup.remote_key", "id", id, "err", err)
		return
	}
	upCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Minute)
	defer cancel()
	if err := m.deps.Remote.UploadArtifact(upCtx, archive, key); err != nil {
		_ = catalog.MarkBackupRemoteError(context.Background(), id, clipRemoteError(err))
		m.log().Warn("site.backup.remote_upload", "id", id, "provider", m.deps.Remote.Name(), "err", err)
		return
	}
	if err := catalog.MarkBackupUploaded(upCtx, id, m.deps.Remote.Name(), key, time.Now().UTC()); err != nil {
		m.log().Warn("site.backup.remote_mark", "id", id, "err", err)
	}
	if _, err := m.deps.Remote.Prune(upCtx, "site/"); err != nil {
		m.log().Warn("site.backup.remote_retention", "id", id, "err", err)
	}
}

func clipRemoteError(err error) string {
	if err == nil {
		return ""
	}
	msg := err.Error()
	if len(msg) > 500 {
		msg = msg[:500]
	}
	return msg
}

// ensureBackupLocal returns a usable local archive. When the local copy was
// rotated away it downloads the remote object into a temporary file and checks
// the recorded SHA256 before the existing restore job sees it.
func (m *Module) ensureBackupLocal(ctx context.Context, b sitemodel.Backup) (string, func(), error) {
	if info, err := os.Stat(b.Path); err == nil {
		if info.Mode().IsRegular() {
			return b.Path, func() {}, nil
		}
		return "", func() {}, coded(CodeBackupFailed, "the backup path is not a regular file")
	} else if !os.IsNotExist(err) {
		return "", func() {}, coded(CodeBackupFailed, "cannot inspect the backup file")
	}
	if m.deps.Remote == nil || b.RemoteKey == "" {
		return "", func() {}, coded(CodeBackupNotFound, "the local backup file is missing and no remote copy is recorded")
	}
	if b.SHA256 == "" {
		return "", func() {}, coded(CodeBackupFailed, "the remote backup has no recorded digest")
	}
	dest := filepath.Join(m.deps.BackupDir, ".remote-"+b.ID+".tar.gz")
	_ = backup.RemoveFiles(dest)
	dlCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Minute)
	defer cancel()
	if _, err := m.deps.Remote.DownloadVerified(dlCtx, b.RemoteKey, dest, b.SHA256); err != nil {
		return "", func() {}, coded(CodeBackupFailed, "remote backup download failed: "+err.Error())
	}
	cleanup := func() { _ = backup.RemoveFiles(dest) }
	return dest, cleanup, nil
}
