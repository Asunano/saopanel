package database

import (
	"encoding/json"
	"io"
	"net/http"
)

func (m *Module) handleCatalog(w http.ResponseWriter, r *http.Request) {
	res, err := m.ListCatalog(r.Context(), pathID(r))
	if err != nil {
		writeDatabaseError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (m *Module) handleCatalogApproval(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name    string `json:"name"`
		Confirm string `json:"confirm"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 8<<10)).Decode(&in); err != nil {
		writeError(w, http.StatusUnprocessableEntity, "args_invalid", "bad json: "+err.Error())
		return
	}
	nonce, err := m.CatalogApproval(r.Context(), pathID(r), in.Name, in.Confirm)
	if err != nil {
		writeDatabaseError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"nonce": nonce})
}

func (m *Module) handleCreateCatalog(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name     string `json:"name"`
		Approval string `json:"approval"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 8<<10)).Decode(&in); err != nil {
		writeError(w, http.StatusUnprocessableEntity, "args_invalid", "bad json: "+err.Error())
		return
	}
	if err := m.CreateCatalog(r.Context(), pathID(r), in.Name, in.Approval); err != nil {
		writeDatabaseError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"created": in.Name})
}

func (m *Module) handleDropCatalogApproval(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Confirm string `json:"confirm"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 8<<10)).Decode(&in); err != nil {
		writeError(w, http.StatusUnprocessableEntity, "args_invalid", "bad json: "+err.Error())
		return
	}
	nonce, err := m.DropCatalogApproval(r.Context(), pathID(r), r.PathValue("database"), in.Confirm)
	if err != nil {
		writeDatabaseError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"nonce": nonce})
}

func (m *Module) handleDropCatalog(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Approval string `json:"approval"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 8<<10)).Decode(&in); err != nil {
		writeError(w, http.StatusUnprocessableEntity, "args_invalid", "bad json: "+err.Error())
		return
	}
	name := r.PathValue("database")
	if err := m.DropCatalog(r.Context(), pathID(r), name, in.Approval); err != nil {
		writeDatabaseError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"dropped": name})
}
