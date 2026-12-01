package database

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	bkp "saopanel/internal/backup"
	"saopanel/internal/core/approval"
	"saopanel/internal/core/rt"
	"saopanel/internal/jobs"
	"saopanel/internal/paths"
	"saopanel/pkg/protocol"
)

const databaseBackupKeep = 7

func (m *Module) backupDir(id string) (string, error) {
	if !sourceID.MatchString(id) {
		return "", coded(CodePathInvalid, "invalid database id")
	}
	if strings.TrimSpace(m.deps.DataDir) == "" {
		return "", coded(CodeNoStore, "this panel has no backup directory")
	}
	return paths.Under(m.deps.DataDir).DatabaseBackups(id), nil
}

func (m *Module) ListBackups(ctx context.Context, id string) (BackupList, error) {
	if err := requireAdmin(ctx); err != nil {
		return BackupList{}, err
	}
	src, err := m.source(ctx, id)
	if err != nil {
		return BackupList{}, err
	}
	dir, err := m.backupDir(id)
	if err != nil {
		return BackupList{}, err
	}
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return BackupList{Source: src, Backups: []BackupEntry{}}, nil
	}
	if err != nil {
		return BackupList{}, coded(CodeBackupInvalid, "cannot read database backups")
	}
	out := make([]BackupEntry, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() || strings.HasSuffix(e.Name(), ".tmp") ||
			strings.HasSuffix(e.Name(), ".pass") || strings.HasSuffix(e.Name(), ".safety") ||
			strings.HasSuffix(e.Name(), ".remote.json") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		kind := strings.SplitN(e.Name(), "-", 2)[0]
		path := filepath.Join(dir, e.Name())
		meta, _ := bkp.ReadRemoteMeta(path)
		out = append(out, BackupEntry{Name: e.Name(), Kind: kind, Size: info.Size(),
			CreatedAt: info.ModTime().UTC(), RemoteProvider: meta.Provider,
			UploadedAt: timePtr(meta.UploadedAt), RemoteError: meta.Error, RemoteKey: meta.Key})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	return BackupList{Source: src, Backups: out}, nil
}

func (m *Module) CreateBackup(ctx context.Context, id, kind string) (jobs.Job, error) {
	if err := requireAdmin(ctx); err != nil {
		return jobs.Job{}, err
	}
	src, err := m.managedSource(ctx, id)
	if err != nil {
		return jobs.Job{}, err
	}
	kind = strings.TrimSpace(kind)
	if kind == "" {
		kind = "backup"
	}
	if kind != "backup" && kind != "dump" && kind != "export" {
		return jobs.Job{}, coded(CodeBackupInvalid, "backup kind must be backup, dump or export")
	}
	if m.deps.Jobs == nil {
		return jobs.Job{}, coded(CodeJobsUnavailable, "database backup jobs are unavailable")
	}
	dir, err := m.backupDir(id)
	if err != nil {
		return jobs.Job{}, err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return jobs.Job{}, coded(CodeSecretCleanup, "cannot create database backup directory")
	}
	name := kind + "-" + time.Now().UTC().Format("20060102T150405.000000000")
	ext := ".sql"
	estimate := int64(1 << 20)
	if src.Engine == engineSQLite {
		ext = ".db"
		if info, statErr := os.Stat(src.SQLitePath); statErr == nil {
			estimate = info.Size()
		}
	}
	archive := filepath.Join(dir, name+ext)
	if err := bkp.CheckDisk(dir, estimate); err != nil {
		return jobs.Job{}, coded(CodeBackupInvalid, "insufficient disk for database backup")
	}
	run, cleanup, err := m.databaseRun(ctx, src, kind, archive, "")
	if err != nil {
		return jobs.Job{}, err
	}
	job, _, err := m.deps.Jobs.Submit(ctx, jobs.Spec{
		Kind: jobs.KindDatabaseDump, Target: src.ID, Priority: jobs.PriorityManual,
		RuntimeMaxSec: 1800, IdempotencyKey: "database_" + kind + ":" + id + ":" + name,
		Database: run,
	})
	if err != nil {
		// The child owns the password file once the job is queued; it removes
		// the file after reading it. A failed submit must clean up here.
		cleanup()
		return jobs.Job{}, err
	}
	m.audit(ctx, "database.backup", id, src.Engine, map[string]any{"job": job.ID, "kind": kind})
	if m.deps.Remote != nil && m.deps.Remote.AutoUpload {
		rt.GoTimeout("database.backup_remote."+job.ID, 31*time.Minute,
			func(ctx context.Context) { m.watchLegacyBackup(ctx, id, name, archive, job.ID) })
	}
	return job, nil
}

// BackupApproval mints the destructive approval bound to one backup restore.
// The typed backup name is the human confirmation; the returned nonce is the
// value the restore request consumes.
func (m *Module) BackupApproval(ctx context.Context, id, name, confirm string) (string, error) {
	if err := requireAdmin(ctx); err != nil {
		return "", err
	}
	src, err := m.managedSource(ctx, id)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(confirm) != name {
		return "", coded(CodeConfirmInvalid, "confirm must equal the backup name")
	}
	if _, err := m.ensureLegacyBackupLocal(ctx, id, name); err != nil {
		return "", err
	}
	if m.deps.Approvals == nil {
		return "", coded(CodeApprovalRequired, "approvals are not wired")
	}
	payload, _ := json.Marshal(map[string]string{"id": id, "name": name})
	a, err := m.deps.Approvals.Create(ctx, approval.Request{
		Tool: "database.restore", ArgsHash: approval.HashArgs("database.restore", payload),
		Risk: "write", Actor: actor(ctx), Reason: "database restore",
	})
	if err != nil {
		return "", err
	}
	approved, err := m.deps.Approvals.Approve(ctx, a.ID, actor(ctx))
	if err != nil {
		return "", err
	}
	m.audit(ctx, "database.restore_approval", id, src.Engine, map[string]any{"backup": name})
	return approved.Nonce, nil
}

func (m *Module) RestoreBackup(ctx context.Context, id, name, nonce string) (jobs.Job, error) {
	if err := requireAdmin(ctx); err != nil {
		return jobs.Job{}, err
	}
	src, err := m.managedSource(ctx, id)
	if err != nil {
		return jobs.Job{}, err
	}
	archive, err := m.ensureLegacyBackupLocal(ctx, id, name)
	if err != nil {
		return jobs.Job{}, err
	}
	if m.deps.Approvals == nil {
		return jobs.Job{}, coded(CodeApprovalRequired, "approvals are not wired")
	}
	payload, _ := json.Marshal(map[string]string{"id": id, "name": name})
	_, err = m.deps.Approvals.Consume(ctx, nonce, "database.restore", approval.HashArgs("database.restore", payload))
	if err != nil {
		return jobs.Job{}, coded(CodeApprovalRequired, "restore approval is required or invalid")
	}
	run, cleanup, err := m.databaseRun(ctx, src, "restore", archive, archive+".safety")
	if err != nil {
		return jobs.Job{}, err
	}
	job, _, err := m.deps.Jobs.Submit(ctx, jobs.Spec{
		Kind: jobs.KindDatabaseImport, Target: src.ID, Priority: jobs.PriorityManual,
		RuntimeMaxSec: 1800, IdempotencyKey: "database_restore:" + id + ":" + name,
		Database: run,
	})
	if err != nil {
		cleanup()
		return jobs.Job{}, err
	}
	m.audit(ctx, "database.restore", id, src.Engine, map[string]any{"job": job.ID, "backup": name})
	return job, nil
}

// DeleteBackup removes one retained database backup. The backup name is the
// typed confirmation; the target database is untouched.
func (m *Module) DeleteBackup(ctx context.Context, id, name, confirm string) error {
	if err := requireAdmin(ctx); err != nil {
		return err
	}
	src, err := m.managedSource(ctx, id)
	if err != nil {
		return err
	}
	name = strings.TrimSpace(name)
	if strings.TrimSpace(confirm) != name {
		return coded(CodeConfirmInvalid, "confirm must equal the backup name")
	}
	path, err := m.backupPath(id, name)
	if err != nil {
		return err
	}
	if err := bkp.RemoveArtifact(path); err != nil {
		return coded(CodeBackupInvalid, "cannot delete database backup")
	}
	meta, _ := bkp.ReadRemoteMeta(path)
	if m.deps.Remote != nil && meta.Key != "" {
		if err := m.deps.Remote.DeleteArtifact(context.WithoutCancel(ctx), meta.Key); err != nil {
			m.deps.Logger.Warn("database.backup_remote_delete", "id", id, "backup", name, "err", err)
		}
	}
	_ = bkp.RemoveRemoteMeta(path)
	m.audit(ctx, "database.backup_delete", id, src.Engine, map[string]any{"backup": name})
	return nil
}

func (m *Module) managedSource(ctx context.Context, id string) (Source, error) {
	src, err := m.source(ctx, id)
	if err != nil {
		return Source{}, err
	}
	if !src.ManagementEnabled {
		return Source{}, coded(CodeManagementDisabled, "database management is disabled")
	}
	return src, nil
}

func (m *Module) backupPath(id, name string) (string, error) {
	path, err := m.backupCandidate(id, name)
	if err != nil {
		return "", err
	}
	if _, err := os.Stat(path); err != nil {
		return "", coded(CodeBackupNotFound, "backup not found")
	}
	return path, nil
}

func (m *Module) backupCandidate(id, name string) (string, error) {
	if name == "" || strings.ContainsAny(name, "/\\\x00\r\n") || name == "." || name == ".." ||
		filepath.Base(name) != name || strings.HasSuffix(name, ".tmp") {
		return "", coded(CodeBackupInvalid, "invalid backup name")
	}
	dir, err := m.backupDir(id)
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, name)
	if !within(dir, path) {
		return "", coded(CodeBackupInvalid, "backup path escapes its directory")
	}
	return path, nil
}

func (m *Module) databaseRun(ctx context.Context, src Source, operation, archive, staging string) (*protocol.DatabaseRun, func(), error) {
	run := &protocol.DatabaseRun{
		SourceID: src.ID, Engine: src.Engine, Operation: operation,
		SQLite: src.SQLitePath, Archive: archive, Staging: staging,
		Prefix: operation + "-", Keep: databaseBackupKeep, Estimate: 1 << 20,
		Actor: actor(ctx), Tool: "database." + operation,
	}
	noop := func() {}
	if src.Engine == engineSQLite {
		if info, err := os.Stat(src.SQLitePath); err == nil {
			run.Estimate = info.Size()
		}
		return run, noop, nil
	}
	dsn, err := m.readAdminSecret(src.ID)
	if err != nil {
		return nil, noop, err
	}
	info, err := remoteDialInfo(src.Engine, dsn)
	if err != nil {
		return nil, noop, err
	}
	name := fmt.Sprintf("%s-%d", src.ID, time.Now().UnixNano())
	secret, err := m.stageJobPassword(name, info.Password)
	if err != nil {
		return nil, noop, err
	}
	run.Host, run.Port, run.User, run.Database, run.Secret = info.Host, info.Port, info.User, info.Database, secret
	return run, func() { discardPanelTemp(secret) }, nil
}
