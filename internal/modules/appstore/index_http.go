package appstore

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"saopanel/internal/appstore/index"
	"saopanel/internal/core/approval"
)

const codeAppstoreAdmin = "appstore_admin_required"

func (m *Module) handleIndex(w http.ResponseWriter, r *http.Request) {
	if !appstoreAdmin(w, r) {
		return
	}
	if m.catalog != nil {
		m.catalog.TryLoad(r.Context())
	}
	writeJSON(w, http.StatusOK, m.indexStatus())
}

func (m *Module) handleRefresh(w http.ResponseWriter, r *http.Request) {
	if !appstoreAdmin(w, r) {
		return
	}
	status, err := m.refreshIndex(r.Context())
	if err != nil {
		writeIndexError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		index.Status
		Apps []View `json:"apps"`
	}{Status: status, Apps: mustList(r.Context(), m)})
}

func (m *Module) handleUpgrade(w http.ResponseWriter, r *http.Request) {
	if !appstoreAdmin(w, r) {
		return
	}
	var body actionRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&body); err != nil || body.ID == "" {
		writeError(w, http.StatusUnprocessableEntity, "args_invalid", "id is required")
		return
	}
	job, err := m.upgrade(r.Context(), body.ID)
	if err != nil {
		writeInstallerError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"job": job, "apps": mustList(r.Context(), m),
	})
}

func appstoreAdmin(w http.ResponseWriter, r *http.Request) bool {
	if approval.RoleFrom(r.Context()) == "admin" {
		return true
	}
	writeError(w, http.StatusForbidden, codeAppstoreAdmin, "administrator role required")
	return false
}

func writeIndexError(w http.ResponseWriter, err error) {
	var coded *index.Error
	if !errors.As(err, &coded) {
		writeError(w, http.StatusInternalServerError, "internal", err.Error())
		return
	}
	status := http.StatusBadGateway
	switch coded.ErrCode {
	case index.CodeUnconfigured, index.CodeConfigInvalid:
		status = http.StatusServiceUnavailable
	case index.CodeDownloadFailed, index.CodeManifestDownload:
		status = http.StatusBadGateway
	case index.CodeSignatureInvalid, index.CodeIndexInvalid,
		index.CodeManifestChecksum, index.CodeManifestInvalid:
		status = http.StatusUnprocessableEntity
	case index.CodeCacheWriteFailed:
		status = http.StatusInternalServerError
	}
	writeError(w, status, coded.ErrCode, coded.Error())
}
