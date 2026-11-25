package database

import (
	"context"
	"strings"

	"saopanel/internal/jobs"
)

type cloneApprovalArgs struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Target string `json:"target"`
}

// CloneBackupApproval mints approval for restoring one backup into a new
// database. Clone is remote-only; SQLite backups are copied by the operator.
func (m *Module) CloneBackupApproval(ctx context.Context, id, name, target, confirm string) (string, error) {
	name, target = strings.TrimSpace(name), strings.TrimSpace(target)
	src, _, err := m.prepareClone(ctx, id, name, target, confirm)
	if err != nil {
		return "", err
	}
	nonce, err := m.mintApproval(ctx, "database.clone",
		cloneApprovalArgs{ID: id, Name: name, Target: target})
	if err != nil {
		return "", err
	}
	m.audit(ctx, "database.clone_approval", id, src.Engine, map[string]any{
		"backup": name, "target": target,
	})
	return nonce, nil
}

func (m *Module) CloneBackup(ctx context.Context, id, name, target, nonce string) (jobs.Job, error) {
	name, target = strings.TrimSpace(name), strings.TrimSpace(target)
	src, archive, err := m.prepareClone(ctx, id, name, target, strings.TrimSpace(target))
	if err != nil {
		return jobs.Job{}, err
	}
	payload := cloneApprovalArgs{ID: id, Name: name, Target: target}
	if err := m.consumeApproval(ctx, "database.clone", nonce, payload); err != nil {
		return jobs.Job{}, err
	}
	if m.deps.Jobs == nil {
		return jobs.Job{}, coded(CodeJobsUnavailable, "database clone jobs are unavailable")
	}
	s, err := m.openAdminSession(ctx, src)
	if err != nil {
		return jobs.Job{}, err
	}
	defer s.Close()
	stmt := mysqlCreateSQL(target)
	if src.Engine == enginePostgres {
		stmt = pgCreateSQL(target)
	}
	if _, err := s.conn.ExecContext(ctx, stmt); err != nil {
		return jobs.Job{}, remoteError(src.Engine, err)
	}
	run, cleanup, err := m.databaseRun(ctx, src, "clone", archive, archive+".clone-safety")
	if err != nil {
		dropCloneTarget(ctx, s, src, target)
		return jobs.Job{}, err
	}
	run.Database = target
	run.DropOnFailure = target
	run.Keep = 0
	job, _, err := m.deps.Jobs.Submit(ctx, jobs.Spec{
		Kind: jobs.KindDatabaseImport, Target: src.ID, Priority: jobs.PriorityManual,
		RuntimeMaxSec: 1800, IdempotencyKey: "database_clone:" + id + ":" + name + ":" + target,
		Database: run,
	})
	if err != nil {
		cleanup()
		dropCloneTarget(ctx, s, src, target)
		return jobs.Job{}, err
	}
	m.audit(ctx, "database.clone", id, src.Engine, map[string]any{
		"job": job.ID, "backup": name, "target": target,
	})
	return job, nil
}

func (m *Module) prepareClone(ctx context.Context, id, name, target, confirm string) (Source, string, error) {
	src, err := m.managedRemote(ctx, id)
	if err != nil {
		return Source{}, "", err
	}
	if src.Engine == engineSQLite {
		return Source{}, "", coded(CodeManagementUnsupported, "SQLite clone is not supported; copy the backup file instead")
	}
	name, target = strings.TrimSpace(name), strings.TrimSpace(target)
	if err := validateCatalogName(src.Engine, target); err != nil {
		return Source{}, "", err
	}
	if systemDatabase(src.Engine, target) {
		return Source{}, "", coded(CodeCatalogInvalid, "system databases cannot be clone targets")
	}
	if src.Database != "" && target == src.Database {
		return Source{}, "", coded(CodePermission, "the registered source database cannot be a clone target")
	}
	if confirm != target {
		return Source{}, "", coded(CodeConfirmInvalid, "confirm must equal the target database name")
	}
	archive, err := m.backupPath(id, name)
	if err != nil {
		return Source{}, "", err
	}
	exists, err := m.catalogHas(ctx, src, target)
	if err != nil {
		return Source{}, "", err
	}
	if exists {
		return Source{}, "", coded(CodeExists, "clone target already exists")
	}
	return src, archive, nil
}

func (m *Module) catalogHas(ctx context.Context, src Source, name string) (bool, error) {
	s, err := m.openAdminSession(ctx, src)
	if err != nil {
		return false, err
	}
	defer s.Close()
	entries, err := queryCatalog(ctx, s, src)
	if err != nil {
		return false, err
	}
	for _, e := range entries {
		if e.Name == name {
			return true, nil
		}
	}
	return false, nil
}

func dropCloneTarget(ctx context.Context, s *remoteSession, src Source, target string) {
	stmt := mysqlDropSQL(target)
	if src.Engine == enginePostgres {
		stmt = pgDropSQL(target)
	}
	_, _ = s.conn.ExecContext(ctx, stmt)
}
