package database

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
)

func (m *Module) handleList(w http.ResponseWriter, r *http.Request) {
	res, err := m.List(r.Context())
	if err != nil {
		writeDatabaseError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (m *Module) handleRegister(w http.ResponseWriter, r *http.Request) {
	var in RegisterInput
	if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&in); err != nil {
		writeError(w, http.StatusUnprocessableEntity, "args_invalid", "bad json: "+err.Error())
		return
	}
	src, err := m.RegisterSource(r.Context(), in)
	if err != nil {
		writeDatabaseError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"source": src})
}

func (m *Module) handleUnregister(w http.ResponseWriter, r *http.Request) {
	id := pathID(r)
	if err := m.Unregister(r.Context(), id); err != nil {
		writeDatabaseError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": id})
}

func (m *Module) handleSchema(w http.ResponseWriter, r *http.Request) {
	res, err := m.Schema(r.Context(), pathID(r))
	if err != nil {
		writeDatabaseError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (m *Module) handleManagement(w http.ResponseWriter, r *http.Request) {
	res, err := m.Management(r.Context(), pathID(r))
	if err != nil {
		writeDatabaseError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (m *Module) handleEnableManagement(w http.ResponseWriter, r *http.Request) {
	var in struct {
		AdminDSN string `json:"admin_dsn"`
		Confirm  string `json:"confirm"`
		// Auto asks the panel to find the admin credential of the server it
		// installed itself instead of taking one from the operator.
		Auto bool `json:"auto"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&in); err != nil {
		writeError(w, http.StatusUnprocessableEntity, "args_invalid", "bad json: "+err.Error())
		return
	}
	var (
		src Source
		err error
	)
	if in.Auto {
		src, err = m.EnableLocalManagement(r.Context(), pathID(r), in.Confirm)
	} else {
		src, err = m.EnableManagement(r.Context(), pathID(r), in.AdminDSN, in.Confirm)
	}
	if err != nil {
		writeDatabaseError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"source": src})
}

func (m *Module) handleDisableManagement(w http.ResponseWriter, r *http.Request) {
	src, err := m.DisableManagement(r.Context(), pathID(r))
	if err != nil {
		writeDatabaseError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"source": src})
}

func (m *Module) handleBackups(w http.ResponseWriter, r *http.Request) {
	res, err := m.ListBackups(r.Context(), pathID(r))
	if err != nil {
		writeDatabaseError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (m *Module) handleCreateBackup(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Kind string `json:"kind"`
	}
	_ = json.NewDecoder(io.LimitReader(r.Body, 4<<10)).Decode(&in)
	job, err := m.CreateBackup(r.Context(), pathID(r), in.Kind)
	if err != nil {
		writeDatabaseError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"job": job})
}

func (m *Module) handleBackupApproval(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Confirm string `json:"confirm"`
	}
	_ = json.NewDecoder(io.LimitReader(r.Body, 4<<10)).Decode(&in)
	nonce, err := m.BackupApproval(r.Context(), pathID(r), r.PathValue("name"), in.Confirm)
	if err != nil {
		writeDatabaseError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"nonce": nonce})
}

func (m *Module) handleRestoreBackup(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Approval string `json:"approval"`
	}
	_ = json.NewDecoder(io.LimitReader(r.Body, 4<<10)).Decode(&in)
	job, err := m.RestoreBackup(r.Context(), pathID(r), r.PathValue("name"), in.Approval)
	if err != nil {
		writeDatabaseError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"job": job})
}

func (m *Module) handleDeleteBackup(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Confirm string `json:"confirm"`
	}
	_ = json.NewDecoder(io.LimitReader(r.Body, 4<<10)).Decode(&in)
	name := r.PathValue("name")
	if err := m.DeleteBackup(r.Context(), pathID(r), name, in.Confirm); err != nil {
		writeDatabaseError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": name})
}

func (m *Module) handleCloneApproval(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Target  string `json:"target"`
		Confirm string `json:"confirm"`
	}
	_ = json.NewDecoder(io.LimitReader(r.Body, 8<<10)).Decode(&in)
	nonce, err := m.CloneBackupApproval(r.Context(), pathID(r), r.PathValue("name"), in.Target, in.Confirm)
	if err != nil {
		writeDatabaseError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"nonce": nonce})
}

func (m *Module) handleClone(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Target   string `json:"target"`
		Approval string `json:"approval"`
	}
	_ = json.NewDecoder(io.LimitReader(r.Body, 8<<10)).Decode(&in)
	job, err := m.CloneBackup(r.Context(), pathID(r), r.PathValue("name"), in.Target, in.Approval)
	if err != nil {
		writeDatabaseError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"job": job})
}

func (m *Module) handleImportApproval(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Filename string `json:"filename"`
		Confirm  string `json:"confirm"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 8<<10)).Decode(&in); err != nil {
		writeError(w, http.StatusUnprocessableEntity, "args_invalid", "bad json: "+err.Error())
		return
	}
	nonce, err := m.ImportApproval(r.Context(), pathID(r), in.Filename, in.Confirm)
	if err != nil {
		writeDatabaseError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"nonce": nonce})
}

// handleImport accepts the SQL file as the raw request body. Headers carry the
// original file name and the approval nonce; this avoids buffering a 512 MiB
// multipart upload into a second temporary file.
func (m *Module) handleImport(w http.ResponseWriter, r *http.Request) {
	filename := r.Header.Get("X-SAOPanel-Filename")
	nonce := r.Header.Get("X-SAOPanel-Approval")
	r.Body = http.MaxBytesReader(w, r.Body, maxImportBytes+1)
	size := r.ContentLength
	if size < 0 {
		size = 0
	}
	job, err := m.StartImport(r.Context(), pathID(r), filename, nonce, r.Body, size)
	if err != nil {
		writeDatabaseError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"job": job})
}

func (m *Module) handlePreview(w http.ResponseWriter, r *http.Request) {
	var in PreviewInput
	if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&in); err != nil {
		writeError(w, http.StatusUnprocessableEntity, "args_invalid", "bad json: "+err.Error())
		return
	}
	res, err := m.Preview(r.Context(), pathID(r), in)
	if err != nil {
		writeDatabaseError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (m *Module) handleQuery(w http.ResponseWriter, r *http.Request) {
	var in struct {
		SQL string `json:"sql"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, maxSQLBytes+1024)).Decode(&in); err != nil {
		writeError(w, http.StatusUnprocessableEntity, "args_invalid", "bad json: "+err.Error())
		return
	}
	res, err := m.Query(r.Context(), pathID(r), in.SQL)
	if err != nil {
		writeDatabaseError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (m *Module) handleSetQueryEnabled(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Enabled bool `json:"enabled"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4<<10)).Decode(&in); err != nil {
		writeError(w, http.StatusUnprocessableEntity, "args_invalid", "bad json: "+err.Error())
		return
	}
	src, err := m.SetQueryEnabled(r.Context(), pathID(r), in.Enabled)
	if err != nil {
		writeDatabaseError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"source": src})
}

func pathID(r *http.Request) string {
	return strings.TrimSpace(r.PathValue("id"))
}

func writeDatabaseError(w http.ResponseWriter, err error) {
	code := codeOf(err)
	writeError(w, statusFor(code), code, err.Error())
}

func statusFor(code string) int {
	switch code {
	case CodeNotFound, CodeDatabaseNotFound, CodeServerNotFound, CodeTableNotFound,
		CodeBackupNotFound, CodeTrashNotFound, CodeUserNotFound:
		return http.StatusNotFound
	case CodeTrashExpired:
		return http.StatusGone
	case CodeExists, CodeBusy, CodeSQLiteDisabled, CodeAllowDirs, CodeUserExists,
		CodeLocalAdminUnavailable, CodeServerConflict, CodeServerManaged,
		CodeServerBound, CodeBackupExists:
		return http.StatusConflict
	case CodeQueryDisabled, CodeReadOnly, CodeQueryDenied, CodePermission, CodeAdminRequired,
		CodeUserProtected, CodeServerMode:
		return http.StatusForbidden
	case CodeManagementDisabled:
		return http.StatusConflict
	case CodeImportTooLarge:
		return http.StatusRequestEntityTooLarge
	case CodeJobsUnavailable:
		return http.StatusServiceUnavailable
	case CodeBackupSubmit:
		return http.StatusServiceUnavailable
	case CodeBackupUnsupported:
		return http.StatusNotImplemented
	case CodeDropBackupTimeout:
		return http.StatusGatewayTimeout
	case CodeDropCanceled:
		return http.StatusRequestTimeout
	case CodeApprovalRequired:
		return http.StatusForbidden
	case CodeTimeout:
		return http.StatusGatewayTimeout
	case CodeUnreadable, CodeNoStore, CodeSecretMissing, CodeUnreachable:
		return http.StatusServiceUnavailable
	case CodeAuthFailed:
		return http.StatusBadGateway
	case CodeResultTooLarge:
		return http.StatusRequestEntityTooLarge
	case CodeInternal, CodeSecretCleanup:
		return http.StatusInternalServerError
	default:
		return http.StatusUnprocessableEntity
	}
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func writeError(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, map[string]any{
		"ok":    false,
		"error": map[string]string{"code": code, "message": msg},
	})
}
