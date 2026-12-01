package database

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"

	bkp "saopanel/internal/backup"
)

func (m *Module) remoteLoop(ctx context.Context) {
	if err := m.SyncRemoteBackups(ctx); err != nil {
		m.deps.Logger.Warn("database.backup_remote.sync", "err", err)
	}
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := m.SyncRemoteBackups(ctx); err != nil {
				m.deps.Logger.Warn("database.backup_remote.sync", "err", err)
			}
		}
	}
}

// SyncRemoteBackups uploads ready server-first dumps that do not have a remote
// copy yet. It is also called directly by tests.
func (m *Module) SyncRemoteBackups(ctx context.Context) error {
	if m.deps.Remote == nil || !m.deps.Remote.AutoUpload {
		return nil
	}
	m.remoteMu.Lock()
	defer m.remoteMu.Unlock()
	backups, err := m.servers.ListAllServerBackups(ctx)
	if err != nil {
		return err
	}
	for i := range backups {
		b := &backups[i]
		if b.State == serverBackupStateQueued || b.State == serverBackupStateRunning {
			m.reconcileServerBackup(ctx, b)
		}
		if b.State != serverBackupStateReady || b.RemoteKey != "" {
			continue
		}
		path, err := m.serverBackupPath(b.ServerID, b.DatabaseName, b.BackupName)
		if err != nil {
			continue
		}
		if info, err := os.Stat(path); err != nil || !info.Mode().IsRegular() {
			continue
		}
		if err := m.uploadServerBackup(ctx, b, path); err != nil {
			m.deps.Logger.Warn("database.backup_remote.upload",
				"server", b.ServerID, "database", b.DatabaseName, "backup", b.BackupName, "err", err)
			_ = m.servers.SetServerBackupRemote(ctx, b.ServerID, b.DatabaseName, b.BackupName,
				"", "", nil, clipDatabaseRemoteError(err))
		}
	}
	m.syncLegacyBackups(ctx)
	return nil
}

// syncLegacyBackups retries source-based dumps that predate the catalog. A
// successful upload writes a .remote.json sidecar so the next pass skips it.
func (m *Module) syncLegacyBackups(ctx context.Context) {
	sources, err := m.st.List(ctx)
	if err != nil {
		return
	}
	for _, src := range sources {
		dir, err := m.backupDir(src.ID)
		if err != nil {
			continue
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			name := entry.Name()
			if entry.IsDir() || strings.HasSuffix(name, ".tmp") ||
				strings.HasSuffix(name, ".pass") || strings.HasSuffix(name, ".safety") ||
				strings.HasSuffix(name, bkp.RemoteMetaSuffix) {
				continue
			}
			path := filepath.Join(dir, name)
			meta, _ := bkp.ReadRemoteMeta(path)
			if meta.Key != "" && meta.Error == "" {
				continue
			}
			m.uploadLegacyBackup(ctx, src.ID, name, path)
		}
	}
}

func (m *Module) uploadServerBackup(ctx context.Context, b *ServerBackup, path string) error {
	key, err := bkp.DatabaseServerRemoteKey(b.ServerID, b.DatabaseName, b.BackupName)
	if err != nil {
		return err
	}
	_, sha, err := bkp.FileDigest(path)
	if err != nil {
		return err
	}
	upCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Minute)
	defer cancel()
	if _, err := m.deps.Remote.UploadFile(upCtx, path, key); err != nil {
		return err
	}
	if err := m.servers.SetServerBackupSHA(upCtx, b.ServerID, b.DatabaseName, b.BackupName, sha); err != nil {
		return err
	}
	now := time.Now().UTC()
	if err := m.servers.SetServerBackupRemote(upCtx, b.ServerID, b.DatabaseName, b.BackupName,
		m.deps.Remote.Name(), key, &now, ""); err != nil {
		return err
	}
	b.SHA256, b.RemoteKey, b.RemoteProvider, b.UploadedAt, b.RemoteError = sha, key, m.deps.Remote.Name(), &now, ""
	if _, err := m.deps.Remote.Prune(upCtx, "database/"); err != nil {
		m.deps.Logger.Warn("database.backup_remote.retention", "err", err)
	}
	return nil
}

func (m *Module) ensureServerBackupLocal(ctx context.Context, b *ServerBackup, path string) error {
	if info, err := os.Stat(path); err == nil {
		if info.Mode().IsRegular() {
			return nil
		}
		return coded(CodeBackupInvalid, "database backup is not a regular file")
	} else if !os.IsNotExist(err) {
		return coded(CodeBackupInvalid, "cannot inspect the database backup file")
	}
	if m.deps.Remote == nil || b.RemoteKey == "" {
		return coded(CodeBackupNotFound, "database backup not found")
	}
	if b.SHA256 == "" {
		return coded(CodeBackupInvalid, "remote database backup has no recorded digest")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return coded(CodeBackupInvalid, "cannot create the database backup directory")
	}
	tmp := path + ".remote.tmp"
	_ = bkp.RemoveFiles(tmp)
	dlCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Minute)
	defer cancel()
	if _, err := m.deps.Remote.DownloadVerified(dlCtx, b.RemoteKey, tmp, b.SHA256); err != nil {
		return coded(CodeBackupInvalid, "remote database backup download failed")
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = bkp.RemoveFiles(tmp)
		return coded(CodeBackupInvalid, "cannot publish the downloaded database backup")
	}
	return nil
}

func clipDatabaseRemoteError(err error) string {
	if err == nil {
		return ""
	}
	msg := err.Error()
	if len(msg) > 500 {
		msg = msg[:500]
	}
	return msg
}
