package site

// HTTP surface for the backup tab. The handlers are thin: validation and the
// six-step config change live in backup.go, and the UI only sends ids and the
// new site identity.

import (
	"encoding/json"
	"io"
	"net/http"
)

func (m *Module) handleBackupList(w http.ResponseWriter, r *http.Request) {
	res, err := m.Backups(r.Context(), pathID(r))
	if err != nil {
		writeSiteError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (m *Module) handleBackupCreate(w http.ResponseWriter, r *http.Request) {
	var in struct {
		IncludeDB bool `json:"include_db"`
	}
	if err := decodeOptional(r, &in); err != nil {
		writeError(w, http.StatusUnprocessableEntity, "args_invalid", "bad json: "+err.Error())
		return
	}
	res, err := m.CreateBackup(r.Context(), pathID(r), "panel", "site.backup", "", in.IncludeDB)
	if err != nil {
		writeSiteError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (m *Module) handleBackupRestore(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Confirm string `json:"confirm"`
	}
	if err := decodeOptional(r, &in); err != nil {
		writeError(w, http.StatusUnprocessableEntity, "args_invalid", "bad json: "+err.Error())
		return
	}
	res, err := m.RestoreBackup(r.Context(), pathValue(r, "id"), in.Confirm, "panel", "site.backupRestore", "")
	if err != nil {
		writeSiteError(w, err)
		return
	}
	if res.State == "partial" {
		writeJSON(w, http.StatusMultiStatus, res)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (m *Module) handleBackupClone(w http.ResponseWriter, r *http.Request) {
	var in CloneRequest
	if err := decodeOptional(r, &in); err != nil {
		writeError(w, http.StatusUnprocessableEntity, "args_invalid", "bad json: "+err.Error())
		return
	}
	res, err := m.CloneBackup(r.Context(), pathValue(r, "id"), in, "panel", "site.clone", "")
	if err != nil {
		writeSiteError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (m *Module) handleBackupDelete(w http.ResponseWriter, r *http.Request) {
	res, err := m.DeleteBackup(r.Context(), pathValue(r, "id"), "panel", "site.backupDelete")
	if err != nil {
		writeSiteError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func decodeOptional(r *http.Request, out any) error {
	if r.Body == nil {
		return nil
	}
	err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(out)
	if err == io.EOF {
		return nil
	}
	return err
}

func pathValue(r *http.Request, name string) string {
	return r.PathValue(name)
}
