package site

// Restore and clone. A restore puts back the exact configuration bytes and the
// backed-up tree; a clone renders a new configuration because the old one names
// the old domain and root.

import (
	"context"
	"fmt"
	"path/filepath"
	"time"

	"saopanel/internal/backup"
	"saopanel/internal/jobs"
	sitemodel "saopanel/internal/site"
	"saopanel/pkg/protocol"
)

// BackupRestoreResult is a restored site.
type BackupRestoreResult struct {
	Site      sitemodel.Site                 `json:"site"`
	Backup    sitemodel.BackupMeta           `json:"backup"`
	State     string                         `json:"state"`
	Databases []backup.DatabaseRestoreResult `json:"databases,omitempty"`
	Warnings  []string                       `json:"warnings,omitempty"`
	Error     string                         `json:"error,omitempty"`
}

// CloneRequest names the new site. The id and domain list are required: a clone
// that inherited either would silently overwrite or shadow something.
type CloneRequest struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Domains []string `json:"domains"`
	Root    string   `json:"root,omitempty"`
}

// CloneResult is a new site made from an archive.
type CloneResult struct {
	Site     sitemodel.Site       `json:"site"`
	Backup   sitemodel.BackupMeta `json:"backup"`
	State    string               `json:"state"`
	Warnings []string             `json:"warnings,omitempty"`
}

// RestoreBackup puts a backup's files and exact configuration back on the
// current site. The archive is staged by a job, the file swap is the agent's,
// and the configuration still goes through the six-step change.
func (m *Module) RestoreBackup(ctx context.Context, backupID, confirm, actor, tool, approvalID string) (BackupRestoreResult, error) {
	if err := m.localBackups(); err != nil {
		return BackupRestoreResult{}, err
	}
	b, err := m.readyBackup(ctx, backupID)
	if err != nil {
		return BackupRestoreResult{}, err
	}
	if confirm != b.SiteID {
		return BackupRestoreResult{}, coded(CodeConfirmRequired, "confirm must equal the site id")
	}
	if b.ConfigSHA256 == "" || sitemodel.SHA256Hex(b.Conf) != b.ConfigSHA256 {
		return BackupRestoreResult{}, coded(CodeBackupFailed, "the backup configuration digest does not match")
	}
	snap, err := sitemodel.ParseSiteSnapshot(b.SiteJSON)
	if err != nil || snap.ID != b.SiteID {
		return BackupRestoreResult{}, coded(CodeBackupFailed, "backup site snapshot does not match its id")
	}
	lock := m.lockFor(snap.ID)
	if !lock.tryLock() {
		return BackupRestoreResult{}, coded(CodeSiteBusy, "another change to the site is in progress")
	}
	defer lock.unlock()
	st, err := m.store()
	if err != nil {
		return BackupRestoreResult{}, err
	}
	versions, err := m.versionStore()
	if err != nil {
		return BackupRestoreResult{}, err
	}
	current, err := st.Get(ctx, snap.ID)
	if err != nil {
		return BackupRestoreResult{}, err
	}
	return m.restoreLocked(ctx, b, snap, current, st, versions, actor, tool, approvalID)
}

func (m *Module) restoreLocked(ctx context.Context, b sitemodel.Backup, snap, current sitemodel.Site,
	st Store, versions VersionStore, actor, tool, approvalID string) (BackupRestoreResult, error) {
	if err := m.refusePending(ctx, versions, snap.ID); err != nil {
		return BackupRestoreResult{}, err
	}
	norm, err := sitemodel.Normalize(snap, m.webRoot())
	if err != nil {
		return BackupRestoreResult{}, err
	}
	if err := m.claimCheck(ctx, st, norm); err != nil {
		return BackupRestoreResult{}, err
	}
	return m.restoreFiles(ctx, b, norm, current, st, versions, actor, tool, approvalID)
}

func (m *Module) restoreFiles(ctx context.Context, b sitemodel.Backup, norm, current sitemodel.Site,
	st Store, versions VersionStore, actor, tool, approvalID string) (BackupRestoreResult, error) {
	hadOld, err := pathExists(norm.Root)
	if err != nil {
		return BackupRestoreResult{}, err
	}
	staging := m.stagingPath(b.ID)
	oldRoot := norm.Root + ".saopanel-old-" + b.ID
	failedRoot := norm.Root + ".saopanel-failed-" + b.ID
	manifest, err := m.stageBackup(ctx, jobs.KindSiteRestore, b, staging, actor, tool)
	if err != nil {
		return BackupRestoreResult{}, err
	}
	dbOutcome := m.restoreBackupDatabases(ctx, b.SiteID, staging, manifest)
	if dbOutcome.Err != nil {
		m.removeRoot(ctx, staging)
		if !dbOutcome.AnyRestored {
			return BackupRestoreResult{}, databaseRestoreError(dbOutcome.Err)
		}
		return m.partialRestore(current, b, dbOutcome,
			"database restore failed before site files were replaced"), nil
	}
	if err := m.swapFiles(ctx, norm.Root, filepath.Join(staging, "www"), staging, oldRoot, hadOld); err != nil {
		m.removeRoot(ctx, staging)
		if dbOutcome.AnyRestored {
			return m.partialRestore(current, b, dbOutcome,
				"site files were not replaced because the file swap failed: "+err.Error()), nil
		}
		return BackupRestoreResult{}, err
	}
	plan := changePlan{
		site: norm, conf: b.Conf, digest: b.ConfigSHA256,
		template: norm.Template, templateVersion: norm.TemplateVersion,
		base: current.Version, prev: current, hadPrev: true,
		actor: actor, tool: tool, approvalID: approvalID,
		note: "restore backup " + b.ID,
	}
	res, err := m.finishRestore(ctx, st, versions, plan)
	if err != nil {
		m.rollbackFiles(ctx, norm.Root, oldRoot, failedRoot, hadOld)
		if dbOutcome.AnyRestored {
			return m.partialRestore(current, b, dbOutcome,
				"site files were rolled back because the configuration change failed: "+err.Error()), nil
		}
		return BackupRestoreResult{}, err
	}
	if hadOld {
		m.removeRoot(ctx, oldRoot)
	}
	return BackupRestoreResult{
		Site: res.Site, Backup: backupMeta(m, b), State: "restored",
		Databases: dbOutcome.Results, Warnings: dbOutcome.Warnings,
	}, nil
}

func databaseRestoreError(err error) error {
	var codedErr interface{ Code() string }
	if asCoded(err, &codedErr) {
		switch codedErr.Code() {
		case "database_admin_required":
			return coded(CodeAdminRequired, err.Error())
		case CodeBackupDBUnavailable:
			return coded(CodeBackupDBUnavailable, err.Error())
		}
	}
	return coded(CodeBackupDBFailed, err.Error())
}

func backupMeta(m *Module, b sitemodel.Backup) sitemodel.BackupMeta {
	meta := b.Meta()
	m.enrichBackupMeta(&meta)
	return meta
}

func (m *Module) partialRestore(site sitemodel.Site, b sitemodel.Backup,
	out databaseRestoreOutcome, reason string) BackupRestoreResult {
	warnings := []string{reason}
	warnings = append(warnings, out.Warnings...)
	if out.Err != nil {
		warnings = append(warnings, out.Err.Error())
	}
	return BackupRestoreResult{
		Site: site, Backup: backupMeta(m, b), State: "partial",
		Databases: out.Results, Warnings: warnings, Error: reason,
	}
}

// CloneBackup makes a new site from an archive. The target id and domains are
// inputs, the root must not exist, and the configuration is newly rendered so
// it cannot point at the source site's domain or root.
func (m *Module) CloneBackup(ctx context.Context, backupID string, req CloneRequest, actor, tool, approvalID string) (CloneResult, error) {
	if err := m.localBackups(); err != nil {
		return CloneResult{}, err
	}
	if req.ID == "" || len(req.Domains) == 0 {
		return CloneResult{}, coded("args_invalid", "a clone needs a new id and at least one new domain")
	}
	b, err := m.readyBackup(ctx, backupID)
	if err != nil {
		return CloneResult{}, err
	}
	snap, err := sitemodel.ParseSiteSnapshot(b.SiteJSON)
	if err != nil {
		return CloneResult{}, err
	}
	norm, err := cloneSite(snap, req, m.webRoot())
	if err != nil {
		return CloneResult{}, err
	}
	if err := m.checkCloneTarget(ctx, norm); err != nil {
		return CloneResult{}, err
	}
	return m.cloneFiles(ctx, b, norm, actor, tool, approvalID)
}

func cloneSite(snap sitemodel.Site, req CloneRequest, webRoot string) (sitemodel.Site, error) {
	site := snap
	site.ID = req.ID
	site.Name = req.Name
	site.Domains = req.Domains
	site.Root = req.Root
	site.Version = 0
	site.CreatedAt = time.Time{}
	site.UpdatedAt = time.Time{}
	// A certificate belongs to the source domain. The clone starts HTTP-only
	// and the operator can issue one for the new domain afterwards.
	site.TLS, site.ForceHTTPS, site.HSTS = false, false, false
	return sitemodel.Normalize(site, webRoot)
}

func (m *Module) checkCloneTarget(ctx context.Context, norm sitemodel.Site) error {
	st, err := m.store()
	if err != nil {
		return err
	}
	if exists, err := m.siteExists(ctx, norm.ID); err != nil {
		return err
	} else if exists {
		return coded(CodeSiteExists, "site "+norm.ID+" already exists")
	}
	if err := m.claimCheck(ctx, st, norm); err != nil {
		return err
	}
	rootExists, err := pathExists(norm.Root)
	if err != nil {
		return err
	}
	if rootExists {
		return coded(CodeRootExists, "root "+norm.Root+" already exists")
	}
	return nil
}

func (m *Module) cloneFiles(ctx context.Context, b sitemodel.Backup, norm sitemodel.Site,
	actor, tool, approvalID string) (CloneResult, error) {
	staging := m.stagingPath(b.ID + "-clone-" + norm.ID)
	failedRoot := norm.Root + ".saopanel-failed-" + b.ID
	manifest, err := m.stageBackup(ctx, jobs.KindSiteClone, b, staging, actor, tool)
	if err != nil {
		return CloneResult{}, err
	}
	if err := m.swapFiles(ctx, norm.Root, filepath.Join(staging, "www"), staging, "", false); err != nil {
		m.removeRoot(ctx, staging)
		return CloneResult{}, err
	}
	res, err := m.Change(ctx, ChangeInput{
		Site: norm, Actor: actor, Tool: tool, ApprovalID: approvalID,
		Note: "clone from backup " + b.ID,
	})
	if err != nil {
		m.rollbackClone(ctx, norm.Root, failedRoot)
		return CloneResult{}, err
	}
	site := res.Site
	if current, getErr := m.Get(ctx, norm.ID); getErr == nil {
		site = current
	}
	warnings := make([]string, 0, 1)
	if len(manifest.Databases) > 0 {
		warnings = append(warnings, fmt.Sprintf(
			"%d database dump(s) stay in the archive and were not imported into the clone",
			len(manifest.Databases)))
	}
	return CloneResult{
		Site: site, Backup: backupMeta(m, b), State: "cloned_files_only",
		Warnings: warnings,
	}, nil
}

func (m *Module) readyBackup(ctx context.Context, backupID string) (sitemodel.Backup, error) {
	bs, err := m.backupStore()
	if err != nil {
		return sitemodel.Backup{}, err
	}
	b, err := bs.GetBackup(ctx, backupID)
	if err != nil {
		return sitemodel.Backup{}, backupError(err)
	}
	if b.State != sitemodel.BackupReady {
		return sitemodel.Backup{}, coded(CodeBackupNotReady, "the backup is not ready")
	}
	return b, nil
}

func (m *Module) stageBackup(ctx context.Context, kind jobs.Kind, b sitemodel.Backup,
	staging, actor, tool string) (backup.Manifest, error) {
	archive, cleanup, err := m.ensureBackupLocal(ctx, b)
	if err != nil {
		return backup.Manifest{}, err
	}
	defer cleanup()
	jobID, err := m.submitBackup(ctx, kind, &protocol.BackupRun{
		ID: b.ID, SiteID: b.SiteID, Archive: archive, Staging: staging,
		Actor: actor, Tool: tool,
	})
	if err != nil {
		return backup.Manifest{}, err
	}
	job, err := m.waitJob(ctx, jobID)
	if err != nil || job.Status != jobs.StatusSucceeded {
		return backup.Manifest{}, coded(CodeBackupFailed, "backup staging failed: "+jobMessage(job, err))
	}
	manifest, err := backup.ReadArchiveManifest(archive)
	if err != nil {
		return backup.Manifest{}, coded(CodeBackupFailed, "backup manifest: "+err.Error())
	}
	return manifest, nil
}
