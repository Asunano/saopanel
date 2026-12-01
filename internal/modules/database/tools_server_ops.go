package database

// Import/export jobs for the server-first database model. Both paths stay in
// the operator's allowlist, are bounded, and never overwrite an existing
// export target.

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"

	bkp "saopanel/internal/backup"
	"saopanel/internal/jobs"
)

// ExportServerDatabase submits a logical dump to an allowed path. The target
// must not exist; the job payload also carries NoOverwrite so the privileged
// child refuses a file that appeared between this check and the dump.
func (m *Module) ExportServerDatabase(ctx context.Context, id, database, path string) (jobs.Job, error) {
	srv, dbName, err := m.serverBackupTarget(ctx, id, database, false)
	if err != nil {
		return jobs.Job{}, err
	}
	if err := m.requireServerDatabase(ctx, srv, dbName); err != nil {
		return jobs.Job{}, err
	}
	target, err := m.databaseTargetPath(path)
	if err != nil {
		return jobs.Job{}, err
	}
	if err := m.checkExportTarget(target); err != nil {
		return jobs.Job{}, err
	}
	if m.deps.Jobs == nil {
		return jobs.Job{}, coded(CodeJobsUnavailable, "database export jobs are unavailable")
	}
	estimate := m.databaseSizeEstimate(ctx, srv, dbName)
	if err := bkp.CheckDisk(filepath.Dir(target), estimate); err != nil {
		return jobs.Job{}, coded(CodeBackupInvalid, "insufficient disk for the database export")
	}
	run, cleanup, err := m.serverBackupRun(ctx, srv, dbName, "backup", target, "", estimate)
	if err != nil {
		return jobs.Job{}, err
	}
	run.NoOverwrite = true
	run.Tool = "database.export"
	job, _, err := m.deps.Jobs.Submit(ctx, jobs.Spec{
		Kind: jobs.KindDatabaseDump, Target: srv.ID, Priority: jobs.PriorityManual,
		RuntimeMaxSec:  serverBackupRuntimeMaxSec,
		IdempotencyKey: serverBackupJobKey("dbexport:", srv.ID, dbName, target),
		Database:       run,
	})
	if err != nil {
		cleanup()
		return jobs.Job{}, coded(CodeBackupSubmit, "cannot submit the database export job")
	}
	m.audit(ctx, "database.export", srv.ID, srv.Engine, map[string]any{
		"database": dbName, "job": job.ID,
	})
	return job, nil
}

func (m *Module) checkExportTarget(target string) error {
	parent := filepath.Dir(target)
	info, err := os.Stat(parent)
	if err != nil || !info.IsDir() {
		return coded(CodePathInvalid, "export directory does not exist")
	}
	if _, err := os.Lstat(target); err == nil {
		return coded(CodeBackupExists, "export target already exists")
	} else if !errors.Is(err, os.ErrNotExist) {
		return coded(CodePathInvalid, "cannot inspect export target")
	}
	return nil
}

// ImportServerDatabase copies a bounded SQL file into the panel work area and
// submits one import job. The job writes a safety dump first and restores it
// when the import fails; the staged upload is deleted by the child.
func (m *Module) ImportServerDatabase(ctx context.Context, id, database, path string) (jobs.Job, error) {
	srv, dbName, err := m.serverBackupTarget(ctx, id, database, true)
	if err != nil {
		return jobs.Job{}, err
	}
	if err := m.requireServerDatabase(ctx, srv, dbName); err != nil {
		return jobs.Job{}, err
	}
	src, err := m.databaseSourcePath(path)
	if err != nil {
		return jobs.Job{}, err
	}
	info, err := os.Lstat(src)
	if err != nil || !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
		return jobs.Job{}, coded(CodeImportInvalid, "import path is not a regular file")
	}
	if info.Size() <= 0 || info.Size() > maxImportBytes {
		return jobs.Job{}, coded(CodeImportTooLarge, "import file is empty or larger than the 512 MiB limit")
	}
	if m.deps.Jobs == nil {
		return jobs.Job{}, coded(CodeJobsUnavailable, "database import jobs are unavailable")
	}
	if strings.TrimSpace(m.deps.DataDir) == "" {
		return jobs.Job{}, coded(CodeNoStore, "this panel has no import directory")
	}
	file, err := os.Open(src)
	if err != nil {
		return jobs.Job{}, coded(CodeImportInvalid, "cannot read the import file")
	}
	defer file.Close()
	staged, n, err := m.stageImportUpload(srv.ID, file, info.Size())
	if err != nil {
		return jobs.Job{}, err
	}
	run, cleanup, err := m.serverBackupRun(ctx, srv, dbName, "import",
		staged, staged+".safety.sql", n)
	if err != nil {
		discardPanelTemp(staged)
		return jobs.Job{}, err
	}
	run.Keep = 0
	run.Tool = "database.import"
	job, _, err := m.deps.Jobs.Submit(ctx, jobs.Spec{
		Kind: jobs.KindDatabaseImport, Target: srv.ID, Priority: jobs.PriorityManual,
		RuntimeMaxSec:  serverBackupRuntimeMaxSec,
		IdempotencyKey: serverBackupJobKey("dbimport:", srv.ID, dbName, filepath.Base(staged)),
		Database:       run,
	})
	if err != nil {
		cleanup()
		discardPanelTemp(staged)
		return jobs.Job{}, coded(CodeBackupSubmit, "cannot submit the database import job")
	}
	m.audit(ctx, "database.import", srv.ID, srv.Engine, map[string]any{
		"database": dbName, "job": job.ID, "bytes": n,
	})
	return job, nil
}

func (m *Module) databaseSizeEstimate(ctx context.Context, srv Server, name string) int64 {
	estimate := int64(1 << 20)
	if db, err := m.servers.GetDatabase(ctx, serverDatabaseID(srv.ID, name)); err == nil &&
		db.SizeBytes > estimate {
		estimate = db.SizeBytes
	}
	return estimate
}

// databaseInputPath proves an import/export path is clean, absolute and inside
// one of the roots the module already declares. The invoke path check is the
// first gate; this is the in-process second gate.
func (m *Module) databaseInputPath(raw string) (string, error) {
	path := strings.TrimSpace(raw)
	if path == "" || !filepath.IsAbs(path) || filepath.Clean(path) != path ||
		strings.ContainsAny(path, "\x00\r\n") {
		return "", coded(CodePathInvalid, "path must be a clean absolute path")
	}
	for _, root := range m.databasePathRoots() {
		if within(root, path) {
			return path, nil
		}
	}
	return "", coded(CodePathOutside, "path is outside the database allowlist")
}

// databaseSourcePath resolves an import source through symlinks and proves the
// real file still lives inside the declared roots.
func (m *Module) databaseSourcePath(raw string) (string, error) {
	path, err := m.databaseInputPath(raw)
	if err != nil {
		return "", err
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", coded(CodePathInvalid, "cannot resolve import path")
	}
	if !m.withinDatabaseRoots(resolved) {
		return "", coded(CodePathOutside, "import path resolves outside the database allowlist")
	}
	return resolved, nil
}

// databaseTargetPath resolves an export parent through symlinks. The target
// itself must not exist, so only its parent can be resolved.
func (m *Module) databaseTargetPath(raw string) (string, error) {
	path, err := m.databaseInputPath(raw)
	if err != nil {
		return "", err
	}
	parent, err := filepath.EvalSymlinks(filepath.Dir(path))
	if err != nil {
		return "", coded(CodePathInvalid, "cannot resolve export directory")
	}
	if !m.withinDatabaseRoots(parent) {
		return "", coded(CodePathOutside, "export directory resolves outside the database allowlist")
	}
	return filepath.Join(parent, filepath.Base(path)), nil
}

func (m *Module) withinDatabaseRoots(path string) bool {
	for _, root := range m.databasePathRoots() {
		if resolved, err := filepath.EvalSymlinks(root); err == nil {
			root = resolved
		}
		if within(filepath.Clean(root), filepath.Clean(path)) {
			return true
		}
	}
	return false
}

func (m *Module) databasePathRoots() []string {
	roots := make([]string, 0, len(m.deps.AllowDirs)+1)
	if dir := strings.TrimSpace(m.deps.DataDir); dir != "" {
		roots = append(roots, dir)
	}
	for _, dir := range m.deps.AllowDirs {
		if dir = strings.TrimSpace(dir); dir != "" {
			roots = append(roots, dir)
		}
	}
	return roots
}
