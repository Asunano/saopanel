package database

// Logical dumps for the server-first model. The artifact lives under
// state/backups/databases/<server-id>/<database-name>/ and the row in
// sp_database_server_backups is the catalog. The source-based backup path is
// separate: it predates servers and keeps its approval-gated restore.
//
// The job carries no password. A one-job 0600 file is staged for the child and
// removed by the child after it reads it; a failed submit removes it here.

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"

	bkp "saopanel/internal/backup"
	"saopanel/internal/jobs"
	"saopanel/pkg/protocol"
)

const (
	serverBackupExt           = ".sql"
	serverBackupRuntimeMaxSec = 1800
	serverBackupKeep          = 0
)

const (
	serverBackupStateQueued   = "queued"
	serverBackupStateRunning  = "running"
	serverBackupStateReady    = "ready"
	serverBackupStateFailed   = "failed"
	serverBackupStateCanceled = "canceled"
	serverBackupStateMissing  = "missing"
)

// ListServerBackups returns the catalog and reconciles rows whose job has
// finished. It never contacts the database server.
func (m *Module) ListServerBackups(ctx context.Context, id, database string) (ServerBackupList, error) {
	srv, dbName, err := m.serverBackupTarget(ctx, id, database, false)
	if err != nil {
		return ServerBackupList{}, err
	}
	backups, err := m.servers.ListServerBackups(ctx, srv.ID, dbName)
	if err != nil {
		return ServerBackupList{}, err
	}
	for i := range backups {
		m.reconcileServerBackup(ctx, &backups[i])
	}
	return ServerBackupList{
		Server: srv, Database: dbName, Backups: backups, Count: len(backups),
	}, nil
}

// CreateServerBackup submits one dump job. The backup row exists before the
// submit so the UI can name the artifact, and is removed again if the queue
// refuses the job.
func (m *Module) CreateServerBackup(ctx context.Context, id, database string, in CreateServerBackupInput) (jobs.Job, ServerBackup, error) {
	srv, dbName, err := m.serverBackupTarget(ctx, id, database, true)
	if err != nil {
		return jobs.Job{}, ServerBackup{}, err
	}
	if err := m.requireServerDatabase(ctx, srv, dbName); err != nil {
		return jobs.Job{}, ServerBackup{}, err
	}
	name, err := m.prepareServerBackupName(ctx, srv, dbName, in.Name)
	if err != nil {
		return jobs.Job{}, ServerBackup{}, err
	}
	if m.deps.Jobs == nil {
		return jobs.Job{}, ServerBackup{}, coded(CodeJobsUnavailable, "database backup jobs are unavailable")
	}
	plan, err := m.prepareServerBackupArtifact(ctx, srv, dbName, name)
	if err != nil {
		return jobs.Job{}, ServerBackup{}, err
	}
	return m.submitServerBackup(ctx, srv, dbName, name, plan)
}

func (m *Module) prepareServerBackupName(ctx context.Context, srv Server, dbName, requested string) (string, error) {
	name, err := serverBackupName(m.deps.Now(), strings.TrimSpace(requested))
	if err != nil {
		m.auditServerBackup(ctx, "database.server_backup", srv, dbName, "", err)
		return "", err
	}
	if _, err := m.servers.GetServerBackup(ctx, srv.ID, dbName, name); err == nil {
		err = coded(CodeBackupExists, "a backup with this name already exists")
		m.auditServerBackup(ctx, "database.server_backup", srv, dbName, name, err)
		return "", err
	} else if codeOf(err) != CodeBackupNotFound {
		m.auditServerBackup(ctx, "database.server_backup", srv, dbName, name, err)
		return "", err
	}
	return name, nil
}

type serverBackupCreatePlan struct {
	dir     string
	run     *protocol.DatabaseRun
	cleanup func()
}

func (m *Module) prepareServerBackupArtifact(ctx context.Context, srv Server, dbName, name string) (serverBackupCreatePlan, error) {
	dir, err := m.serverBackupDir(srv.ID, dbName)
	if err != nil {
		m.auditServerBackup(ctx, "database.server_backup", srv, dbName, name, err)
		return serverBackupCreatePlan{}, err
	}
	if err := ensureServerBackupDir(dir); err != nil {
		m.auditServerBackup(ctx, "database.server_backup", srv, dbName, name, err)
		return serverBackupCreatePlan{}, err
	}
	archive := filepath.Join(dir, name)
	if _, err := os.Lstat(archive); err == nil {
		err = coded(CodeBackupExists, "a backup file with this name already exists")
		m.auditServerBackup(ctx, "database.server_backup", srv, dbName, name, err)
		return serverBackupCreatePlan{}, err
	} else if !errors.Is(err, os.ErrNotExist) {
		err = coded(CodeBackupInvalid, "cannot inspect the database backup file")
		m.auditServerBackup(ctx, "database.server_backup", srv, dbName, name, err)
		return serverBackupCreatePlan{}, err
	}
	estimate := int64(1 << 20)
	if db, err := m.servers.GetDatabase(ctx, serverDatabaseID(srv.ID, dbName)); err == nil && db.SizeBytes > estimate {
		estimate = db.SizeBytes
	}
	if err := bkp.CheckDisk(dir, estimate); err != nil {
		_ = bkp.RemoveEmptyDir(dir)
		err = coded(CodeBackupInvalid, "insufficient disk for the database backup")
		m.auditServerBackup(ctx, "database.server_backup", srv, dbName, name, err)
		return serverBackupCreatePlan{}, err
	}
	run, cleanup, err := m.serverBackupRun(ctx, srv, dbName, "backup", archive, "", estimate)
	if err != nil {
		_ = bkp.RemoveEmptyDir(dir)
		m.auditServerBackup(ctx, "database.server_backup", srv, dbName, name, err)
		return serverBackupCreatePlan{}, err
	}
	if err := m.handOffServerBackupDir(dir, srv, run); err != nil {
		cleanup()
		_ = bkp.RemoveEmptyDir(dir)
		m.auditServerBackup(ctx, "database.server_backup", srv, dbName, name, err)
		return serverBackupCreatePlan{}, err
	}
	return serverBackupCreatePlan{dir: dir, run: run, cleanup: cleanup}, nil
}

func (m *Module) submitServerBackup(ctx context.Context, srv Server, dbName, name string, plan serverBackupCreatePlan) (jobs.Job, ServerBackup, error) {
	entry := ServerBackup{
		ServerID: srv.ID, DatabaseName: dbName, BackupName: name,
		SizeBytes: 0, State: serverBackupStateQueued, CreatedAt: m.deps.Now().UTC(),
	}
	if err := m.servers.InsertServerBackup(ctx, entry); err != nil {
		plan.cleanup()
		_ = bkp.RemoveEmptyDir(plan.dir)
		m.auditServerBackup(ctx, "database.server_backup", srv, dbName, name, err)
		return jobs.Job{}, ServerBackup{}, err
	}
	job, _, err := m.deps.Jobs.Submit(ctx, jobs.Spec{
		Kind: jobs.KindDatabaseDump, Target: srv.ID, Priority: jobs.PriorityManual,
		RuntimeMaxSec:  serverBackupRuntimeMaxSec,
		IdempotencyKey: serverBackupJobKey("srvbk:", srv.ID, dbName, name),
		RunAs:          serverBackupRunAs(srv, plan.run),
		Database:       plan.run,
	})
	if err != nil {
		plan.cleanup()
		_, _ = m.servers.DeleteServerBackup(ctx, srv.ID, dbName, name)
		_ = bkp.RemoveEmptyDir(plan.dir)
		err = coded(CodeBackupSubmit, "cannot submit the database backup job")
		m.auditServerBackup(ctx, "database.server_backup", srv, dbName, name, err)
		return jobs.Job{}, ServerBackup{}, err
	}
	entry.JobID = job.ID
	if err := m.servers.SetServerBackupJob(ctx, srv.ID, dbName, name, job.ID); err != nil {
		m.deps.Logger.Warn("database.server_backup_job_record",
			"server", srv.ID, "database", dbName, "backup", name, "err", err)
	}
	m.audit(ctx, "database.server_backup", srv.ID, srv.Engine, map[string]any{
		"database": dbName, "backup": name, "job": job.ID,
	})
	return job, entry, nil
}

// DeleteServerBackup removes one retained artifact. The backup name is the
// typed confirmation; the target database is not touched.
func (m *Module) DeleteServerBackup(ctx context.Context, id, database, backup, confirm string) error {
	srv, dbName, err := m.serverBackupTarget(ctx, id, database, false)
	if err != nil {
		return err
	}
	backup = strings.TrimSpace(backup)
	if strings.TrimSpace(confirm) != backup {
		return coded(CodeConfirmInvalid, "confirm must equal the backup name")
	}
	path, err := m.serverBackupPath(srv.ID, dbName, backup)
	if err != nil {
		return err
	}
	entry, metaErr := m.servers.GetServerBackup(ctx, srv.ID, dbName, backup)
	if metaErr != nil && codeOf(metaErr) != CodeBackupNotFound {
		return metaErr
	}
	if metaErr == nil && (entry.State == serverBackupStateQueued || entry.State == serverBackupStateRunning) {
		return coded(CodeBackupInvalid, "wait for the backup job before deleting it")
	}
	_, statErr := os.Lstat(path)
	if statErr != nil && !errors.Is(statErr, os.ErrNotExist) {
		return coded(CodeBackupInvalid, "cannot inspect the database backup file")
	}
	if metaErr != nil && errors.Is(statErr, os.ErrNotExist) {
		return coded(CodeBackupNotFound, "database backup not found")
	}
	if err := removeServerBackupFile(path); err != nil {
		return coded(CodeBackupInvalid, "cannot remove the database backup file")
	}
	if m.deps.Remote != nil && metaErr == nil && entry.RemoteKey != "" {
		if err := m.deps.Remote.DeleteArtifact(context.WithoutCancel(ctx), entry.RemoteKey); err != nil {
			m.deps.Logger.Warn("database.server_backup_remote_delete",
				"server", srv.ID, "database", dbName, "backup", backup, "err", err)
		}
	}
	if _, err := m.servers.DeleteServerBackup(ctx, srv.ID, dbName, backup); err != nil {
		return err
	}
	m.audit(ctx, "database.server_backup_delete", srv.ID, srv.Engine, map[string]any{
		"database": dbName, "backup": backup,
	})
	return nil
}

// RestoreServerBackup submits an in-place restore. The existing job body always
// dumps the target to <archive>.safety before importing and tries to replay it
// when the import fails; this method never writes to the database itself.
func (m *Module) RestoreServerBackup(ctx context.Context, id, database, backup, confirm string) (jobs.Job, error) {
	srv, dbName, err := m.serverBackupTarget(ctx, id, database, true)
	if err != nil {
		return jobs.Job{}, err
	}
	backup = strings.TrimSpace(backup)
	if strings.TrimSpace(confirm) != dbName {
		return jobs.Job{}, coded(CodeConfirmInvalid, "confirm must equal the database name")
	}
	if err := m.requireServerDatabase(ctx, srv, dbName); err != nil {
		return jobs.Job{}, err
	}
	path, err := m.serverBackupPath(srv.ID, dbName, backup)
	if err != nil {
		return jobs.Job{}, err
	}
	if m.deps.Jobs == nil {
		return jobs.Job{}, coded(CodeJobsUnavailable, "database restore jobs are unavailable")
	}
	entry, err := m.servers.GetServerBackup(ctx, srv.ID, dbName, backup)
	if err != nil {
		return jobs.Job{}, err
	}
	m.reconcileServerBackup(ctx, &entry)
	if entry.State != serverBackupStateReady {
		return jobs.Job{}, coded(CodeBackupInvalid, "database backup is not ready")
	}
	if err := m.ensureServerBackupLocal(ctx, &entry, path); err != nil {
		m.auditServerBackup(ctx, "database.server_restore", srv, dbName, backup, err)
		return jobs.Job{}, err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return jobs.Job{}, coded(CodeBackupNotFound, "database backup not found")
	}
	if !info.Mode().IsRegular() || info.Size() == 0 {
		return jobs.Job{}, coded(CodeBackupInvalid, "database backup is not a non-empty regular file")
	}
	run, cleanup, err := m.serverBackupRun(ctx, srv, dbName, "restore", path, path+".safety", info.Size())
	if err != nil {
		m.auditServerBackup(ctx, "database.server_restore", srv, dbName, backup, err)
		return jobs.Job{}, err
	}
	if err := m.handOffServerBackupDir(filepath.Dir(path), srv, run); err != nil {
		cleanup()
		m.auditServerBackup(ctx, "database.server_restore", srv, dbName, backup, err)
		return jobs.Job{}, err
	}
	return m.submitServerRestore(ctx, srv, dbName, backup, run, cleanup)
}

func (m *Module) submitServerRestore(ctx context.Context, srv Server, dbName, backup string, run *protocol.DatabaseRun, cleanup func()) (jobs.Job, error) {
	job, _, err := m.deps.Jobs.Submit(ctx, jobs.Spec{
		Kind: jobs.KindDatabaseImport, Target: srv.ID, Priority: jobs.PriorityManual,
		RuntimeMaxSec:  serverBackupRuntimeMaxSec,
		IdempotencyKey: serverBackupJobKey("srvrestore:", srv.ID, dbName, backup),
		RunAs:          serverBackupRunAs(srv, run),
		Database:       run,
	})
	if err != nil {
		cleanup()
		err = coded(CodeBackupSubmit, "cannot submit the database restore job")
		m.auditServerBackup(ctx, "database.server_restore", srv, dbName, backup, err)
		return jobs.Job{}, err
	}
	m.audit(ctx, "database.server_restore", srv.ID, srv.Engine, map[string]any{
		"database": dbName, "backup": backup, "job": job.ID,
	})
	return job, nil
}
