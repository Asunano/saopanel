package site

// The site detail page's database endpoints. Reads and writes both require a
// signed-in administrator; unlike AI tools there is no approval nonce.

import (
	"encoding/json"
	"io"
	"net/http"
)

func (m *Module) siteDatabaseRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /sites/{id}/databases", m.handleSiteDatabases)
	mux.HandleFunc("POST /sites/{id}/databases", m.handleBindSiteDatabase)
	mux.HandleFunc("DELETE /sites/{id}/databases/{database_id}", m.handleUnbindSiteDatabase)
}

func (m *Module) handleSiteDatabases(w http.ResponseWriter, r *http.Request) {
	res, err := m.SiteDatabases(r.Context(), pathID(r))
	if err != nil {
		writeSiteError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (m *Module) handleBindSiteDatabase(w http.ResponseWriter, r *http.Request) {
	var in BindSiteDatabaseInput
	if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&in); err != nil {
		writeError(w, http.StatusUnprocessableEntity, "args_invalid", "bad json: "+err.Error())
		return
	}
	row, err := m.BindSiteDatabase(r.Context(), pathID(r), in)
	if err != nil {
		writeSiteError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"database": row})
}

func (m *Module) handleUnbindSiteDatabase(w http.ResponseWriter, r *http.Request) {
	databaseID := r.PathValue("database_id")
	if err := m.UnbindSiteDatabase(r.Context(), pathID(r), databaseID,
		r.URL.Query().Get("confirm")); err != nil {
		writeSiteError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"unbound": databaseID})
}
