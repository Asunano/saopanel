package database

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	bkp "saopanel/internal/backup"
	"saopanel/internal/core/approval"
	"saopanel/internal/jobs"
	"saopanel/internal/paths"
)

// maxImportBytes bounds an uploaded SQL file. The file is streamed to the
// panel data dir, so a larger upload must be rejected before it can eat the
// disk. Import is only available for MySQL and Postgres; SQLite restore stays
// the backup path.
const maxImportBytes = 512 << 20

const importTool = "database.import"

// importArgs is the exact approval payload. A struct (not a map) keeps the
// JSON field order stable, so the hash minted by ImportApproval is the hash
// StartImport consumes.
type importArgs struct {
	ID       string `json:"id"`
	Filename string `json:"filename"`
	Database string `json:"database"`
}

// ImportApproval mints the destructive approval for one uploaded file. The
// typed target database name is the human confirmation; the nonce is bound to
// the source, the file name and the target database.
func (m *Module) ImportApproval(ctx context.Context, id, filename, confirm string) (string, error) {
	if err := requireAdmin(ctx); err != nil {
		return "", err
	}
	src, err := m.managedSource(ctx, id)
	if err != nil {
		return "", err
	}
	if src.Engine == engineSQLite {
		return "", coded(CodeManagementUnsupported, "SQLite import is not supported yet; restore a backup instead")
	}
	filename, err = cleanImportName(filename)
	if err != nil {
		return "", err
	}
	target, err := targetDatabase(src)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(confirm) != target {
		return "", coded(CodeConfirmInvalid, "confirm must equal the target database name")
	}
	if m.deps.Approvals == nil {
		return "", coded(CodeApprovalRequired, "approvals are not wired")
	}
	payload, _ := json.Marshal(importArgs{ID: id, Filename: filename, Database: target})
	a, err := m.deps.Approvals.Create(ctx, approval.Request{
		Tool: importTool, ArgsHash: approval.HashArgs(importTool, payload),
		Risk: "write", Actor: actor(ctx), Reason: "database import",
	})
	if err != nil {
		return "", err
	}
	approved, err := m.deps.Approvals.Approve(ctx, a.ID, actor(ctx))
	if err != nil {
		return "", err
	}
	m.audit(ctx, "database.import_approval", id, src.Engine, map[string]any{"filename": filename})
	return approved.Nonce, nil
}

// StartImport streams one SQL file into the panel's staging area, consumes the
// approval minted for the same source/file/target, and submits the import job.
// The staged file is deleted by the job whether the import succeeds or fails.
func (m *Module) StartImport(ctx context.Context, id, filename, nonce string, body io.Reader, size int64) (jobs.Job, error) {
	src, target, filename, err := m.prepareImport(ctx, id, filename, size)
	if err != nil {
		return jobs.Job{}, err
	}
	staged, n, err := m.stageImportUpload(src.ID, body, size)
	if err != nil {
		return jobs.Job{}, err
	}
	payload, _ := json.Marshal(importArgs{ID: id, Filename: filename, Database: target})
	if _, err := m.deps.Approvals.Consume(ctx, nonce, importTool, approval.HashArgs(importTool, payload)); err != nil {
		discardPanelTemp(staged)
		return jobs.Job{}, coded(CodeApprovalRequired, "import approval is required or invalid")
	}
	job, err := m.submitImport(ctx, src, staged, filename, n)
	if err != nil {
		discardPanelTemp(staged)
		return jobs.Job{}, err
	}
	return job, nil
}

func (m *Module) prepareImport(ctx context.Context, id, filename string, size int64) (Source, string, string, error) {
	if err := requireAdmin(ctx); err != nil {
		return Source{}, "", "", err
	}
	src, err := m.managedSource(ctx, id)
	if err != nil {
		return Source{}, "", "", err
	}
	if src.Engine == engineSQLite {
		return Source{}, "", "", coded(CodeManagementUnsupported, "SQLite import is not supported yet; restore a backup instead")
	}
	filename, err = cleanImportName(filename)
	if err != nil {
		return Source{}, "", "", err
	}
	target, err := targetDatabase(src)
	if err != nil {
		return Source{}, "", "", err
	}
	if size > maxImportBytes {
		return Source{}, "", "", coded(CodeImportTooLarge, "import file is larger than the 512 MiB limit")
	}
	if m.deps.Approvals == nil {
		return Source{}, "", "", coded(CodeApprovalRequired, "approvals are not wired")
	}
	if m.deps.Jobs == nil {
		return Source{}, "", "", coded(CodeJobsUnavailable, "database import jobs are unavailable")
	}
	if strings.TrimSpace(m.deps.DataDir) == "" {
		return Source{}, "", "", coded(CodeNoStore, "this panel has no import directory")
	}
	return src, target, filename, nil
}

func (m *Module) submitImport(ctx context.Context, src Source, staged, filename string, n int64) (jobs.Job, error) {
	run, secretCleanup, err := m.databaseRun(ctx, src, "import", staged, staged+".safety.sql")
	if err != nil {
		return jobs.Job{}, err
	}
	run.Keep = 0 // never prune another in-flight upload
	job, _, err := m.deps.Jobs.Submit(ctx, jobs.Spec{
		Kind: jobs.KindDatabaseImport, Target: src.ID, Priority: jobs.PriorityManual,
		RuntimeMaxSec: 1800, IdempotencyKey: "database_import:" + src.ID + ":" + filepath.Base(staged),
		Database: run,
	})
	if err != nil {
		secretCleanup()
		return jobs.Job{}, err
	}
	m.audit(ctx, "database.import", src.ID, src.Engine, map[string]any{
		"job": job.ID, "filename": filename, "bytes": n,
	})
	return job, nil
}

func (m *Module) stageImportUpload(id string, body io.Reader, size int64) (string, int64, error) {
	dir := filepath.Join(paths.Under(m.deps.DataDir).Work(), "db-imports")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", 0, coded(CodeSecretCleanup, "cannot create database import directory")
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return "", 0, coded(CodeSecretCleanup, "cannot secure database import directory")
	}
	if size > 0 {
		if err := bkp.CheckDisk(dir, size); err != nil {
			return "", 0, coded(CodeImportInvalid, "insufficient disk for database import")
		}
	}
	tmp, err := os.CreateTemp(dir, id+"-*.sql")
	if err != nil {
		return "", 0, coded(CodeSecretCleanup, "cannot create database import file")
	}
	staged := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		discardPanelTemp(staged)
	}
	if err := tmp.Chmod(0o600); err != nil {
		cleanup()
		return "", 0, coded(CodeSecretCleanup, "cannot secure database import file")
	}
	n, copyErr := io.Copy(tmp, io.LimitReader(body, maxImportBytes+1))
	if copyErr != nil {
		cleanup()
		var maxErr *http.MaxBytesError
		if errors.As(copyErr, &maxErr) || n > maxImportBytes {
			return "", 0, coded(CodeImportTooLarge, "import file is larger than the 512 MiB limit")
		}
		return "", 0, coded(CodeImportInvalid, "cannot store the import file")
	}
	if n > maxImportBytes {
		cleanup()
		return "", 0, coded(CodeImportTooLarge, "import file is larger than the 512 MiB limit")
	}
	if n == 0 {
		cleanup()
		return "", 0, coded(CodeImportInvalid, "import file is empty")
	}
	if err := tmp.Sync(); err != nil {
		cleanup()
		return "", 0, coded(CodeSecretCleanup, "cannot flush the import file")
	}
	if err := tmp.Close(); err != nil {
		discardPanelTemp(staged)
		return "", 0, coded(CodeSecretCleanup, "cannot close the import file")
	}
	return staged, n, nil
}

func targetDatabase(src Source) (string, error) {
	if strings.TrimSpace(src.Database) != "" {
		return src.Database, nil
	}
	if src.DSNRedacted != "" {
		if info, err := remoteDialInfo(src.Engine, src.DSNRedacted); err == nil && info.Database != "" {
			return info.Database, nil
		}
	}
	return "", coded(CodeImportInvalid, "the source has no target database")
}

func cleanImportName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 160 || filepath.Base(name) != name ||
		strings.ContainsAny(name, "/\\\x00\r\n") {
		return "", coded(CodeImportInvalid, "invalid import file name")
	}
	if !strings.HasSuffix(strings.ToLower(name), ".sql") {
		return "", coded(CodeImportInvalid, "import file must end in .sql")
	}
	return name, nil
}
