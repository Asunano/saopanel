package agentcore

// P9-2 M-4: the executor half of an uploaded-file import.
//
// A restore reads a retained catalogue row; an import reads one file the
// browser staged under state/backups/database/imports. The registry row is still
// the source of truth: the database and its server are read again, and the path
// is re-checked against the import directory before a scope starts. The job
// removes the staged file after the run, so an upload is consumed once and never
// becomes a backup the catalogue does not know about.
//
// The import uses the same child path as a restore (KindDatabaseImport):
// databaseImportRun takes a pre-restore safety dump and applies the file, with
// the same rollback-on-failure behaviour. The only difference is the verb the
// payload carries ("import") and that no catalogue row participates.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"saopanel/internal/core/databaserepo"
	"saopanel/pkg/protocol"
)

// databaseImportSpec is the spec_json of an uploaded-file import. It is a
// different shape from a restore's spec: no backup id, one absolute path that
// must stay inside the import directory.
type databaseImportSpec struct {
	DatabaseID string `json:"database_id"`
	Path       string `json:"path"`
	Operation  string `json:"operation"`
}

// parseDatabaseImportSpec decodes one import row and refuses a row that names
// no schema, no file, a path separator in the schema id, or a different verb.
func parseDatabaseImportSpec(raw, target string) (databaseImportSpec, error) {
	var spec databaseImportSpec
	if strings.TrimSpace(raw) == "" {
		return spec, fmt.Errorf("%s: job spec is empty", databaseImportLabel)
	}
	if err := json.Unmarshal([]byte(raw), &spec); err != nil {
		return spec, fmt.Errorf("%s: parse job spec: %w", databaseImportLabel, err)
	}
	if err := databaseBackupSpecID(databaseImportLabel, "database_id", spec.DatabaseID); err != nil {
		return spec, err
	}
	if target != "" && spec.DatabaseID != target {
		return spec, fmt.Errorf("%s: database_id %q does not match job target %q",
			databaseImportLabel, spec.DatabaseID, target)
	}
	if strings.TrimSpace(spec.Path) == "" {
		return spec, fmt.Errorf("%s: job spec has no path", databaseImportLabel)
	}
	if strings.Contains(spec.Path, "\x00") {
		return spec, fmt.Errorf("%s: path contains a NUL byte", databaseImportLabel)
	}
	if spec.Operation != databaseImportOperation {
		return spec, fmt.Errorf("%s: operation must be %q, not %q",
			databaseImportLabel, databaseImportOperation, spec.Operation)
	}
	return spec, nil
}

// importExecutor is the one executor registered for KindDatabaseImport. The spec
// verb decides between a catalogue restore and an uploaded-file import; both run
// the same child kind but have different sources and state machines.
func (d *databaseDumper) importExecutor(a *Agent) JobExecutor {
	return func(ctx context.Context, jc *JobContext) (Result, error) {
		if d.repo == nil || d.root == "" {
			return Result{}, errors.New(
				"database_import: the database registry is not configured on this agent")
		}
		if a == nil {
			return Result{}, errors.New("database_import: no agent to run the job")
		}
		d.run = a.runScopedJob
		var probe struct {
			Operation string `json:"operation"`
		}
		if err := json.Unmarshal([]byte(jc.Job.SpecJSON), &probe); err != nil {
			return Result{}, fmt.Errorf("database_import: parse job spec: %w", err)
		}
		if probe.Operation == databaseImportOperation {
			return d.executeUploadImport(ctx, jc)
		}
		return d.executeRestore(ctx, jc)
	}
}

// executeUploadImport is the row's whole life: parse, plan, scope. There is no
// catalogue row to fail: the job result is the record, and the child removes the
// staged file even when the apply fails.
func (d *databaseDumper) executeUploadImport(ctx context.Context, jc *JobContext) (Result, error) {
	spec, err := parseDatabaseImportSpec(jc.Job.SpecJSON, jc.Job.Target)
	if err != nil {
		return Result{}, err
	}
	run, cleanup, err := d.planUploadImport(ctx, spec)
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
			msg = "database import failed"
		}
		return Result{ExitCode: res.ExitCode}, errors.New(msg)
	}
	return Result{ExitCode: res.ExitCode}, nil
}

// planUploadImport reads the schema and its server, re-checks the staged path
// and builds the child payload. The archive is the uploaded file; the child
// keeps a pre-import safety dump next to it and removes both on success.
func (d *databaseDumper) planUploadImport(ctx context.Context,
	spec databaseImportSpec) (*protocol.DatabaseRun, func(), error) {
	db, err := d.repo.GetDatabase(ctx, spec.DatabaseID)
	if err != nil {
		return nil, func() {}, fmt.Errorf("%s: %w", databaseImportLabel, err)
	}
	srv, err := d.repo.GetServer(ctx, db.ServerID)
	if err != nil {
		return nil, func() {}, fmt.Errorf("%s: %w", databaseImportLabel, err)
	}
	if srv.Engine == databaserepo.EngineSQLite {
		return nil, func() {}, fmt.Errorf(
			"%s: sqlite has no file import; register a MariaDB or PostgreSQL server", databaseImportLabel)
	}
	archive, ok := databaseImportArchive(d.root, spec.Path)
	if !ok {
		return nil, func() {}, fmt.Errorf(
			"%s: the staged file is not a regular file inside the import directory", databaseImportLabel)
	}
	run, cleanup, err := d.engineRun(srv, db, archive)
	if err != nil {
		return nil, func() {}, err
	}
	run.Operation = databaseImportOperation
	// The child defaults the safety copy to <archive>.safety when Staging is
	// empty; a dump's .tmp name is not a restore staging file.
	run.Staging = ""
	return run, cleanup, nil
}
