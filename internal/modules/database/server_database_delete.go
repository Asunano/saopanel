package database

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"saopanel/internal/jobs"
)

const (
	preDropBackupPrefix       = "pre-drop-"
	preDropBackupRetention    = 7 * 24 * time.Hour
	preDropBackupPollInterval = 250 * time.Millisecond
	preDropCleanupTimeout     = 5 * time.Second
)

// preDropBackupStart is one safety-dump attempt. A same-second retry can find
// the row created by the first request; entry then carries the existing job.
type preDropBackupStart struct {
	Name  string
	Job   jobs.Job
	Entry ServerBackup
}

func (s preDropBackupStart) jobID() string {
	if s.Job.ID != "" {
		return s.Job.ID
	}
	return s.Entry.JobID
}

func preDropBackupName(now time.Time) string {
	return preDropBackupPrefix + now.UTC().Format("20060102T150405") + serverBackupExt
}

func (m *Module) startPreDropBackup(ctx context.Context, srv Server, database string) (preDropBackupStart, error) {
	name := preDropBackupName(m.deps.Now())
	job, entry, err := m.CreateServerBackup(ctx, srv.ID, database,
		CreateServerBackupInput{Name: name})
	if err == nil {
		return preDropBackupStart{Name: name, Job: job, Entry: entry}, nil
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return preDropBackupStart{Name: name},
			coded(CodeDropCanceled, "request canceled before the safety backup was ready; database was not dropped")
	}
	if codeOf(err) != CodeBackupExists {
		return preDropBackupStart{Name: name}, err
	}
	return m.reusePreDropBackup(ctx, srv, database, name)
}

// reusePreDropBackup makes a same-second delete retry attach to the backup the
// first request already queued instead of submitting a second dump job.
func (m *Module) reusePreDropBackup(ctx context.Context, srv Server, database, name string) (preDropBackupStart, error) {
	entry, err := m.servers.GetServerBackup(ctx, srv.ID, database, name)
	if err != nil {
		return preDropBackupStart{Name: name},
			coded(CodeBackupExists, "a safety backup name is already in use; retry in the next second")
	}
	switch entry.State {
	case serverBackupStateReady:
		size, err := m.checkPreDropFile(srv, entry)
		if err != nil {
			return preDropBackupStart{Name: name}, err
		}
		entry.SizeBytes = size
		return preDropBackupStart{Name: name, Entry: entry}, nil
	case serverBackupStateQueued, serverBackupStateRunning:
		if m.deps.Jobs == nil {
			return preDropBackupStart{Name: name},
				coded(CodeJobsUnavailable, "database backup jobs are unavailable")
		}
		if entry.JobID == "" {
			return preDropBackupStart{Name: name},
				coded(CodeDropBackupFailed, "safety backup is queued without a job id; database was not dropped")
		}
		job, err := m.deps.Jobs.Get(ctx, entry.JobID)
		if err != nil {
			if ctx.Err() != nil {
				return preDropBackupStart{Name: name},
					coded(CodeDropCanceled, "request canceled while reading the safety backup job; database was not dropped")
			}
			return preDropBackupStart{Name: name},
				coded(CodeDropBackupFailed, "cannot read the safety backup job; database was not dropped")
		}
		return preDropBackupStart{Name: name, Job: job, Entry: entry}, nil
	default:
		return preDropBackupStart{Name: name},
			coded(CodeBackupExists, "a safety backup with this name already exists; retry in the next second")
	}
}

func (m *Module) waitPreDropBackup(ctx context.Context, srv Server, database string, start preDropBackupStart) (ServerBackup, error) {
	if start.Job.ID == "" {
		size, err := m.checkPreDropFile(srv, start.Entry)
		if err != nil {
			return ServerBackup{}, err
		}
		start.Entry.SizeBytes = size
		return start.Entry, nil
	}
	if m.deps.Jobs == nil {
		return ServerBackup{}, coded(CodeJobsUnavailable, "database backup jobs are unavailable")
	}
	ticker := time.NewTicker(preDropBackupPollInterval)
	defer ticker.Stop()
	for {
		if ctx.Err() != nil {
			return ServerBackup{}, coded(CodeDropCanceled,
				"request canceled while waiting for the safety backup; database was not dropped")
		}
		job, err := m.deps.Jobs.Get(ctx, start.Job.ID)
		if err != nil {
			if ctx.Err() != nil {
				return ServerBackup{}, coded(CodeDropCanceled,
					"request canceled while waiting for the safety backup; database was not dropped")
			}
			return ServerBackup{}, coded(CodeDropBackupFailed,
				"cannot read the safety backup job; database was not dropped")
		}
		switch job.Status {
		case jobs.StatusSucceeded:
			return m.readyPreDropBackup(ctx, srv, database, start.Name)
		case jobs.StatusFailed, jobs.StatusTimeout, jobs.StatusCanceled:
			return ServerBackup{}, preDropJobError(job.Status)
		case jobs.StatusQueued, jobs.StatusStarting, jobs.StatusRunning:
			select {
			case <-ctx.Done():
				return ServerBackup{}, coded(CodeDropCanceled,
					"request canceled while waiting for the safety backup; database was not dropped")
			case <-ticker.C:
			}
		default:
			return ServerBackup{}, coded(CodeDropBackupFailed,
				"safety backup job reached an unknown state; database was not dropped")
		}
	}
}

func preDropJobError(status jobs.Status) error {
	switch status {
	case jobs.StatusTimeout:
		return coded(CodeDropBackupTimeout,
			"safety backup job timed out; database was not dropped")
	case jobs.StatusCanceled:
		return coded(CodeDropCanceled,
			"safety backup job was canceled; database was not dropped")
	default:
		return coded(CodeDropBackupFailed,
			"safety backup job failed; database was not dropped")
	}
}

func (m *Module) readyPreDropBackup(ctx context.Context, srv Server, database, name string) (ServerBackup, error) {
	entry, err := m.servers.GetServerBackup(ctx, srv.ID, database, name)
	if err != nil {
		return ServerBackup{}, err
	}
	size, err := m.checkPreDropFile(srv, entry)
	if err != nil {
		return ServerBackup{}, err
	}
	if entry.State != serverBackupStateReady || entry.SizeBytes != size {
		if err := m.servers.SetServerBackupState(ctx, srv.ID, database, name,
			serverBackupStateReady, size, ""); err != nil {
			m.deps.Logger.Warn("database.pre_drop_backup_state",
				"server", srv.ID, "database", database, "backup", name, "err", err)
		}
	}
	entry.State, entry.SizeBytes = serverBackupStateReady, size
	return entry, nil
}

func (m *Module) checkPreDropFile(srv Server, entry ServerBackup) (int64, error) {
	if !strings.HasPrefix(entry.BackupName, preDropBackupPrefix) {
		return 0, coded(CodeBackupInvalid, "safety backup name is not a pre-drop name")
	}
	path, err := m.serverBackupPath(srv.ID, entry.DatabaseName, entry.BackupName)
	if err != nil {
		return 0, err
	}
	info, err := os.Lstat(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return 0, coded(CodeDropBackupFailed,
			"safety backup file is missing; database was not dropped")
	case err != nil:
		return 0, coded(CodeDropBackupFailed,
			"cannot inspect the safety backup file; database was not dropped")
	}
	if !info.Mode().IsRegular() || info.Size() == 0 {
		return 0, coded(CodeDropBackupFailed,
			"safety backup file is empty or not a regular file; database was not dropped")
	}
	return info.Size(), nil
}

func (m *Module) cleanupAfterDrop(ctx context.Context, srv Server, database string) {
	cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), preDropCleanupTimeout)
	defer cancel()
	if err := m.cleanupPreDropBackups(cleanupCtx, srv.ID, database); err != nil {
		m.deps.Logger.Warn("database.pre_drop_cleanup",
			"server", srv.ID, "database", database, "err", err)
	}
}

func (m *Module) cleanupPreDropBackups(ctx context.Context, serverID, database string) error {
	seen, err := m.cleanupPreDropRows(ctx, serverID, database)
	if err != nil {
		return err
	}
	return m.cleanupPreDropOrphans(serverID, database, seen,
		m.deps.Now().UTC().Add(-preDropBackupRetention))
}

func (m *Module) cleanupPreDropRows(ctx context.Context, serverID, database string) (map[string]bool, error) {
	backups, err := m.servers.ListServerBackups(ctx, serverID, database)
	if err != nil {
		return nil, err
	}
	cutoff := m.deps.Now().UTC().Add(-preDropBackupRetention)
	seen := make(map[string]bool)
	for _, backup := range backups {
		if !strings.HasPrefix(backup.BackupName, preDropBackupPrefix) {
			continue
		}
		if m.deps.Jobs != nil {
			m.reconcileServerBackup(ctx, &backup)
		}
		seen[backup.BackupName] = true
		if backup.State == serverBackupStateQueued || backup.State == serverBackupStateRunning {
			continue
		}
		if !backup.CreatedAt.Before(cutoff) {
			continue
		}
		path, err := m.serverBackupPath(serverID, database, backup.BackupName)
		if err != nil {
			return nil, err
		}
		if err := removeServerBackupFile(path); err != nil {
			return nil, err
		}
		if _, err := m.servers.DeleteServerBackup(ctx, serverID, database, backup.BackupName); err != nil {
			return nil, err
		}
	}
	return seen, nil
}

func (m *Module) cleanupPreDropOrphans(serverID, database string, seen map[string]bool, cutoff time.Time) error {
	dir, err := m.serverBackupDir(serverID, database)
	if err != nil {
		return err
	}
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasPrefix(name, preDropBackupPrefix) || seen[name] {
			continue
		}
		info, err := entry.Info()
		if err != nil || !info.ModTime().Before(cutoff) {
			continue
		}
		path := filepath.Join(dir, name)
		if !within(dir, path) {
			continue
		}
		if err := removeServerBackupFile(path); err != nil {
			return err
		}
	}
	return nil
}
