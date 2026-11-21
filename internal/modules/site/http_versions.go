package site

// The HTTP surface for the two resources added in T4. The site's own
// endpoints stay in http.go; keeping versions and trash apart makes this
// group of routes easy to review and easy to remove if it has to be.

import (
	"encoding/json"
	"io"
	"net/http"
	"strconv"
)

func (m *Module) handleVersions(w http.ResponseWriter, r *http.Request) {
	res, err := m.Versions(r.Context(), pathID(r))
	if err != nil {
		writeSiteError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"versions": res.Versions,
		"current":  res.Current,
	})
}

func (m *Module) handleVersion(w http.ResponseWriter, r *http.Request) {
	version, ok := versionPath(w, r)
	if !ok {
		return
	}
	res, err := m.Version(r.Context(), pathID(r), version)
	if err != nil {
		writeSiteError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"version": res})
}

func (m *Module) handleVersionRestore(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Version int `json:"version"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&in); err != nil {
		writeError(w, http.StatusUnprocessableEntity, "args_invalid", "bad json: "+err.Error())
		return
	}
	if in.Version <= 0 {
		writeError(w, http.StatusUnprocessableEntity, "args_invalid", "version must be a positive integer")
		return
	}
	res, err := m.RestoreVersion(r.Context(), pathID(r), in.Version, "panel", "site.restore")
	if err != nil {
		writeSiteError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"site": res.Site, "versions": res.Versions})
}

func (m *Module) handleTrashList(w http.ResponseWriter, r *http.Request) {
	res, err := m.Trash(r.Context())
	if err != nil {
		writeSiteError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"trash": res.Trash})
}

func (m *Module) handleTrashRestore(w http.ResponseWriter, r *http.Request) {
	res, err := m.RestoreTrash(r.Context(), pathID(r), "panel", "site.trash.restore")
	if err != nil {
		writeSiteError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"site": res.Site, "trash": res.Trash})
}

func (m *Module) handleTrashDelete(w http.ResponseWriter, r *http.Request) {
	id := pathID(r)
	if err := m.PurgeTrash(r.Context(), id); err != nil {
		writeSiteError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": id})
}

func versionPath(w http.ResponseWriter, r *http.Request) (int, bool) {
	raw := r.PathValue("version")
	version, err := strconv.Atoi(raw)
	if err != nil || version <= 0 {
		writeError(w, http.StatusUnprocessableEntity, "args_invalid",
			"version must be a positive integer")
		return 0, false
	}
	return version, true
}
