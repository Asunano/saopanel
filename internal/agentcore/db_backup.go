package agentcore

// P4d-5: the executor half of the database dump job. api_database_write.go
// queues one database_dump row per backup click; this file turns that narrow
// spec ({backup_id,database_id,operation}) into the protocol.DatabaseRun the
// shared scope child already knows how to execute, runs it through
// runScopedJob, and records the artifact on the catalogue row.
//
// Decisions worth knowing:
//
//   - The registry row is the source of truth. The executor reads the backup,
//     its schema and the parent server; it never trusts a path or credential
//     from the spec.
//   - The DSN is read from the server's SecretRef file, parsed here and staged
//     as a 0600 file for the child. Neither the job row nor a log line carries
//     the password. The staging file is removed by this process after the run
//     (the child also removes it when it has read it).
//   - Engines: sqlite dumps through the child's VACUUM INTO path and needs no
//     client binary; mariadb and postgresql need a dump client on PATH.
//   - The archive lives under state/backups/database/<backup_id> so the
//     catalogue id, not a free-text display name, names the file.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"saopanel/internal/core/databaserepo"
	"saopanel/internal/core/rt"
	"saopanel/internal/core/store"
	"saopanel/internal/paths"
	"saopanel/pkg/protocol"
)

const (
	databaseDumpOperation = "dump"
	// databaseExportLabel prefixes an instance export's errors.
	databaseExportLabel = "database_export"
	// databaseExportOperation is one full-instance dump. It is a separate verb
	// because the archive covers every schema and the child builds a different
	// command (all-databases / pg_dumpall).
	databaseExportOperation = "export"
	// databaseImportOperation is an uploaded-file import. It is destructive and
	// has no catalogue row: the staged file is the source and the job removes
	// it after the run.
	databaseImportOperation = "import"
	// The wire engine names the shared child's dumpCommand switches on. The
	// registry spells them mariadb/postgresql/sqlite.
	databaseDumpEngineMySQL    = "mysql"
	databaseDumpEnginePostgres = "postgres"
	databaseDumpEngineSQLite   = "sqlite"

	databaseDumpPrefix      = "backup-"
	databaseDumpPublishUser = "saopanel"
	// databaseArchiveSegment is the one directory under state/backups that holds
	// database dumps; a backup id is unique inside it.
	databaseArchiveSegment = "database"
	databaseArchiveSuffix  = ".sql.gz"
	databaseSQLiteSuffix   = ".sqlite"
	// databaseFrameBuffer is the backlog between the scope relay and the drain.
	databaseFrameBuffer = 64
)

// databaseDumpSpec is the job's spec_json, in the contract's wire order. The
// ids come from the service layer, never from a request body.
type databaseDumpSpec struct {
	BackupID   string `json:"backup_id"`
	ServerID   string `json:"server_id,omitempty"`
	DatabaseID string `json:"database_id,omitempty"`
	Operation  string `json:"operation"`
}

// parseDatabaseDumpSpec decodes one row's spec and refuses a row that names no
// backup, a backup on another database, or a verb this executor does not run.
// The body is shared with the restore parser (db_restore.go): both rows carry
// the same three fields and differ only in the verb.
func parseDatabaseDumpSpec(raw, target string) (databaseDumpSpec, error) {
	return parseDatabaseBackupSpec(raw, target, databaseDumpOperation, "database_dump")
}

// parseDatabaseInstanceDumpSpec decodes one full-instance export row: the
// backup id the archive is catalogued under, the server it belongs to and the
// export verb. A row that names a schema or a different server is refused; the
// row's scope is checked again against the catalogue in planServer.
func parseDatabaseInstanceDumpSpec(raw, target string) (databaseDumpSpec, error) {
	var spec databaseDumpSpec
	if strings.TrimSpace(raw) == "" {
		return spec, fmt.Errorf("%s: job spec is empty", databaseExportLabel)
	}
	if err := json.Unmarshal([]byte(raw), &spec); err != nil {
		return spec, fmt.Errorf("%s: parse job spec: %w", databaseExportLabel, err)
	}
	if err := databaseBackupSpecID(databaseExportLabel, "backup_id", spec.BackupID); err != nil {
		return spec, err
	}
	if err := databaseBackupSpecID(databaseExportLabel, "server_id", spec.ServerID); err != nil {
		return spec, err
	}
	if strings.TrimSpace(spec.DatabaseID) != "" {
		return spec, fmt.Errorf("%s: an instance export has no database_id", databaseExportLabel)
	}
	if target != "" && spec.ServerID != target {
		return spec, fmt.Errorf("%s: server_id %q does not match job target %q",
			databaseExportLabel, spec.ServerID, target)
	}
	if spec.Operation != databaseExportOperation {
		return spec, fmt.Errorf("%s: operation must be %q, not %q",
			databaseExportLabel, databaseExportOperation, spec.Operation)
	}
	return spec, nil
}

// databaseDumper is one executor's view of the registry, the agent root and
// the few side effects a test replaces (PATH lookup, DSN read, staging).
type databaseDumper struct {
	repo *databaserepo.Repo
	root string

	lookPath    func(string) (string, error)
	readFile    func(string) ([]byte, error)
	stageSecret func(string) (string, error)
	run         func(context.Context, chan<- protocol.Frame, protocol.JobRun) protocol.JobResult
}

// newDatabaseDumper wires the production side effects. repo may be nil when a
// node has no registry; the executor then fails the job instead of starting it.
func newDatabaseDumper(repo *databaserepo.Repo, root string) *databaseDumper {
	return &databaseDumper{
		repo: repo, root: strings.TrimSpace(root),
		lookPath: exec.LookPath, readFile: os.ReadFile,
		stageSecret: stageDatabasePassword,
	}
}

// RegisterDatabaseExecutors wires database_dump and database_import onto runner.
// Call it after NewJobRunner and before Run, like the appstore registrations.
func RegisterDatabaseExecutors(a *Agent, r *JobRunner, db *store.DB) {
	if r == nil {
		return
	}
	var repo *databaserepo.Repo
	root := ""
	if a != nil {
		root = a.opts.Root
	}
	if a != nil && db != nil {
		repo = databaserepo.New(db.SQL(), a.NodeID(), time.Now)
	}
	if repo == nil && r.log != nil {
		r.log.Warn("database executors registered without a database registry")
	}
	dumper := newDatabaseDumper(repo, root)
	r.Register(string(KindDatabaseDump), dumper.executor(a))
	r.Register(string(KindDatabaseImport), dumper.importExecutor(a))
}

// executor returns the JobExecutor. The agent is captured for the scope run;
// a nil agent fails the job rather than dereferencing it.
func (d *databaseDumper) executor(a *Agent) JobExecutor {
	return func(ctx context.Context, jc *JobContext) (Result, error) {
		if d.repo == nil || d.root == "" {
			return Result{}, errors.New("database_dump: the database registry is not configured on this agent")
		}
		if a == nil {
			return Result{}, errors.New("database_dump: no agent to run the job")
		}
		d.run = a.runScopedJob
		return d.execute(ctx, jc)
	}
}

// execute is the row's whole life: parse, running, plan, scope, artifact/ready
// or failed. Any failure after the spec is known marks the catalogue row, so a
// client never watches a queued row behind a job that already died.
func (d *databaseDumper) execute(ctx context.Context, jc *JobContext) (Result, error) {
	var probe struct {
		Operation string `json:"operation"`
	}
	if err := json.Unmarshal([]byte(jc.Job.SpecJSON), &probe); err != nil {
		return Result{}, fmt.Errorf("database_dump: parse job spec: %w", err)
	}
	if probe.Operation == databaseExportOperation {
		spec, err := parseDatabaseInstanceDumpSpec(jc.Job.SpecJSON, jc.Job.Target)
		if err != nil {
			return Result{}, err
		}
		return d.dumpBackup(ctx, jc, spec, d.planServer)
	}
	spec, err := parseDatabaseDumpSpec(jc.Job.SpecJSON, jc.Job.Target)
	if err != nil {
		return Result{}, err
	}
	return d.dumpBackup(ctx, jc, spec, d.plan)
}

// dumpBackup is the whole life of one catalogue-row dump: running, plan, scope,
// artifact/ready or failed. A schema dump and an instance export differ only in
// the planner, so the state machine is shared.
func (d *databaseDumper) dumpBackup(ctx context.Context, jc *JobContext,
	spec databaseDumpSpec, plan func(context.Context, databaseDumpSpec) (*protocol.DatabaseRun, func(), error)) (Result, error) {
	if err := d.repo.SetBackupState(ctx, spec.BackupID, databaserepo.BackupRunning); err != nil {
		return Result{}, fmt.Errorf("database_dump: mark backup %s running: %w", spec.BackupID, err)
	}
	run, cleanup, err := plan(ctx, spec)
	if err != nil {
		return Result{}, d.fail(ctx, spec.BackupID, err)
	}
	defer cleanup()
	scopeRun := protocol.JobRun{
		ID: jc.Job.ID, Kind: string(KindDatabaseDump),
		RuntimeMaxSec: jc.Job.RuntimeMax, Database: run,
	}
	res := d.runScope(ctx, jc, scopeRun)
	if !res.OK {
		msg := res.Msg
		if msg == "" {
			msg = "database dump failed"
		}
		return Result{ExitCode: res.ExitCode}, d.fail(ctx, spec.BackupID, errors.New(msg))
	}
	if err := d.recordArtifact(ctx, spec.BackupID, run.Archive); err != nil {
		return Result{ExitCode: res.ExitCode}, d.fail(ctx, spec.BackupID, err)
	}
	return Result{ExitCode: res.ExitCode}, nil
}

// fail marks the catalogue row failed, keeping the cause. It runs with a fresh
// context: the job's ctx may be cancelled by the timeout that caused the
// failure, and the row still has to say so.
func (d *databaseDumper) fail(ctx context.Context, backupID string, cause error) error {
	err := d.repo.SetBackupState(context.WithoutCancel(ctx), backupID, databaserepo.BackupFailed)
	if err != nil {
		return errors.Join(cause,
			fmt.Errorf("database_dump: mark backup %s failed: %w", backupID, err))
	}
	return cause
}

// runScope drains the child's frames while the scope runs, the same way the
// appstore executor does. The channel is closed only after runScopedJob
// returned, so the drain sees every frame before the terminal result.
func (d *databaseDumper) runScope(ctx context.Context, jc *JobContext, run protocol.JobRun) protocol.JobResult {
	out := make(chan protocol.Frame, databaseFrameBuffer)
	done := rt.Go("agent.job.database."+run.ID, func(context.Context) {
		drainAppstoreFrames(ctx, jc, out)
	})
	res := d.run(ctx, out, run)
	close(out)
	<-done
	return res
}

// recordArtifact hashes the finished file, writes the three artifact columns
// and moves the row to ready. The hash is computed here, from the bytes on
// disk, because the row is what a download is verified against.
func (d *databaseDumper) recordArtifact(ctx context.Context, backupID, path string) error {
	size, digest, err := databaseArchiveFacts(path)
	if err != nil {
		return fmt.Errorf("database_dump: inspect archive: %w", err)
	}
	if err := d.repo.SetBackupArtifact(ctx, backupID, path, size, digest); err != nil {
		return fmt.Errorf("database_dump: record artifact: %w", err)
	}
	if err := d.repo.SetBackupState(ctx, backupID, databaserepo.BackupReady); err != nil {
		return fmt.Errorf("database_dump: mark backup ready: %w", err)
	}
	return nil
}

// plan reads the three registry rows and builds the child's payload. The
// returned cleanup removes a staged password file and is safe to call always.
func (d *databaseDumper) plan(ctx context.Context, spec databaseDumpSpec) (*protocol.DatabaseRun, func(), error) {
	backup, err := d.repo.GetBackup(ctx, spec.BackupID)
	if err != nil {
		return nil, func() {}, fmt.Errorf("database_dump: %w", err)
	}
	if backup.DatabaseID != spec.DatabaseID {
		return nil, func() {}, fmt.Errorf(
			"database_dump: backup %s belongs to %s, not %s",
			backup.ID, backup.DatabaseID, spec.DatabaseID)
	}
	db, err := d.repo.GetDatabase(ctx, backup.DatabaseID)
	if err != nil {
		return nil, func() {}, fmt.Errorf("database_dump: %w", err)
	}
	srv, err := d.repo.GetServer(ctx, db.ServerID)
	if err != nil {
		return nil, func() {}, fmt.Errorf("database_dump: %w", err)
	}
	archive, err := d.archivePath(backup.ID, srv.Engine)
	if err != nil {
		return nil, func() {}, err
	}
	return d.engineRun(srv, db, archive)
}

// planServer builds the child payload of one full-instance export. The
// catalogue row is the source of truth: it must be an instance row for this
// server. The row's engine decides whether the child can dump the whole
// instance at all.
func (d *databaseDumper) planServer(ctx context.Context, spec databaseDumpSpec) (*protocol.DatabaseRun, func(), error) {
	backup, err := d.repo.GetBackup(ctx, spec.BackupID)
	if err != nil {
		return nil, func() {}, fmt.Errorf("%s: %w", databaseExportLabel, err)
	}
	if backup.Scope != databaserepo.BackupScopeInstance {
		return nil, func() {}, fmt.Errorf("%s: backup %s is a %s backup, not an instance backup",
			databaseExportLabel, backup.ID, backup.Scope)
	}
	if backup.ServerID != spec.ServerID {
		return nil, func() {}, fmt.Errorf("%s: backup %s belongs to server %s, not %s",
			databaseExportLabel, backup.ID, backup.ServerID, spec.ServerID)
	}
	srv, err := d.repo.GetServer(ctx, backup.ServerID)
	if err != nil {
		return nil, func() {}, fmt.Errorf("%s: %w", databaseExportLabel, err)
	}
	archive, err := d.archivePath(backup.ID, srv.Engine)
	if err != nil {
		return nil, func() {}, err
	}
	return d.instanceRun(srv, archive)
}

// databaseArchivePath is state/backups/database/<backup_id><ext>, derived from
// the agent root and the catalogue id only. The directory is created 0700
// before the child is started, so a dump cannot land in a wider directory.
func (d *databaseDumper) archivePath(backupID string, engine databaserepo.Engine) (string, error) {
	dir := filepath.Join(paths.Under(d.root).Backups(), databaseArchiveSegment)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("database_dump: create the archive directory: %w", err)
	}
	ext := databaseArchiveSuffix
	if engine == databaserepo.EngineSQLite {
		ext = databaseSQLiteSuffix
	}
	return filepath.Join(dir, backupID+ext), nil
}

// newRun is the payload every engine starts from. Staging names the child's
// temporary file next to the archive; PublishUser makes the finished dump
// readable by the panel account.
