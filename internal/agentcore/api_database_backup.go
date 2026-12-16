package agentcore

// P4d-5b: the byte half of the database backup surface — the download and the
// restore submit. api_database.go owns the path grammar and the catalogue reads;
// api_database_write.go owns the server and schema writes. This file owns the two
// routes that act on an archive: GET .../backups/{id}/download streams the file,
// POST .../backups/{id}/restore queues a database_import job.
//
// Decisions worth knowing:
//
//   - A download is a read: no approval token, no ETag (a backup has no
//     resource_version), and http.ServeContent owns Content-Length, HEAD, Range
//     and the conditional headers. The row must be ready and name a file inside
//     state/backups/database; anything else is a 409, never a read of the path
//     the row happens to carry.
//   - A restore is destructive (api_approval_tools.go): the body repeats the
//     backup id in confirm, the tool is database.restore, and the answer is 202
//     with the node job. db_restore.go runs it; this file only refuses a request
//     that cannot succeed (unknown row, row not ready, archive gone, the schema
//     busy).
//   - Busy means a queued or running dump OR restore of the same schema: an
//     import interleaved with a dump would describe a state neither of them took.

import (
	"encoding/json"
	"fmt"
	"mime"
	"net/http"
	"os"
	"strings"

	"saopanel/internal/core/databaserepo"
	"saopanel/internal/core/jobrepo"
	"saopanel/pkg/agentapi"
)

const (
	// The two action words that follow a backup id.
	databaseBackupDownloadRoute = "download"
	databaseBackupRestoreRoute  = "restore"

	// The two 409 codes of the byte routes: not_ready is a row with no archive
	// yet (queued, running, failed), archive_missing is a ready row whose file is
	// gone or outside the archive directory.
	codeDatabaseBackupNotReady       = "database_backup_not_ready"
	codeDatabaseBackupArchiveMissing = "database_backup_archive_missing"

	msgDatabaseBackupNotReady       = "the backup has no archive to serve or restore yet"
	msgDatabaseBackupArchiveMissing = "the backup archive is not available on this node"

	// databaseArchiveGzip is the type of a mysqldump/pg_dump archive; a sqlite
	// backup is the database file itself and has no better name than binary.
	databaseArchiveGzip   = "application/gzip"
	databaseArchiveBinary = "application/octet-stream"
)

// databaseRestoreAccepted is the 202 payload of a queued restore. The backup id
// is not repeated: the caller addressed it in the path and the job carries it.
type databaseRestoreAccepted struct {
	JobID string `json:"job_id"`
}

// routeDatabaseBackupPath owns /v1/database/backups/{id}[/download|restore].
// segs is what follows the collection: one segment is the catalogue item, two
// are the item plus an action word. An action this surface does not serve is a
// 404 on a claimed path, not another router's answer.
func (s *APIServer) routeDatabaseBackupPath(w http.ResponseWriter, r *http.Request,
	rid string, segs []string) {
	if len(segs) == 1 {
		s.routeDatabaseBackupItem(w, r, rid, segs[0])
		return
	}
	switch segs[1] {
	case databaseBackupDownloadRoute:
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			writeMethodNotAllowed(w, rid, "GET, HEAD")
			return
		}
		s.handleDatabaseBackupDownload(w, r, rid, segs[0])
	case databaseBackupRestoreRoute:
		s.routeDatabaseWrite(w, r, apiToolDatabaseRestore, http.MethodPost, rid,
			func(w http.ResponseWriter, r *http.Request, rid string) {
				s.handleDatabaseBackupRestore(w, r, rid, segs[0])
			})
	default:
		writeAPIError(w, http.StatusNotFound, "not_found", "no such endpoint", rid)
	}
}

// routeDatabaseBackupItem is the catalogue row itself: GET the read, DELETE the
// destructive retirement.
func (s *APIServer) routeDatabaseBackupItem(w http.ResponseWriter, r *http.Request, rid, id string) {
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		s.handleDatabaseBackupGet(w, r, rid, id)
	case http.MethodDelete:
		s.routeDatabaseWrite(w, r, apiToolDatabaseBackupDelete, http.MethodDelete, rid,
			func(w http.ResponseWriter, r *http.Request, rid string) {
				s.handleDatabaseBackupDelete(w, r, rid, id)
			})
	default:
		writeMethodNotAllowed(w, rid, "GET, HEAD, DELETE")
	}
}

// handleDatabaseBackupDownload answers GET/HEAD
// /v1/database/backups/{id}/download with the archive itself. The response is
// not an envelope: the success body is the file, and ServeContent answers HEAD,
// Range and the conditional headers from the open handle.
func (s *APIServer) handleDatabaseBackupDownload(w http.ResponseWriter, r *http.Request, rid, id string) {
	if !s.databaseReady(w, rid) {
		return
	}
	backup, ok := s.readDatabaseBackupReady(w, r, rid, id)
	if !ok {
		return
	}
	file, info, ok := s.openDatabaseArchive(w, rid, backup)
	if !ok {
		return
	}
	defer file.Close()
	w.Header().Set("Content-Type", databaseArchiveMediaType(info.Name()))
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment",
		map[string]string{"filename": info.Name()}))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	// ServeContent streams from the handle: Content-Length and Last-Modified come
	// from info, and the bytes never land in memory.
	http.ServeContent(w, r, info.Name(), info.ModTime(), file)
}

// handleDatabaseBackupRestore answers POST /v1/database/backups/{id}/restore
// with 202, Location and {job_id}. The approval gate has already checked the
// tool, the risk class and the body's confirm; this handler refuses a request
// whose row or schema cannot take the import, then queues the node job.
func (s *APIServer) handleDatabaseBackupRestore(w http.ResponseWriter, r *http.Request, rid, id string) {
	backup, ok := s.readDatabaseBackupReady(w, r, rid, id)
	if !ok {
		return
	}
	if _, err := databaseArchiveFile(s.agent.opts.Root, backup.Path); err != nil {
		writeDatabaseArchiveMissing(w, rid, backup)
		return
	}
	repo, ok := s.jobsRepo(w, rid)
	if !ok {
		return
	}
	// The same per-schema lock the dump submit takes: the busy check and the
	// insert must be one step, or two clicks queue two imports.
	unlock := lockDatabaseBackup(backup.DatabaseID)
	defer unlock()
	if !s.requireDatabaseIdle(w, r, rid, repo, backup.DatabaseID) {
		return
	}
	job, ok := s.queueDatabaseRestore(w, r, rid, repo, backup)
	if !ok {
		return
	}
	w.Header().Set("Location", apiPathJobs+"/"+job.ID)
	writeAPIJSON(w, http.StatusAccepted, agentapi.Envelope{
		OK: true, Data: databaseRestoreAccepted{JobID: job.ID}, RequestID: rid,
	})
}

// readDatabaseBackupReady resolves one catalogue row for the byte routes: an
// unknown id is 404, and a row that is not ready or names no file is 409, so a
// client never waits on a download or a restore for a dump that is still running.
func (s *APIServer) readDatabaseBackupReady(w http.ResponseWriter, r *http.Request,
	rid, id string) (databaserepo.Backup, bool) {
	backup, err := s.dbrepo.GetBackup(r.Context(), id)
	if err != nil {
		s.writeDatabaseReadError(w, rid, "get database backup "+id,
			codeDatabaseBackupNotFound, msgDatabaseBackupNotFound, err)
		return databaserepo.Backup{}, false
	}
	if backup.State != databaserepo.BackupReady || strings.TrimSpace(backup.Path) == "" {
		writeAPIErrorDetails(w, http.StatusConflict, codeDatabaseBackupNotReady,
			msgDatabaseBackupNotReady, rid,
			map[string]any{"backup": backup.ID, "state": string(backup.State)})
		return databaserepo.Backup{}, false
	}
	return backup, true
}

// openDatabaseArchive resolves the row's path through the archive guard and
// opens a regular file. A path outside state/backups/database is refused here,
// so a corrupted row cannot turn a download into a read of any file the agent
// can open. Lstat before Open is deliberate: opening a FIFO read-only blocks
// until a writer appears.
func (s *APIServer) openDatabaseArchive(w http.ResponseWriter, rid string,
	backup databaserepo.Backup) (*os.File, os.FileInfo, bool) {
	path, err := databaseArchiveFile(s.agent.opts.Root, backup.Path)
	if err != nil {
		writeDatabaseArchiveMissing(w, rid, backup)
		return nil, nil, false
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		writeDatabaseArchiveMissing(w, rid, backup)
		return nil, nil, false
	}
	file, err := os.Open(path)
	if err != nil {
		writeDatabaseArchiveMissing(w, rid, backup)
		return nil, nil, false
	}
	return file, info, true
}

// requireDatabaseIdle refuses a restore while a dump or another restore of the
// same schema is queued or running. Both kinds hold the schema: a dump that
// started first would describe a database this import is about to replace.
func (s *APIServer) requireDatabaseIdle(w http.ResponseWriter, r *http.Request,
	rid string, repo *jobrepo.Repo, databaseID string) bool {
	for _, kind := range []string{string(KindDatabaseDump), string(KindDatabaseImport)} {
		active, busy, err := repo.ActiveForTarget(r.Context(), kind, databaseID)
		if err != nil {
			s.writeJobStoreError(w, rid, "active database job lookup", err)
			return false
		}
		if busy {
			writeAPIErrorDetails(w, http.StatusConflict, "database_busy",
				fmt.Sprintf("another job for database %s is still queued or running", databaseID),
				rid, map[string]any{"job_id": active.ID})
			return false
		}
	}
	return true
}

// queueDatabaseRestore writes the database_import job. The spec repeats the two
// ids the executor re-reads from the registry; the archive path is not in it, so
// a job row never names a file the executor would trust.
func (s *APIServer) queueDatabaseRestore(w http.ResponseWriter, r *http.Request, rid string,
	repo *jobrepo.Repo, backup databaserepo.Backup) (jobrepo.Job, bool) {
	spec, err := json.Marshal(databaseDumpSpec{
		BackupID: backup.ID, DatabaseID: backup.DatabaseID,
		Operation: databaseRestoreOperation,
	})
	if err != nil {
		s.log.Error("agent api: marshal database restore spec", "backup", backup.ID, "err", err)
		writeAPIError(w, http.StatusInternalServerError, "internal",
			"cannot queue the database restore job", rid)
		return jobrepo.Job{}, false
	}
	job, err := repo.Create(r.Context(), jobrepo.Job{
		ID: "job_" + randomID(), Kind: string(KindDatabaseImport), Target: backup.DatabaseID,
		Priority: databaseBackupJobPriority, RuntimeMax: databaseBackupRuntimeMaxSec,
		SpecJSON: string(spec),
	})
	if err != nil {
		s.log.Error("agent api: queue database restore job", "backup", backup.ID,
			"rid", rid, "err", err)
		writeAPIError(w, http.StatusInternalServerError, "internal",
			"cannot queue the database restore job", rid)
		return jobrepo.Job{}, false
	}
	return job, true
}

// writeDatabaseArchiveMissing answers the ready-but-unservable row: the file is
// gone, is not a regular file, or does not live under the archive directory.
func writeDatabaseArchiveMissing(w http.ResponseWriter, rid string, backup databaserepo.Backup) {
	writeAPIErrorDetails(w, http.StatusConflict, codeDatabaseBackupArchiveMissing,
		msgDatabaseBackupArchiveMissing, rid,
		map[string]any{"backup": backup.ID, "path": backup.Path})
}

// databaseArchiveMediaType names the bytes by the file name the executor gave
// them: a gzip dump is application/gzip, a sqlite snapshot is the database file.
func databaseArchiveMediaType(name string) string {
	if strings.HasSuffix(strings.ToLower(name), ".gz") {
		return databaseArchiveGzip
	}
	return databaseArchiveBinary
}

// handleDatabaseBackupGet answers GET /v1/database/backups/{id}; a backup has no
// resource_version, so it has no ETag and no conditional form.
func (s *APIServer) handleDatabaseBackupGet(w http.ResponseWriter, r *http.Request, rid, id string) {
	if !s.databaseReady(w, rid) {
		return
	}
	row, err := s.dbrepo.GetBackup(r.Context(), id)
	if err != nil {
		s.writeDatabaseReadError(w, rid, "get database backup "+id,
			codeDatabaseBackupNotFound, msgDatabaseBackupNotFound, err)
		return
	}
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{
		OK: true, Data: apiDatabaseBackup(row), RequestID: rid,
	})
}
