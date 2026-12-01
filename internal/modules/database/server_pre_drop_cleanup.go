package database

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"saopanel/internal/paths"
)

type preDropBackupKey struct {
	serverID string
	database string
	name     string
}

func preDropKey(serverID, database, name string) preDropBackupKey {
	return preDropBackupKey{serverID: serverID, database: database, name: name}
}

// cleanupAllPreDropBackups covers directories whose database catalog row is
// already gone. It is called from ListServers and is deliberately best effort.
func (m *Module) cleanupAllPreDropBackups(ctx context.Context) error {
	cutoff := m.deps.Now().UTC().Add(-preDropBackupRetention)
	seen, rowsErr := m.cleanupAllPreDropRows(ctx, cutoff)
	if seen == nil {
		return rowsErr
	}
	return errors.Join(rowsErr, m.cleanupPreDropOrphanTree(seen, cutoff))
}

func (m *Module) cleanupAllPreDropRows(ctx context.Context, cutoff time.Time) (map[preDropBackupKey]bool, error) {
	backups, err := m.servers.ListAllServerBackups(ctx)
	if err != nil {
		return nil, err
	}
	seen := make(map[preDropBackupKey]bool, len(backups))
	var errs []error
	for i := range backups {
		backup := &backups[i]
		if !strings.HasPrefix(backup.BackupName, preDropBackupPrefix) {
			continue
		}
		if m.deps.Jobs != nil {
			m.reconcileServerBackup(ctx, backup)
		}
		seen[preDropKey(backup.ServerID, backup.DatabaseName, backup.BackupName)] = true
		if backup.State == serverBackupStateQueued || backup.State == serverBackupStateRunning {
			continue
		}
		if !backup.CreatedAt.Before(cutoff) {
			continue
		}
		path, err := m.serverBackupPath(backup.ServerID, backup.DatabaseName, backup.BackupName)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if err := removeServerBackupFile(path); err != nil {
			errs = append(errs, err)
			continue
		}
		if _, err := m.servers.DeleteServerBackup(ctx, backup.ServerID,
			backup.DatabaseName, backup.BackupName); err != nil {
			errs = append(errs, err)
		}
	}
	return seen, errors.Join(errs...)
}

func (m *Module) cleanupPreDropOrphanTree(seen map[preDropBackupKey]bool, cutoff time.Time) error {
	root, err := m.databaseBackupsRoot()
	if err != nil {
		return err
	}
	servers, err := os.ReadDir(root)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var errs []error
	for _, serverEntry := range servers {
		if !serverEntry.IsDir() || !sourceID.MatchString(serverEntry.Name()) {
			continue
		}
		serverDir := filepath.Join(root, serverEntry.Name())
		if !within(root, serverDir) {
			continue
		}
		databases, err := os.ReadDir(serverDir)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		for _, databaseEntry := range databases {
			if !databaseEntry.IsDir() {
				continue
			}
			err := m.cleanupPreDropDatabaseDir(
				serverEntry.Name(), databaseEntry.Name(),
				filepath.Join(serverDir, databaseEntry.Name()), seen, cutoff)
			if err != nil {
				errs = append(errs, err)
			}
		}
	}
	return errors.Join(errs...)
}

func (m *Module) cleanupPreDropDatabaseDir(serverID, database, dir string,
	seen map[preDropBackupKey]bool, cutoff time.Time) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	var errs []error
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasPrefix(name, preDropBackupPrefix) ||
			seen[preDropKey(serverID, database, name)] {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if !info.ModTime().Before(cutoff) {
			continue
		}
		path := filepath.Join(dir, name)
		if !within(dir, path) {
			continue
		}
		if err := removeServerBackupFile(path); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func (m *Module) databaseBackupsRoot() (string, error) {
	if strings.TrimSpace(m.deps.DataDir) == "" {
		return "", coded(CodeNoStore, "this panel has no backup directory")
	}
	return paths.Under(m.deps.DataDir).DatabaseBackups(""), nil
}
