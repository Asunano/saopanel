package agentcore

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"saopanel/internal/selfbackup"
	"saopanel/pkg/agentapi"
)

const (
	apiPathPanelBackups    = "/v1/logs/panel-backups"
	apiPathPanelBackupRun  = "/v1/logs/panel-backups/run"
	apiPathPanelBackupDown = "/v1/logs/panel-backups/download"
)

func init() { writeToolMethod[apiToolPanelBackupRun] = http.MethodPost }

func (s *APIServer) backupsOr503(w http.ResponseWriter, rid string) *selfbackup.Service {
	if s.backups == nil {
		writeAPIError(w, http.StatusServiceUnavailable, "backup_unavailable",
			"panel backups are not configured on this agent", rid)
		return nil
	}
	return s.backups
}

func (s *APIServer) handlePanelBackupsStatus(w http.ResponseWriter, r *http.Request, rid string) {
	svc := s.backupsOr503(w, rid)
	if svc == nil {
		return
	}
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{OK: true, Data: svc.Status(), RequestID: rid})
}

func (s *APIServer) handlePanelBackupRun(w http.ResponseWriter, r *http.Request, rid string) {
	svc := s.backupsOr503(w, rid)
	if svc == nil {
		return
	}
	b, err := svc.Run(r.Context())
	if err != nil {
		writeAPIError(w, http.StatusConflict, "backup_busy", err.Error(), rid)
		return
	}
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{OK: true, Data: b, RequestID: rid})
}

func (s *APIServer) handlePanelBackupDownload(w http.ResponseWriter, r *http.Request, rid string) {
	svc := s.backupsOr503(w, rid)
	if svc == nil {
		return
	}
	name := filepath.Base(strings.TrimSpace(r.URL.Query().Get("name")))
	if name == "" || name == "." || name == ".." || !strings.HasPrefix(name, "panel-") || !strings.HasSuffix(name, ".db") {
		writeAPIError(w, http.StatusUnprocessableEntity, "args_invalid", "invalid backup name", rid)
		return
	}
	list, err := svc.List()
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal", err.Error(), rid)
		return
	}
	for _, b := range list {
		if b.Name == name {
			f, err := os.Open(b.Path)
			if err != nil {
				writeAPIError(w, http.StatusNotFound, "not_found", "backup file is missing", rid)
				return
			}
			defer f.Close()
			info, err := f.Stat()
			if err != nil {
				writeAPIError(w, http.StatusInternalServerError, "internal", err.Error(), rid)
				return
			}
			w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
			http.ServeContent(w, r, name, info.ModTime(), f)
			return
		}
	}
	writeAPIError(w, http.StatusNotFound, "not_found", "backup not found", rid)
}

func (s *APIServer) routePanelBackups(w http.ResponseWriter, r *http.Request, rid string) bool {
	switch r.URL.Path {
	case apiPathPanelBackups:
		if requireGET(w, r, rid) {
			s.handlePanelBackupsStatus(w, r, rid)
		}
		return true
	case apiPathPanelBackupRun:
		if r.Method != http.MethodPost {
			writeMethodNotAllowed(w, rid, http.MethodPost)
			return true
		}
		s.runWrite(w, r, apiToolPanelBackupRun, rid, s.handlePanelBackupRun)
		return true
	case apiPathPanelBackupDown:
		if requireGET(w, r, rid) {
			s.handlePanelBackupDownload(w, r, rid)
		}
		return true
	}
	return false
}
