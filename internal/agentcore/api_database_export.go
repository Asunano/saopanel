package agentcore

// P9-2 M-4: the export and import half of the database surface.
//
//   - POST /v1/database/databases/{id}/export queues one schema dump. It is the
//     same dump the backups collection already queues; the route exists because
//     "export SQL" is the action the page offers, and it answers with the
//     download address as well as the ids.
//   - POST /v1/database/servers/{id}/export queues one full-instance dump. The
//     archive covers every schema plus the engine's global objects
//     (mysqldump --all-databases / pg_dumpall) and is catalogued with scope
//     instance so it never appears in a schema's backup list.
//   - GET /v1/database/servers/{id}/backups lists that instance catalogue;
//     download and delete are the existing /v1/database/backups/{id} routes.
//   - GET /v1/database/imports names the staging directory the browser uploads
//     an SQL file into. The upload itself is the file surface (streamed,
//     chunked above 64 MiB); this surface only says where.
//   - POST /v1/database/databases/{id}/import queues an import of one staged
//     file. It is destructive and repeats the database id in confirm; the
//     executor re-checks that the path is still inside the import directory.
//
// No row editor exists here and none is added: an export is a dump, an import
// is a whole-file apply, and both use the packaged dump/import clients.

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"saopanel/internal/core/databaserepo"
	"saopanel/internal/core/jobrepo"
	"saopanel/internal/paths"
	"saopanel/pkg/agentapi"
)

const (
	// databaseImportSegment is the one directory under state/backups/database
	// that holds uploaded SQL files waiting for an import. A file here is not a
	// retained backup: the import job removes it after the run.
	databaseImportSegment = "imports"
	// databaseImportSuffix is the name the page stages under. The executor reads
	// the content, not the suffix; gzip is detected from the bytes.
	databaseImportSuffix = ".sql"
	// codeDatabaseExportUnsupported and codeDatabaseImportUnsupported are the
	// 409s of an engine this surface cannot dump or import as a whole.
	codeDatabaseExportUnsupported = "database_export_unsupported"
	codeDatabaseImportUnsupported = "database_import_unsupported"
	msgDatabaseExportUnsupported  = "full-instance export is supported for MariaDB and PostgreSQL only"
	msgDatabaseImportUnsupported  = "file import is supported for MariaDB and PostgreSQL only"
	// codeDatabaseImportFileMissing is a staged file the import cannot read: it
	// is absent, not regular, empty, or outside the import directory.
	codeDatabaseImportFileMissing = "database_import_file_missing"
	msgDatabaseImportFileMissing  = "the staged SQL file is not available in the import directory"
)

// databaseExportBody is the optional display name of one export. Id, path and
// state are server-owned; size and hash belong to the dump job.
type databaseExportBody struct {
	Name string `json:"name"`
}

// databaseImportBody is the request of one file import: the staged absolute
// path, the optional display name, and the confirmation that repeats the target
// database id. The id and path are both re-read before the job is queued.
type databaseImportBody struct {
	Path    string `json:"path"`
	Name    string `json:"name"`
	Confirm string `json:"confirm"`
}

// databaseImportAccepted is the 202 payload of a queued import.
type databaseImportAccepted struct {
	JobID string `json:"job_id"`
}

// databaseExportAccepted is the 202 payload of a queued export. It is the same
// shape the backups collection answers: the job to follow and the row a
// finished archive is downloaded by.
type databaseExportAccepted struct {
	JobID        string `json:"job_id"`
	BackupID     string `json:"backup_id"`
	DownloadPath string `json:"download_path"`
}

// handleDatabaseExport answers POST /v1/database/databases/{id}/export. A schema
// export is the existing queued dump; the answer adds the download address the
// page needs and keeps the backups route as the catalogue read.
func (s *APIServer) handleDatabaseExport(w http.ResponseWriter, r *http.Request, rid, databaseID string) {
	stored, jobID, ok := s.queueSchemaDump(w, r, rid, databaseID)
	if !ok {
		return
	}
	w.Header().Set("Location", apiPathJobs+"/"+jobID)
	writeAPIJSON(w, http.StatusAccepted, agentapi.Envelope{
		OK: true, Data: databaseExportAccepted{
			JobID: jobID, BackupID: stored.ID,
			DownloadPath: apiPathDatabaseBackups + "/" + stored.ID + "/download",
		}, RequestID: rid,
	})
}

// handleDatabaseInstanceExport answers POST /v1/database/servers/{id}/export
// with 202, Location and the accepted pair. The row is written first and
// removed again if the job cannot be created, like every other queue path.
func (s *APIServer) handleDatabaseInstanceExport(w http.ResponseWriter, r *http.Request, rid, serverID string) {
	srv, err := s.dbrepo.GetServer(r.Context(), serverID)
	if err != nil {
		s.writeDatabaseWriteError(w, rid, "get database server "+serverID,
			codeDatabaseServerNotFound, msgDatabaseServerNotFound, err)
		return
	}
	if srv.Engine != databaserepo.EngineMariaDB && srv.Engine != databaserepo.EnginePostgreSQL {
		writeAPIErrorDetails(w, http.StatusConflict, codeDatabaseExportUnsupported,
			msgDatabaseExportUnsupported, rid, map[string]any{"engine": string(srv.Engine)})
		return
	}
	var in databaseExportBody
	if !decodeDatabaseBody(w, r, rid, &in, true) {
		return
	}
	unlock := lockDatabaseBackup("instance:" + srv.ID)
	defer unlock()
	repo, ok := s.jobsRepo(w, rid)
	if !ok {
		return
	}
	if !s.requireDatabaseIdle(w, r, rid, repo, srv.ID) {
		return
	}
	stored, jobID, ok := s.queueInstanceExport(w, r, rid, repo, srv, in)
	if !ok {
		return
	}
	w.Header().Set("Location", apiPathJobs+"/"+jobID)
	writeAPIJSON(w, http.StatusAccepted, agentapi.Envelope{
		OK: true, Data: databaseExportAccepted{
			JobID: jobID, BackupID: stored.ID,
			DownloadPath: apiPathDatabaseBackups + "/" + stored.ID + "/download",
		}, RequestID: rid,
	})
}

// queueInstanceExport writes the queued instance row and its database_dump job.
// A failed job insert removes the row again, so a catalogue entry never claims
// an archive no job will make.
func (s *APIServer) queueInstanceExport(w http.ResponseWriter, r *http.Request, rid string,
	repo *jobrepo.Repo, srv databaserepo.Server, in databaseExportBody) (databaserepo.Backup, string, bool) {
	id := databaseBackupIDPrefix + randomID()
	name := strings.TrimSpace(in.Name)
	if name == "" {
		name = srv.Name + "-instance-" + s.now().UTC().Format("20060102-150405")
	}
	stored, err := s.dbrepo.CreateBackup(r.Context(), databaserepo.Backup{
		ID: id, ServerID: srv.ID, Name: name,
		Scope: databaserepo.BackupScopeInstance, State: databaserepo.BackupQueued,
	})
	if err != nil {
		s.writeDatabaseWriteError(w, rid, "create instance backup "+id,
			codeDatabaseBackupNotFound, msgDatabaseBackupNotFound, err)
		return databaserepo.Backup{}, "", false
	}
	spec, err := json.Marshal(databaseDumpSpec{
		BackupID: stored.ID, ServerID: srv.ID, Operation: databaseExportOperation,
	})
	var job jobrepo.Job
	if err == nil {
		job, err = repo.Create(r.Context(), jobrepo.Job{
			ID: "job_" + randomID(), Kind: string(KindDatabaseDump), Target: srv.ID,
			Priority: databaseBackupJobPriority, RuntimeMax: databaseBackupRuntimeMaxSec,
			SpecJSON: string(spec),
		})
	}
	if err != nil {
		s.log.Error("agent api: queue instance export job", "backup", id, "rid", rid, "err", err)
		if delErr := s.dbrepo.DeleteBackup(context.WithoutCancel(r.Context()), id); delErr != nil {
			s.log.Warn("agent api: remove instance backup after a failed queue", "backup", id, "err", delErr)
		}
		writeAPIError(w, http.StatusInternalServerError, "internal",
			"cannot queue the instance export job", rid)
		return databaserepo.Backup{}, "", false
	}
	return stored, job.ID, true
}

// handleDatabaseInstanceBackupList answers GET
// /v1/database/servers/{id}/backups. The server row is read first so an unknown
// id is 404 rather than an empty list that looks like a server with no dumps.
func (s *APIServer) handleDatabaseInstanceBackupList(w http.ResponseWriter, r *http.Request, rid, serverID string) {
	if _, err := s.dbrepo.GetServer(r.Context(), serverID); err != nil {
		s.writeDatabaseReadError(w, rid, "get database server "+serverID,
			codeDatabaseServerNotFound, msgDatabaseServerNotFound, err)
		return
	}
	rows, err := s.dbrepo.ListInstanceBackups(r.Context(), serverID)
	if err != nil {
		s.writeDatabaseReadError(w, rid, "list instance backups of "+serverID,
			codeDatabaseUnavailable, "cannot read the database backup catalogue", err)
		return
	}
	items := make([]agentapi.DatabaseBackup, 0, len(rows))
	for _, row := range rows {
		items = append(items, apiDatabaseBackup(row))
	}
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{
		OK: true, Data: agentapi.DatabaseBackupList{Items: items}, RequestID: rid,
	})
}

// handleDatabaseImportTarget answers GET /v1/database/imports with the absolute
// directory the page uploads into. Creating it here means a fresh node answers
// a usable path instead of a directory the browser has to guess.
func (s *APIServer) handleDatabaseImportTarget(w http.ResponseWriter, r *http.Request, rid string) {
	dir, err := databaseImportDir(s.agent.opts.Root)
	if err != nil {
		s.log.Error("agent api: create database import directory", "rid", rid, "err", err)
		writeAPIError(w, http.StatusInternalServerError, "internal",
			"cannot prepare the database import directory", rid)
		return
	}
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{
		OK: true, Data: databaseImportTarget{Dir: dir}, RequestID: rid,
	})
}

// databaseImportTarget is the read DTO of GET /v1/database/imports.
type databaseImportTarget struct {
	Dir string `json:"dir"`
}

// handleDatabaseImport answers POST /v1/database/databases/{id}/import with 202
// and the node job. The approval gate has already checked the destructive tool
// and the body's confirm; this handler refuses a request whose engine, file or
// busy state cannot take the import, then queues the job.
func (s *APIServer) handleDatabaseImport(w http.ResponseWriter, r *http.Request, rid, databaseID string) {
	row, err := s.dbrepo.GetDatabase(r.Context(), databaseID)
	if err != nil {
		s.writeDatabaseWriteError(w, rid, "get database "+databaseID,
			codeDatabaseNotFound, msgDatabaseNotFound, err)
		return
	}
	srv, err := s.dbrepo.GetServer(r.Context(), row.ServerID)
	if err != nil {
		s.writeDatabaseWriteError(w, rid, "get database server "+row.ServerID,
			codeDatabaseServerNotFound, msgDatabaseServerNotFound, err)
		return
	}
	if srv.Engine != databaserepo.EngineMariaDB && srv.Engine != databaserepo.EnginePostgreSQL {
		writeAPIErrorDetails(w, http.StatusConflict, codeDatabaseImportUnsupported,
			msgDatabaseImportUnsupported, rid, map[string]any{"engine": string(srv.Engine)})
		return
	}
	var in databaseImportBody
	if !decodeDatabaseBody(w, r, rid, &in, false) {
		return
	}
	archive, ok := databaseImportArchive(s.agent.opts.Root, in.Path)
	if !ok {
		writeAPIError(w, http.StatusConflict, codeDatabaseImportFileMissing,
			msgDatabaseImportFileMissing, rid)
		return
	}
	unlock := lockDatabaseBackup(row.ID)
	defer unlock()
	repo, ok := s.jobsRepo(w, rid)
	if !ok {
		return
	}
	if !s.requireDatabaseIdle(w, r, rid, repo, row.ID) {
		return
	}
	importID := databaseBackupIDPrefix + randomID()
	spec, err := json.Marshal(databaseImportSpec{
		DatabaseID: row.ID, Path: archive, Operation: databaseImportOperation,
	})
	var job jobrepo.Job
	if err == nil {
		job, err = repo.Create(r.Context(), jobrepo.Job{
			ID: "job_" + importID, Kind: string(KindDatabaseImport), Target: row.ID,
			Priority: databaseBackupJobPriority, RuntimeMax: databaseBackupRuntimeMaxSec,
			SpecJSON: string(spec),
		})
	}
	if err != nil {
		s.log.Error("agent api: queue database import job", "database", row.ID, "rid", rid, "err", err)
		writeAPIError(w, http.StatusInternalServerError, "internal",
			"cannot queue the database import job", rid)
		return
	}
	w.Header().Set("Location", apiPathJobs+"/"+job.ID)
	writeAPIJSON(w, http.StatusAccepted, agentapi.Envelope{
		OK: true, Data: databaseImportAccepted{JobID: job.ID}, RequestID: rid,
	})
}

// databaseImportDir is the one directory an import may read from, created 0700.
func databaseImportDir(root string) (string, error) {
	dir := filepath.Join(paths.Under(root).Backups(), databaseArchiveSegment, databaseImportSegment)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	return dir, nil
}

// databaseImportArchive resolves a requested path to a regular file directly
// inside the import directory. The browser received that directory from this
// surface, but the path is still re-checked here: a job row must never name a
// file outside it, and a symlink must not turn it into one.
func databaseImportArchive(root, requested string) (string, bool) {
	dir, err := databaseImportDir(root)
	if err != nil {
		return "", false
	}
	path := strings.TrimSpace(requested)
	if path == "" {
		return "", false
	}
	if !filepath.IsAbs(path) {
		return "", false
	}
	path = filepath.Clean(path)
	rel, err := filepath.Rel(dir, path)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", false
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 {
		return "", false
	}
	return path, true
}

// routeDatabaseTransfer owns the M-4 shapes: the instance catalogue, the two
// export routes, the uploaded import and the staging-directory read. It is a
// separate dispatcher so routeDatabase stays inside the line budget and the
// transfer surface's method split lives beside its handlers.
func (s *APIServer) routeDatabaseTransfer(w http.ResponseWriter, r *http.Request,
	rid string, segs []string) bool {
	switch {
	case len(segs) == 3 && segs[0] == databaseRouteServers && segs[2] == databaseRouteBackups:
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			writeMethodNotAllowed(w, rid, "GET, HEAD")
			return true
		}
		s.handleDatabaseInstanceBackupList(w, r, rid, segs[1])
	case len(segs) == 3 && segs[0] == databaseRouteServers && segs[2] == databaseRouteExport:
		s.routeDatabaseWrite(w, r, apiToolDatabaseExport, http.MethodPost, rid,
			func(w http.ResponseWriter, r *http.Request, rid string) {
				s.handleDatabaseInstanceExport(w, r, rid, segs[1])
			})
	case len(segs) == 3 && segs[0] == databaseRouteDatabases && segs[2] == databaseRouteExport:
		s.routeDatabaseWrite(w, r, apiToolDatabaseExport, http.MethodPost, rid,
			func(w http.ResponseWriter, r *http.Request, rid string) {
				s.handleDatabaseExport(w, r, rid, segs[1])
			})
	case len(segs) == 3 && segs[0] == databaseRouteDatabases && segs[2] == databaseRouteImport:
		s.routeDatabaseWrite(w, r, apiToolDatabaseImport, http.MethodPost, rid,
			func(w http.ResponseWriter, r *http.Request, rid string) {
				s.handleDatabaseImport(w, r, rid, segs[1])
			})
	case len(segs) == 1 && segs[0] == databaseRouteImports:
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			writeMethodNotAllowed(w, rid, "GET, HEAD")
			return true
		}
		s.handleDatabaseImportTarget(w, r, rid)
	default:
		return false
	}
	return true
}
