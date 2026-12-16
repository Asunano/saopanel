package agentcore

// P4d-5b: the executor half of a restore. api_database_backup.go queues one
// database_import row per restore click; this file turns that narrow spec
// ({backup_id,database_id,operation}) into the protocol.DatabaseRun the shared
// scope child already knows how to execute, and runs it through runScopedJob.
//
// Decisions worth knowing:
//
//   - The registry row is the source of truth, exactly as for a dump. The
//     executor reads the backup, its schema and the parent server; the spec
//     carries ids, never a path or a credential.
//   - The archive is the file the catalogue recorded, not a name derived from
//     the id: a restore must read the bytes a download would serve. The shared
//     guard (databaseArchiveFile) refuses a row whose path leaves
//     state/backups/database, so a corrupted row cannot make the child read
//     /etc/shadow.
//   - The payload is a restore, not an import: the child keeps the archive
//     (Operation "import" deletes it) and takes its pre-restore safety dump to
//     <archive>.safety, so a failed import can roll back to the data that was
//     live when the job started.
//   - The catalogue row keeps its state. A restore reads a backup; it does not
//     move it through the dump lifecycle, and a ready archive stays downloadable
//     after a restore from it.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"saopanel/internal/core/databaserepo"
	"saopanel/internal/paths"
	"saopanel/pkg/protocol"
)

const (
	// databaseRestoreOperation is both the spec verb and the child's payload verb.
	databaseRestoreOperation = "restore"
	// databaseRestoreLabel prefixes every error of this executor, the way
	// "database_dump" prefixes a dump's.
	databaseRestoreLabel = "database_restore"
	// databaseImportLabel prefixes an uploaded-file import's errors.
	databaseImportLabel = "database_import"
	// databaseSafetySuffix names the pre-restore dump next to the archive. The
	// child removes it after a successful import and after a rollback.
	databaseSafetySuffix = ".safety"
)

// parseDatabaseRestoreSpec decodes one restore row's spec and refuses a row that
// names no backup, a backup on another database, or a verb this executor does
// not run.
func parseDatabaseRestoreSpec(raw, target string) (databaseDumpSpec, error) {
	return parseDatabaseBackupSpec(raw, target, databaseRestoreOperation, databaseRestoreLabel)
}

// parseDatabaseBackupSpec is the body the dump and restore parsers share: both
// rows carry the same three fields and only the verb differs. label keeps the
// error text of each executor its own.
func parseDatabaseBackupSpec(raw, target, operation, label string) (databaseDumpSpec, error) {
	var spec databaseDumpSpec
	if strings.TrimSpace(raw) == "" {
		return spec, fmt.Errorf("%s: job spec is empty", label)
	}
	if err := json.Unmarshal([]byte(raw), &spec); err != nil {
		return spec, fmt.Errorf("%s: parse job spec: %w", label, err)
	}
	if err := databaseBackupSpecID(label, "backup_id", spec.BackupID); err != nil {
		return spec, err
	}
	if err := databaseBackupSpecID(label, "database_id", spec.DatabaseID); err != nil {
		return spec, err
	}
	if target != "" && spec.DatabaseID != target {
		return spec, fmt.Errorf("%s: database_id %q does not match job target %q",
			label, spec.DatabaseID, target)
	}
	if spec.Operation != operation {
		return spec, fmt.Errorf("%s: operation must be %q, not %q", label, operation, spec.Operation)
	}
	return spec, nil
}

// databaseBackupSpecID keeps an id one path-free name. The repository re-checks
// the row it reads; this is the cheap gate so a bad spec never starts a scope.
func databaseBackupSpecID(label, field, id string) error {
	switch {
	case strings.TrimSpace(id) == "":
		return fmt.Errorf("%s: job spec has no %s", label, field)
	case strings.ContainsAny(id, `/\`):
		return fmt.Errorf("%s: %s %q contains a path separator", label, field, id)
	case id == "." || id == ".." || strings.Contains(id, ".."):
		return fmt.Errorf("%s: %s %q is not an id", label, field, id)
	case len(id) > 128:
		return fmt.Errorf("%s: %s is longer than 128 bytes", label, field)
	}
	return nil
}

// restoreExecutor returns the JobExecutor for database_import. The agent is
// captured for the scope run; a nil agent fails the job rather than
// dereferencing it.
func (d *databaseDumper) restoreExecutor(a *Agent) JobExecutor {
	return func(ctx context.Context, jc *JobContext) (Result, error) {
		if d.repo == nil || d.root == "" {
			return Result{}, errors.New(
				"database_restore: the database registry is not configured on this agent")
		}
		if a == nil {
			return Result{}, errors.New("database_restore: no agent to run the job")
		}
		d.run = a.runScopedJob
		return d.executeRestore(ctx, jc)
	}
}

// executeRestore is the row's whole life: parse, plan, scope. A failure before
// the scope means the child never started; a failure inside it is the child's
// message. Either way the job result is the record — the catalogue row is left
// as it was.
func (d *databaseDumper) executeRestore(ctx context.Context, jc *JobContext) (Result, error) {
	spec, err := parseDatabaseRestoreSpec(jc.Job.SpecJSON, jc.Job.Target)
	if err != nil {
		return Result{}, err
	}
	run, cleanup, err := d.planRestore(ctx, spec)
	if err != nil {
		return Result{}, err
	}
	defer cleanup()
	scopeRun := protocol.JobRun{
		ID: jc.Job.ID, Kind: string(KindDatabaseImport),
		RuntimeMaxSec: jc.Job.RuntimeMax, Database: run,
	}
	res := d.runScope(ctx, jc, scopeRun)
	if !res.OK {
		msg := res.Msg
		if msg == "" {
			msg = "database restore failed"
		}
		return Result{ExitCode: res.ExitCode}, errors.New(msg)
	}
	return Result{ExitCode: res.ExitCode}, nil
}

// planRestore reads the three registry rows and builds the child's payload. The
// connection half is the dump planner's: a restore talks to the same server with
// the same staged credential, and only the verb and the archive differ.
func (d *databaseDumper) planRestore(ctx context.Context,
	spec databaseDumpSpec) (*protocol.DatabaseRun, func(), error) {
	backup, err := d.repo.GetBackup(ctx, spec.BackupID)
	if err != nil {
		return nil, func() {}, fmt.Errorf("%s: %w", databaseRestoreLabel, err)
	}
	if backup.Scope == databaserepo.BackupScopeInstance {
		return nil, func() {}, fmt.Errorf(
			"%s: backup %s is a full-instance archive and cannot be restored into one schema",
			databaseRestoreLabel, backup.ID)
	}
	if backup.DatabaseID != spec.DatabaseID {
		return nil, func() {}, fmt.Errorf("%s: backup %s belongs to %s, not %s",
			databaseRestoreLabel, backup.ID, backup.DatabaseID, spec.DatabaseID)
	}
	if backup.State != databaserepo.BackupReady {
		return nil, func() {}, fmt.Errorf("%s: backup %s is %q, not ready",
			databaseRestoreLabel, backup.ID, backup.State)
	}
	archive, err := databaseArchiveFile(d.root, backup.Path)
	if err != nil {
		return nil, func() {}, fmt.Errorf("%s: %w", databaseRestoreLabel, err)
	}
	db, err := d.repo.GetDatabase(ctx, backup.DatabaseID)
	if err != nil {
		return nil, func() {}, fmt.Errorf("%s: %w", databaseRestoreLabel, err)
	}
	srv, err := d.repo.GetServer(ctx, db.ServerID)
	if err != nil {
		return nil, func() {}, fmt.Errorf("%s: %w", databaseRestoreLabel, err)
	}
	run, cleanup, err := d.engineRun(srv, db, archive)
	if err != nil {
		return nil, func() {}, err
	}
	if err := d.restorePayload(srv, run, archive); err != nil {
		cleanup()
		return nil, func() {}, err
	}
	return run, cleanup, nil
}

// restorePayload turns an engine's dump payload into the restore one: the same
// server and credential, the archive the row recorded, and a safety copy next to
// it. The dump-only options (prefix, keep, publish user) mean nothing to an
// import and are cleared so the child cannot apply them by accident.
func (d *databaseDumper) restorePayload(srv databaserepo.Server,
	run *protocol.DatabaseRun, archive string) error {
	run.Operation = databaseRestoreOperation
	run.Archive = archive
	run.Staging = archive + databaseSafetySuffix
	run.Prefix, run.PublishUser, run.Keep = "", "", 0
	if srv.Engine == databaserepo.EngineSQLite {
		return nil
	}
	bin, err := d.importClient(srv.Engine)
	if err != nil {
		return err
	}
	run.ImportBin = bin
	return nil
}

// importClient resolves the client that reads an archive back. The safety dump
// still needs the engine's dump tool, which the engine builder resolved.
func (d *databaseDumper) importClient(engine databaserepo.Engine) (string, error) {
	names := []string{"psql"}
	if engine == databaserepo.EngineMariaDB {
		names = []string{"mariadb", "mysql"}
	}
	for _, name := range names {
		if path, err := d.lookPath(name); err == nil && path != "" {
			return path, nil
		}
	}
	return "", fmt.Errorf("%s: no import client found on PATH (tried %s)",
		databaseRestoreLabel, strings.Join(names, ", "))
}

// databaseArchiveFile validates that path names a file inside
// state/backups/database under root and returns its resolved absolute path. Both
// halves of P4d-5 use it: a download must not serve a row's path outside the
// archive directory, and a restore must not read one. The symlink resolution is
// what makes the directory prefix a statement about the file, not about a link.
func databaseArchiveFile(root, path string) (string, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return "", errors.New("the backup row names no archive")
	}
	dir, err := filepath.Abs(filepath.Join(paths.Under(root).Backups(), databaseArchiveSegment))
	if err != nil {
		return "", err
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	if !databaseArchiveWithin(dir, abs) {
		return "", errors.New("the backup archive is outside the database archive directory")
	}
	realDir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", err
	}
	realPath, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", err
	}
	if !databaseArchiveWithin(realDir, realPath) {
		return "", errors.New("the backup archive resolves outside the database archive directory")
	}
	return realPath, nil
}

// databaseArchiveWithin reports whether path is strictly inside dir. A relative
// result of "." is the directory itself, which is never a backup file.
func databaseArchiveWithin(dir, path string) bool {
	rel, err := filepath.Rel(dir, path)
	if err != nil || rel == "." {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
