package database

import (
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"os"
	"strings"
)

func (m *Module) handleServerBackups(w http.ResponseWriter, r *http.Request) {
	res, err := m.ListServerBackups(r.Context(), pathID(r), r.PathValue("name"))
	if err != nil {
		writeDatabaseError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (m *Module) handleCreateServerBackup(w http.ResponseWriter, r *http.Request) {
	var in CreateServerBackupInput
	_ = json.NewDecoder(io.LimitReader(r.Body, 8<<10)).Decode(&in)
	job, backup, err := m.CreateServerBackup(r.Context(), pathID(r), r.PathValue("name"), in)
	if err != nil {
		writeDatabaseError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"job": job, "backup": backup})
}

func (m *Module) handleDeleteServerBackup(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Confirm string `json:"confirm"`
	}
	_ = json.NewDecoder(io.LimitReader(r.Body, 8<<10)).Decode(&in)
	confirm := strings.TrimSpace(in.Confirm)
	if confirm == "" {
		confirm = r.URL.Query().Get("confirm")
	}
	name := r.PathValue("backup")
	if err := m.DeleteServerBackup(r.Context(), pathID(r), r.PathValue("name"), name, confirm); err != nil {
		writeDatabaseError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": name})
}

func (m *Module) handleRestoreServerBackup(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Confirm string `json:"confirm"`
	}
	_ = json.NewDecoder(io.LimitReader(r.Body, 8<<10)).Decode(&in)
	confirm := strings.TrimSpace(in.Confirm)
	if confirm == "" {
		confirm = r.URL.Query().Get("confirm")
	}
	job, err := m.RestoreServerBackup(r.Context(), pathID(r), r.PathValue("name"),
		r.PathValue("backup"), confirm)
	if err != nil {
		writeDatabaseError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"job": job})
}

func (m *Module) handleDownloadServerBackup(w http.ResponseWriter, r *http.Request) {
	dl, err := m.serverBackupDownload(r.Context(), pathID(r), r.PathValue("name"), r.PathValue("backup"))
	if err != nil {
		writeDatabaseError(w, err)
		return
	}
	f, err := os.Open(dl.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			writeError(w, http.StatusNotFound, CodeBackupNotFound, "database backup not found")
			return
		}
		writeError(w, http.StatusUnprocessableEntity, CodeBackupInvalid, "cannot open the database backup file")
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() == 0 || !os.SameFile(dl.info, info) {
		writeError(w, http.StatusUnprocessableEntity, CodeBackupInvalid,
			"database backup is not a usable regular file")
		return
	}
	disposition := mime.FormatMediaType("attachment", map[string]string{"filename": dl.name})
	if disposition == "" {
		disposition = "attachment"
	}
	w.Header().Set("Content-Disposition", disposition)
	w.Header().Set("Cache-Control", "no-store")
	http.ServeContent(w, r, dl.name, info.ModTime(), f)
}
