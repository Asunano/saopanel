package logs

// Panel self-backup surface. It lives on the logs module because that module
// already owns the lifecycle/maintenance surface and is mounted behind the
// admin gate; the data itself is the panel's SQLite database.

import (
	"errors"
	"mime"
	"net/http"
	"os"
	"path/filepath"

	"saopanel/internal/core/approval"
	"saopanel/internal/core/audit"
	"saopanel/internal/selfbackup"
)

func (m *Module) handlePanelBackups(w http.ResponseWriter, _ *http.Request) {
	svc := m.backupService()
	if svc == nil {
		writeLogError(w, &logErr{code: "backup_unavailable", msg: "panel backup is not configured"})
		return
	}
	writeJSON(w, http.StatusOK, svc.Status())
}

func (m *Module) handlePanelBackupRun(w http.ResponseWriter, r *http.Request) {
	svc := m.backupService()
	if svc == nil {
		writeLogError(w, &logErr{code: "backup_unavailable", msg: "panel backup is not configured"})
		return
	}
	b, err := svc.Run(r.Context())
	if err != nil {
		if errors.Is(err, selfbackup.ErrBusy) {
			writeLogError(w, &logErr{code: "args_invalid", msg: "a backup is already running"})
			return
		}
		writeLogError(w, &logErr{code: "internal", msg: err.Error()})
		return
	}
	audit.Emit(r.Context(), audit.Event{
		Actor: approval.ActorFrom(r.Context()), Event: "panel.backup_requested", Module: Name,
		Path: b.Path, SHA256: b.SHA256,
	})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "backup": b})
}

func (m *Module) handlePanelBackupDownload(w http.ResponseWriter, r *http.Request) {
	svc := m.backupService()
	if svc == nil {
		writeLogError(w, &logErr{code: "backup_unavailable", msg: "panel backup is not configured"})
		return
	}
	path, err := svc.Resolve(r.URL.Query().Get("name"))
	if err != nil {
		writeLogError(w, &logErr{code: "not_found", msg: "backup not found"})
		return
	}
	f, err := os.Open(path)
	if err != nil {
		writeLogError(w, &logErr{code: "not_found", msg: "backup not found"})
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		writeLogError(w, &logErr{code: "internal", msg: err.Error()})
		return
	}
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{
		"filename": info.Name(),
	}))
	w.Header().Set("Content-Type", "application/octet-stream")
	audit.Emit(r.Context(), audit.Event{
		Actor: approval.ActorFrom(r.Context()), Event: "panel.backup_download", Module: Name,
		Path: filepath.Base(path),
	})
	http.ServeContent(w, r, info.Name(), info.ModTime(), f)
}
