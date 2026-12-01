package database

import (
	"context"
	"errors"
	"os"
	"strings"

	bkp "saopanel/internal/backup"
	"saopanel/internal/jobs"
)

// serverBackupDownload resolves one ready artifact without reading it. The
// handler streams the returned file with http.ServeContent so a large dump is
// never buffered in memory.
type serverBackupDownload struct {
	path string
	name string
	info os.FileInfo
}

func (m *Module) serverBackupDownload(ctx context.Context, id, database, backup string) (serverBackupDownload, error) {
	srv, dbName, err := m.serverBackupTarget(ctx, id, database, false)
	if err != nil {
		return serverBackupDownload{}, err
	}
	backup = strings.TrimSpace(backup)
	path, err := m.serverBackupPath(srv.ID, dbName, backup)
	if err != nil {
		return serverBackupDownload{}, err
	}
	entry, err := m.servers.GetServerBackup(ctx, srv.ID, dbName, backup)
	if err != nil {
		return serverBackupDownload{}, err
	}
	switch entry.State {
	case serverBackupStateReady:
	case serverBackupStateMissing:
		return serverBackupDownload{}, coded(CodeBackupNotFound, "database backup not found")
	default:
		return serverBackupDownload{}, coded(CodeBackupInvalid, "database backup is not ready")
	}
	if err := m.ensureServerBackupLocal(ctx, &entry, path); err != nil {
		return serverBackupDownload{}, err
	}
	info, err := os.Lstat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return serverBackupDownload{}, coded(CodeBackupNotFound, "database backup not found")
		}
		return serverBackupDownload{}, coded(CodeBackupInvalid, "cannot inspect the database backup file")
	}
	if !info.Mode().IsRegular() {
		return serverBackupDownload{}, coded(CodeBackupInvalid, "database backup is not a regular file")
	}
	if info.Size() == 0 {
		return serverBackupDownload{}, coded(CodeBackupInvalid, "database backup is empty")
	}
	return serverBackupDownload{path: path, name: backup, info: info}, nil
}

func removeServerBackupFile(path string) error {
	return bkp.RemoveFiles(path, path+".safety", path+".tmp")
}

func (m *Module) reconcileServerBackup(ctx context.Context, b *ServerBackup) {
	path, err := m.serverBackupPath(b.ServerID, b.DatabaseName, b.BackupName)
	if err != nil {
		return
	}
	var size int64
	exists := false
	if info, err := os.Lstat(path); err == nil && info.Mode().IsRegular() {
		exists = true
		size = info.Size()
	}
	state, code := b.State, b.ErrorCode
	hasCopy := exists || b.RemoteKey != ""
	if state == serverBackupStateQueued || state == serverBackupStateRunning {
		if m.deps.Jobs != nil && b.JobID != "" {
			job, err := m.deps.Jobs.Get(ctx, b.JobID)
			switch {
			case err == nil:
				state, code = serverBackupStateForJob(job.Status, hasCopy)
			case errors.Is(err, jobs.ErrNotFound):
				state, code = serverBackupMissingState(hasCopy)
			}
		} else if hasCopy {
			state, code = serverBackupStateReady, ""
		} else {
			state, code = serverBackupStateMissing, "job_missing"
		}
	} else if state == serverBackupStateReady && !hasCopy {
		state, code = serverBackupMissingState(false)
	} else if state == serverBackupStateMissing && hasCopy {
		state, code = serverBackupStateReady, ""
	}
	if size == b.SizeBytes && state == b.State && code == b.ErrorCode {
		return
	}
	b.SizeBytes, b.State, b.ErrorCode = size, state, code
	if err := m.servers.SetServerBackupState(ctx, b.ServerID, b.DatabaseName,
		b.BackupName, state, size, code); err != nil {
		m.deps.Logger.Warn("database.server_backup_reconcile",
			"server", b.ServerID, "database", b.DatabaseName, "backup", b.BackupName, "err", err)
	}
}

func serverBackupStateForJob(status jobs.Status, exists bool) (string, string) {
	switch status {
	case jobs.StatusSucceeded:
		return serverBackupMissingState(exists)
	case jobs.StatusFailed:
		return serverBackupStateFailed, "job_failed"
	case jobs.StatusCanceled:
		return serverBackupStateCanceled, "job_canceled"
	case jobs.StatusTimeout:
		return serverBackupStateFailed, "timeout"
	case jobs.StatusStarting, jobs.StatusRunning:
		return serverBackupStateRunning, ""
	default:
		return serverBackupStateQueued, ""
	}
}

func serverBackupMissingState(exists bool) (string, string) {
	if exists {
		return serverBackupStateReady, ""
	}
	return serverBackupStateMissing, "backup_missing"
}

func (m *Module) auditServerBackup(ctx context.Context, event string, srv Server, database, backup string, err error) {
	extra := map[string]any{"database": database, "error": codeOf(err)}
	if backup != "" {
		extra["backup"] = backup
	}
	m.audit(ctx, event, srv.ID, srv.Engine, extra)
}
