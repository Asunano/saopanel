package site

// Site backup, restore and clone. The archive work runs in the durable job
// child; the panel owns the catalog and the six-step configuration change. The
// archive itself is local-only in S5, and a remote node says so instead of
// pretending a local path is reachable from the agent.

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"

	"saopanel/internal/backup"
	"saopanel/internal/jobs"
	sitemodel "saopanel/internal/site"
	"saopanel/pkg/protocol"
)

// Failure codes this surface adds.
const (
	CodeBackupNotFound       = "backup_not_found"
	CodeBackupNotReady       = "backup_not_ready"
	CodeBackupDBUnavailable  = "backup_db_unavailable"
	CodeBackupDBFailed       = "backup_database_failed"
	CodeBackupUnavailable    = "backup_unavailable"
	CodeBackupFailed         = "backup_failed"
	CodeBackupSiteIncomplete = "backup_site_incomplete"
	CodeBackupBusy           = "backup_busy"
	CodeBackupRemote         = "backup_remote_unsupported"
	CodeInsufficientDisk     = "insufficient_disk"
	CodeRootExists           = "root_exists"
	CodeJobsUnavailable      = "jobs_unavailable"
)

// BackupList is the backup tab payload.
type BackupList struct {
	Backups []sitemodel.BackupMeta `json:"backups"`
}

// BackupResult is one backup after a create/delete.
type BackupResult struct {
	Backup sitemodel.BackupMeta `json:"backup"`
}

func (m *Module) backupStore() (BackupStore, error) {
	if m.deps.Backups == nil {
		return nil, coded(CodeBackupUnavailable, "this panel has no backup catalog")
	}
	return m.deps.Backups, nil
}

func (m *Module) localBackups() error {
	if m.deps.Node != "" && m.deps.Node != "local" {
		return coded(CodeBackupRemote, "site backups are local-only in this release")
	}
	if m.deps.BackupDir == "" {
		return coded(CodeBackupUnavailable, "no backup directory is configured")
	}
	if m.jobs == nil {
		return coded(CodeJobsUnavailable, "the job queue is not available")
	}
	return nil
}

// Backups lists one site's archives. A stale 'creating' row is still shown:
// the job id is the operator's clue that work is in flight or was interrupted.
func (m *Module) Backups(ctx context.Context, siteID string) (BackupList, error) {
	st, err := m.store()
	if err != nil {
		return BackupList{}, err
	}
	if _, err := st.Get(ctx, siteID); err != nil {
		return BackupList{}, err
	}
	bs, err := m.backupStore()
	if err != nil {
		return BackupList{}, err
	}
	list, err := bs.ListBackups(ctx, siteID)
	if err != nil {
		return BackupList{}, err
	}
	for i := range list {
		m.enrichBackupMeta(&list[i])
	}
	return BackupList{Backups: list}, nil
}

// CreateBackup captures the current row and configuration, then lets a job
// child create the archive. It waits for the child so the API answer is either
// a ready backup or a failure the operator can retry.
func (m *Module) CreateBackup(ctx context.Context, siteID, actor, tool, approvalID string, includeDB bool) (BackupResult, error) {
	if includeDB && m.deps.Databases == nil {
		return BackupResult{}, coded(CodeBackupDBUnavailable, "this panel has no database backup service")
	}
	if err := m.localBackups(); err != nil {
		return BackupResult{}, err
	}
	site, conf, id, dir, archive, err := m.captureBackup(ctx, siteID)
	if err != nil {
		return BackupResult{}, err
	}
	if err := checkBackupSite(site); err != nil {
		return BackupResult{}, err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return BackupResult{}, err
	}
	bs, row, err := m.insertBackupRow(ctx, site, conf, id, archive, actor, tool, approvalID)
	if err != nil {
		return BackupResult{}, err
	}
	dumps, err := m.prepareBackupDumps(ctx, site.ID, id, archive, bs, includeDB)
	if err != nil {
		return BackupResult{}, err
	}
	jobID, err := m.submitBackup(ctx, jobs.KindSiteBackup, &protocol.BackupRun{
		ID: id, SiteID: site.ID, SiteJSON: row.SiteJSON, Conf: conf,
		Root: site.Root, Archive: archive, Actor: actor, Tool: tool,
		Databases: protocolDatabaseDumps(dumps),
	})
	if err != nil {
		m.discardDatabaseDumps(context.WithoutCancel(ctx), dumps)
		_ = bs.MarkBackupFailed(context.Background(), id, err.Error(), time.Now().UTC())
		return BackupResult{}, err
	}
	_ = bs.SetBackupJob(ctx, id, jobID)
	job, err := m.waitJob(ctx, jobID)
	if err != nil || job.Status != jobs.StatusSucceeded {
		return BackupResult{}, m.failCreate(ctx, bs, id, archive, job, err, dumps)
	}
	if err := m.finishBackup(ctx, bs, id, site.ID, conf, archive, dumps); err != nil {
		m.discardDatabaseDumps(context.WithoutCancel(ctx), dumps)
		return BackupResult{}, err
	}
	m.discardDatabaseDumps(context.WithoutCancel(ctx), dumps)
	m.applyBackupRetention(ctx, site.ID)
	ready, err := bs.GetBackup(ctx, id)
	if err != nil {
		return BackupResult{}, err
	}
	meta := ready.Meta()
	m.enrichBackupMeta(&meta)
	return BackupResult{Backup: meta}, nil
}

func checkBackupSite(site sitemodel.Site) error {
	if site.Runtime == sitemodel.RuntimeProxy && strings.TrimSpace(site.Upstream) == "" {
		return coded(CodeBackupSiteIncomplete,
			"proxy site "+site.ID+" has no upstream; repair the site before backing it up")
	}
	return nil
}

func (m *Module) captureBackup(ctx context.Context, siteID string) (sitemodel.Site, string, string, string, string, error) {
	st, err := m.store()
	if err != nil {
		return sitemodel.Site{}, "", "", "", "", err
	}
	site, err := st.Get(ctx, siteID)
	if err != nil {
		return sitemodel.Site{}, "", "", "", "", err
	}
	conf, err := m.backupConf(ctx, site)
	if err != nil {
		return sitemodel.Site{}, "", "", "", "", err
	}
	id := newBackupID()
	dir := filepath.Join(m.deps.BackupDir, siteID)
	return site, conf, id, dir, filepath.Join(dir, id+".tar.gz"), nil
}

func (m *Module) failCreate(ctx context.Context, bs BackupStore, id, archive string,
	job jobs.Job, err error, dumps []backup.DatabaseSource) error {
	m.discardDatabaseDumps(context.WithoutCancel(ctx), dumps)
	msg := jobMessage(job, err)
	_ = bs.MarkBackupFailed(context.Background(), id, msg, time.Now().UTC())
	_ = backup.RemoveArtifact(archive)
	code := CodeBackupFailed
	if strings.Contains(msg, "insufficient_disk") {
		code = CodeInsufficientDisk
	}
	return coded(code, "backup job failed: "+msg)
}

func (m *Module) finishBackup(ctx context.Context, bs BackupStore, id, siteID, conf, archive string,
	dumps []backup.DatabaseSource) error {
	side, err := backup.ReadSidecar(archive)
	if err != nil {
		_ = bs.MarkBackupFailed(context.Background(), id, err.Error(), time.Now().UTC())
		return coded(CodeBackupFailed, "backup manifest: "+err.Error())
	}
	if side.SiteID != siteID || side.ConfigSHA256 != sitemodel.SHA256Hex(conf) {
		_ = bs.MarkBackupFailed(context.Background(), id, "manifest mismatch", time.Now().UTC())
		return coded(CodeBackupFailed, "backup manifest does not match the captured site")
	}
	if err := verifyBackupDatabases(side, dumps); err != nil {
		_ = bs.MarkBackupFailed(context.Background(), id, err.Error(), time.Now().UTC())
		return coded(CodeBackupFailed, "backup manifest databases: "+err.Error())
	}
	size := side.ArchiveBytes
	if size == 0 {
		if info, statErr := os.Stat(archive); statErr == nil {
			size = info.Size()
		}
	}
	if err := bs.MarkBackupReady(ctx, id, size, side.ArchiveSHA256,
		side.ConfigSHA256, side.FilesSHA256, side.FilesCount, time.Now().UTC()); err != nil {
		return err
	}
	if err := bs.SetBackupDBIncluded(ctx, id, side.DBIncluded); err != nil {
		m.log().Warn("site.backup.db_included", "id", id, "err", err)
	}
	m.uploadBackupToRemote(ctx, bs, id, siteID, archive)
	return nil
}

// DeleteBackup removes the artifact and retires its catalog row.
func (m *Module) DeleteBackup(ctx context.Context, backupID, actor, tool string) (BackupResult, error) {
	bs, err := m.backupStore()
	if err != nil {
		return BackupResult{}, err
	}
	b, err := bs.GetBackup(ctx, backupID)
	if err != nil {
		return BackupResult{}, backupError(err)
	}
	if b.State == sitemodel.BackupCreating {
		return BackupResult{}, coded(CodeBackupBusy, "the backup is still being created")
	}
	if err := m.removeBackupFiles(b.Path); err != nil {
		return BackupResult{}, err
	}
	if m.deps.Remote != nil && b.RemoteKey != "" {
		if err := m.deps.Remote.DeleteArtifact(context.WithoutCancel(ctx), b.RemoteKey); err != nil {
			m.log().Warn("site.backup.remote_delete", "id", backupID, "err", err)
		}
	}
	if err := bs.MarkBackupDeleted(ctx, backupID, time.Now().UTC()); err != nil {
		return BackupResult{}, err
	}
	b.State = sitemodel.BackupDeleted
	meta := b.Meta()
	m.enrichBackupMeta(&meta)
	return BackupResult{Backup: meta}, nil
}
