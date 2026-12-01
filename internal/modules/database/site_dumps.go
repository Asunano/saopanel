package database

// Site backups need one logical dump per bound database. These methods reuse
// the server-first dump/import jobs and their socket/TCP handling; they only
// add the catalog row and the wait-for-terminal contract the site module needs.

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	bkp "saopanel/internal/backup"
	"saopanel/internal/jobs"
	"saopanel/pkg/protocol"
)

// DumpSiteDatabase creates one dump and waits for the job to finish. The
// returned row still belongs to the database backup catalog; the site module
// discards it after the site archive is published.
func (m *Module) DumpSiteDatabase(ctx context.Context, serverID, database, backupName string) (bkp.DatabaseSource, error) {
	srv, dbName, err := m.serverBackupTarget(ctx, serverID, database, true)
	if err != nil {
		return bkp.DatabaseSource{}, err
	}
	if err := m.requireServerDatabase(ctx, srv, dbName); err != nil {
		return bkp.DatabaseSource{}, err
	}
	db, err := m.servers.GetDatabase(ctx, serverDatabaseID(srv.ID, dbName))
	if err != nil {
		return bkp.DatabaseSource{}, err
	}
	bins, err := m.resolveServerBackupBins(srv, "backup")
	if err != nil {
		return bkp.DatabaseSource{}, err
	}
	job, created, err := m.CreateServerBackup(ctx, srv.ID, dbName, CreateServerBackupInput{Name: backupName})
	if err != nil {
		return bkp.DatabaseSource{}, err
	}
	final, err := m.waitSiteDatabaseJob(ctx, job.ID)
	if err != nil {
		return bkp.DatabaseSource{}, coded(CodeSiteDumpFailed,
			"database dump job failed: "+err.Error())
	}
	if final.Status != jobs.StatusSucceeded {
		return bkp.DatabaseSource{}, coded(CodeSiteDumpFailed,
			"database dump "+srv.ID+"/"+dbName+" "+siteJobMessage(final))
	}
	backupName = created.BackupName
	entry, err := m.servers.GetServerBackup(ctx, srv.ID, dbName, backupName)
	if err != nil {
		return bkp.DatabaseSource{}, err
	}
	m.reconcileServerBackup(ctx, &entry)
	if entry.State != serverBackupStateReady {
		return bkp.DatabaseSource{}, coded(CodeSiteDumpFailed,
			"database dump "+srv.ID+"/"+dbName+" is "+entry.State)
	}
	path, err := m.serverBackupPath(srv.ID, dbName, entry.BackupName)
	if err != nil {
		return bkp.DatabaseSource{}, err
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
		return bkp.DatabaseSource{}, coded(CodeSiteDumpFailed,
			"database dump "+srv.ID+"/"+dbName+" is not a usable file")
	}
	size, sha, err := bkp.FileDigest(path)
	if err != nil {
		return bkp.DatabaseSource{}, coded(CodeSiteDumpFailed,
			"cannot digest database dump "+srv.ID+"/"+dbName)
	}
	return bkp.DatabaseSource{
		ServerID: srv.ID, Database: dbName, Engine: srv.Engine,
		Tool: filepath.Base(bins.DumpBin), Charset: db.Charset,
		BackupName: entry.BackupName, SourcePath: path,
		SizeBytes: size, SHA256: sha, CreatedAt: info.ModTime().UTC(),
	}, nil
}

// DiscardSiteDatabaseDump removes the standalone database artifact after the
// site archive has captured it. A failure is cleanup noise, not a site backup
// failure; the caller logs it.
func (m *Module) DiscardSiteDatabaseDump(ctx context.Context, serverID, database, backupName string) error {
	if strings.TrimSpace(backupName) == "" {
		return nil
	}
	return m.DeleteServerBackup(ctx, serverID, database, backupName, backupName)
}

// RestoreSiteDatabase imports one dump from a site archive. The existing
// restore job dumps the target to <archive>.safety before importing and rolls
// it back if the import fails. A job-level failure is returned as an
// observable result row, not an error, so the site restore can report which
// database changed and which one did not.
func (m *Module) RestoreSiteDatabase(ctx context.Context, serverID, database, charset,
	dumpPath string, size int64, sha string) (bkp.DatabaseRestoreResult, error) {
	result := bkp.DatabaseRestoreResult{ServerID: serverID, Database: database}
	srv, dbName, err := m.serverBackupTarget(ctx, serverID, database, true)
	if err != nil {
		return result, err
	}
	result.ServerID, result.Database = srv.ID, dbName
	if err := verifySiteDump(dumpPath, size, sha); err != nil {
		return result, err
	}
	if err := m.ensureSiteDatabase(ctx, srv, dbName, charset); err != nil {
		return result, err
	}
	name, err := m.prepareSiteRestoreArtifact(ctx, srv, dbName, dumpPath, size)
	if err != nil {
		return result, err
	}
	job, err := m.RestoreServerBackup(ctx, srv.ID, dbName, name, dbName)
	if err != nil {
		_ = m.deleteSiteRestoreArtifact(context.WithoutCancel(ctx), srv.ID, dbName, name)
		return result, err
	}
	result.JobID, result.BackupName = job.ID, name
	final, err := m.waitSiteDatabaseJob(ctx, job.ID)
	if err != nil {
		result.State, result.Message = "failed", err.Error()
		return result, err
	}
	if final.Status != jobs.StatusSucceeded {
		result.State, result.Message = "failed", siteJobMessage(final)
		return result, nil
	}
	result.OK, result.State = true, "restored"
	_ = m.deleteSiteRestoreArtifact(context.WithoutCancel(ctx), srv.ID, dbName, name)
	return result, nil
}

func (m *Module) prepareSiteRestoreArtifact(ctx context.Context, srv Server,
	dbName, dumpPath string, size int64) (string, error) {
	dir, err := m.serverBackupDir(srv.ID, dbName)
	if err != nil {
		return "", err
	}
	if err := ensureServerBackupDir(dir); err != nil {
		return "", err
	}
	name, err := siteRestoreBackupName(m.deps.Now())
	if err != nil {
		return "", err
	}
	path, err := m.serverBackupPath(srv.ID, dbName, name)
	if err != nil {
		return "", err
	}
	if err := bkp.CopyFileAtomic(dumpPath, path, 0o600); err != nil {
		return "", coded(CodeSiteRestoreFailed, "cannot stage the database dump")
	}
	if err := m.ownSiteRestoreDump(srv, path); err != nil {
		_ = removeServerBackupFile(path)
		return "", coded(CodeSiteRestoreFailed,
			"cannot hand the database dump to "+jobs.RunAsService+": "+err.Error())
	}
	entry := ServerBackup{
		ServerID: srv.ID, DatabaseName: dbName, BackupName: name,
		SizeBytes: size, State: serverBackupStateReady, CreatedAt: m.deps.Now().UTC(),
	}
	if err := m.servers.InsertServerBackup(ctx, entry); err != nil {
		_ = removeServerBackupFile(path)
		return "", err
	}
	return name, nil
}

func (m *Module) ensureSiteDatabase(ctx context.Context, srv Server, name, charset string) error {
	_, err := m.servers.GetDatabase(ctx, serverDatabaseID(srv.ID, name))
	if err == nil {
		return nil
	}
	if codeOf(err) != CodeDatabaseNotFound {
		return err
	}
	if _, err := m.ServerDatabases(ctx, srv.ID); err != nil {
		return err
	}
	if _, err := m.servers.GetDatabase(ctx, serverDatabaseID(srv.ID, name)); err == nil {
		return nil
	} else if codeOf(err) != CodeDatabaseNotFound {
		return err
	}
	_, err = m.CreateServerDatabase(ctx, srv.ID, CreateServerDatabaseInput{
		Name: name, Charset: charset, Confirm: name,
	})
	return err
}

// ownSiteRestoreDump makes a panel-written restore file readable by the
// packaged service account used for managed socket jobs. A TCP or adopted
// secret job keeps the agent identity and reads the file as root.
func (m *Module) ownSiteRestoreDump(srv Server, path string) error {
	if srv.AuthMode != authModeSocket {
		return nil
	}
	run := &protocol.DatabaseRun{Socket: srv.Listen}
	if serverBackupRunAs(srv, run) != jobs.RunAsService {
		return nil
	}
	owner, err := m.backupFS.lookupUser(jobs.RunAsService)
	if err != nil {
		return err
	}
	if euid := m.backupFS.euid(); euid != 0 {
		if euid != owner.UID {
			return coded(CodeSiteRestoreFailed,
				"the panel is not root and does not run as "+jobs.RunAsService)
		}
		return m.backupFS.chmod(path, 0o600)
	}
	if err := m.backupFS.chown(path, owner.UID, owner.GID); err != nil {
		return err
	}
	return m.backupFS.chmod(path, 0o600)
}

func verifySiteDump(path string, size int64, sha string) error {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path || strings.Contains(path, "..") {
		return coded(CodeSiteRestoreFailed, "database dump path is not safe")
	}
	info, err := os.Lstat(path)
	if err != nil {
		return coded(CodeSiteRestoreFailed, "database dump is missing from staging")
	}
	if !info.Mode().IsRegular() || info.Size() == 0 || info.Size() != size {
		return coded(CodeSiteRestoreFailed, "database dump has the wrong size")
	}
	actualSize, actualSHA, err := bkp.FileDigest(path)
	if err != nil || actualSize != size || actualSHA != sha {
		return coded(CodeSiteRestoreFailed, "database dump digest does not match the manifest")
	}
	return nil
}

func siteRestoreBackupName(now time.Time) (string, error) {
	var suffix [5]byte
	if _, err := rand.Read(suffix[:]); err != nil {
		return "", coded(CodeInternal, "cannot generate the database restore name")
	}
	return "site-restore-" + now.UTC().Format("20060102T150405") + "-" +
		hex.EncodeToString(suffix[:]) + ".sql", nil
}

func (m *Module) deleteSiteRestoreArtifact(ctx context.Context, serverID, database, name string) error {
	path, err := m.serverBackupPath(serverID, database, name)
	if err != nil {
		return err
	}
	if err := removeServerBackupFile(path); err != nil {
		return err
	}
	_, err = m.servers.DeleteServerBackup(ctx, serverID, database, name)
	if codeOf(err) == CodeBackupNotFound {
		return nil
	}
	return err
}

func (m *Module) waitSiteDatabaseJob(ctx context.Context, id string) (jobs.Job, error) {
	if m.deps.Jobs == nil {
		return jobs.Job{}, coded(CodeJobsUnavailable, "database jobs are unavailable")
	}
	timer := time.NewTimer(30 * time.Minute)
	defer timer.Stop()
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	for {
		job, err := m.deps.Jobs.Get(ctx, id)
		if err != nil {
			return jobs.Job{}, err
		}
		if job.Status.Terminal() {
			return job, nil
		}
		select {
		case <-ctx.Done():
			return job, ctx.Err()
		case <-timer.C:
			return job, fmt.Errorf("database job did not finish within 30 minutes")
		case <-tick.C:
		}
	}
}

func siteJobMessage(job jobs.Job) string {
	if job.Message != "" {
		return job.Message
	}
	if job.Status == jobs.StatusTimeout {
		return "timed out"
	}
	return string(job.Status)
}
