package database

import (
	"context"
	"os"
	"path/filepath"
	"time"

	bkp "saopanel/internal/backup"
	"saopanel/internal/jobs"
)

func (m *Module) watchLegacyBackup(ctx context.Context, id, name, archive, jobID string) {
	deadline := time.NewTimer(30 * time.Minute)
	defer deadline.Stop()
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	for {
		job, err := m.deps.Jobs.Get(ctx, jobID)
		if err == nil && job.Status.Terminal() {
			if job.Status == jobs.StatusSucceeded {
				m.uploadLegacyBackup(ctx, id, name, archive)
			}
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-deadline.C:
			return
		case <-tick.C:
		}
	}
}

func (m *Module) uploadLegacyBackup(ctx context.Context, id, name, archive string) {
	if m.deps.Remote == nil || !m.deps.Remote.AutoUpload {
		return
	}
	key, err := bkp.DatabaseLegacyRemoteKey(id, name)
	if err != nil {
		m.deps.Logger.Warn("database.backup_remote.key", "id", id, "backup", name, "err", err)
		return
	}
	_, sha, err := bkp.FileDigest(archive)
	if err != nil {
		return
	}
	upCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Minute)
	defer cancel()
	if _, err := m.deps.Remote.UploadFile(upCtx, archive, key); err != nil {
		_ = bkp.WriteRemoteMeta(archive, bkp.RemoteMeta{
			Provider: m.deps.Remote.Name(), Key: key, SHA256: sha,
			Error: clipDatabaseRemoteError(err),
		})
		m.deps.Logger.Warn("database.backup_remote.upload", "id", id, "backup", name, "err", err)
		return
	}
	_ = bkp.WriteRemoteMeta(archive, bkp.RemoteMeta{
		Provider: m.deps.Remote.Name(), Key: key, SHA256: sha, UploadedAt: time.Now().UTC(),
	})
	if _, err := m.deps.Remote.Prune(upCtx, "database/"); err != nil {
		m.deps.Logger.Warn("database.backup_remote.retention", "err", err)
	}
}

func (m *Module) ensureLegacyBackupLocal(ctx context.Context, id, name string) (string, error) {
	path, err := m.backupCandidate(id, name)
	if err != nil {
		return "", err
	}
	if info, err := os.Stat(path); err == nil {
		if info.Mode().IsRegular() {
			return path, nil
		}
		return "", coded(CodeBackupInvalid, "backup is not a regular file")
	} else if !os.IsNotExist(err) {
		return "", coded(CodeBackupInvalid, "cannot inspect the backup file")
	}
	meta, err := bkp.ReadRemoteMeta(path)
	if err != nil || meta.Key == "" || m.deps.Remote == nil {
		return "", coded(CodeBackupNotFound, "backup not found")
	}
	if meta.SHA256 == "" {
		return "", coded(CodeBackupInvalid, "remote database backup has no recorded digest")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return "", coded(CodeBackupInvalid, "cannot create the backup directory")
	}
	tmp := path + ".remote.tmp"
	_ = bkp.RemoveFiles(tmp)
	dlCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Minute)
	defer cancel()
	if _, err := m.deps.Remote.DownloadVerified(dlCtx, meta.Key, tmp, meta.SHA256); err != nil {
		return "", coded(CodeBackupInvalid, "remote database backup download failed")
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = bkp.RemoveFiles(tmp)
		return "", coded(CodeBackupInvalid, "cannot publish the downloaded backup")
	}
	return path, nil
}

func timePtr(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}
