package agentcore

// P9-2 M-4: the queue half of a schema export. It is shared with the backups
// collection and kept beside the transfer dispatcher.

import (
	"fmt"
	"net/http"

	"saopanel/internal/core/databaserepo"
)

// queueSchemaDump is the schema lookup, per-database lock, busy check and
// queued row the backups and export routes share. The two routes differ only in
// the 202 payload: a backup answers ids, an export also names the download.
func (s *APIServer) queueSchemaDump(w http.ResponseWriter, r *http.Request,
	rid, databaseID string) (databaserepo.Backup, string, bool) {
	row, err := s.dbrepo.GetDatabase(r.Context(), databaseID)
	if err != nil {
		s.writeDatabaseWriteError(w, rid, "get database "+databaseID,
			codeDatabaseNotFound, msgDatabaseNotFound, err)
		return databaserepo.Backup{}, "", false
	}
	var in databaseBackupBody
	if !decodeDatabaseBody(w, r, rid, &in, true) {
		return databaserepo.Backup{}, "", false
	}
	unlock := lockDatabaseBackup(row.ID)
	defer unlock()
	repo, ok := s.jobsRepo(w, rid)
	if !ok {
		return databaserepo.Backup{}, "", false
	}
	active, busy, err := repo.ActiveForTarget(r.Context(), string(KindDatabaseDump), row.ID)
	if err != nil {
		s.writeJobStoreError(w, rid, "active database dump lookup", err)
		return databaserepo.Backup{}, "", false
	}
	if busy {
		writeAPIErrorDetails(w, http.StatusConflict, "database_busy",
			fmt.Sprintf("another dump for database %s is still queued or running", row.ID),
			rid, map[string]any{"job_id": active.ID})
		return databaserepo.Backup{}, "", false
	}
	return s.queueDatabaseBackup(w, r, rid, repo, row, in)
}
