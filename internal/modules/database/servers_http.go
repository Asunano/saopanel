package database

import (
	"encoding/json"
	"io"
	"net/http"
)

func (m *Module) handleServers(w http.ResponseWriter, r *http.Request) {
	res, err := m.ListServers(r.Context())
	if err != nil {
		writeDatabaseError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (m *Module) handleAdoptServer(w http.ResponseWriter, r *http.Request) {
	var in AdoptServerInput
	if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&in); err != nil {
		writeError(w, http.StatusUnprocessableEntity, "args_invalid", "bad json: "+err.Error())
		return
	}
	srv, err := m.AdoptServer(r.Context(), in)
	if err != nil {
		writeDatabaseError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"server": srv})
}

func (m *Module) handleServer(w http.ResponseWriter, r *http.Request) {
	srv, err := m.GetServer(r.Context(), pathID(r))
	if err != nil {
		writeDatabaseError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"server": srv})
}

func (m *Module) handleUnregisterServer(w http.ResponseWriter, r *http.Request) {
	res, err := m.UnregisterServer(r.Context(), pathID(r), r.URL.Query().Get("confirm"))
	if err != nil {
		writeDatabaseError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (m *Module) handleServerDatabases(w http.ResponseWriter, r *http.Request) {
	res, err := m.ServerDatabases(r.Context(), pathID(r))
	if err != nil {
		writeDatabaseError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (m *Module) handleCreateServerDatabase(w http.ResponseWriter, r *http.Request) {
	var in CreateServerDatabaseInput
	if err := json.NewDecoder(io.LimitReader(r.Body, 8<<10)).Decode(&in); err != nil {
		writeError(w, http.StatusUnprocessableEntity, "args_invalid", "bad json: "+err.Error())
		return
	}
	db, err := m.CreateServerDatabase(r.Context(), pathID(r), in)
	if err != nil {
		writeDatabaseError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"database": db})
}

func (m *Module) handleDeleteServerDatabase(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if err := m.DeleteServerDatabase(r.Context(), pathID(r), name, r.URL.Query().Get("confirm")); err != nil {
		writeDatabaseError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": name})
}

func (m *Module) handleServerUsers(w http.ResponseWriter, r *http.Request) {
	res, err := m.ListServerUsers(r.Context(), pathID(r))
	if err != nil {
		writeDatabaseError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (m *Module) handleCreateServerUser(w http.ResponseWriter, r *http.Request) {
	var in CreateServerUserInput
	if err := json.NewDecoder(io.LimitReader(r.Body, 8<<10)).Decode(&in); err != nil {
		writeError(w, http.StatusUnprocessableEntity, "args_invalid", "bad json: "+err.Error())
		return
	}
	user, err := m.CreateServerUser(r.Context(), pathID(r), in)
	if err != nil {
		writeDatabaseError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"user": user})
}

func (m *Module) handleDeleteServerUser(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	user, err := m.DeleteServerUser(r.Context(), pathID(r), r.PathValue("user"),
		q.Get("host"), q.Get("confirm"))
	if err != nil {
		writeDatabaseError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"user": user})
}

func (m *Module) handleServerUserGrants(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	res, err := m.ServerUserGrants(r.Context(), pathID(r), r.PathValue("user"),
		q.Get("host"), q.Get("database"))
	if err != nil {
		writeDatabaseError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (m *Module) handleGrantServerUser(w http.ResponseWriter, r *http.Request) {
	var in ServerGrantInput
	if err := json.NewDecoder(io.LimitReader(r.Body, 32<<10)).Decode(&in); err != nil {
		writeError(w, http.StatusUnprocessableEntity, "args_invalid", "bad json: "+err.Error())
		return
	}
	if err := m.GrantServerUser(r.Context(), pathID(r), r.PathValue("user"), in); err != nil {
		writeDatabaseError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"updated": r.PathValue("user")})
}

func (m *Module) handleRevokeServerUser(w http.ResponseWriter, r *http.Request) {
	var in ServerGrantInput
	if err := json.NewDecoder(io.LimitReader(r.Body, 32<<10)).Decode(&in); err != nil {
		writeError(w, http.StatusUnprocessableEntity, "args_invalid", "bad json: "+err.Error())
		return
	}
	if err := m.RevokeServerUser(r.Context(), pathID(r), r.PathValue("user"), in); err != nil {
		writeDatabaseError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"updated": r.PathValue("user")})
}

func (m *Module) handleSetServerUserPassword(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Host     string `json:"host"`
		Password string `json:"password"`
		Confirm  string `json:"confirm"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 8<<10)).Decode(&in); err != nil {
		writeError(w, http.StatusUnprocessableEntity, "args_invalid", "bad json: "+err.Error())
		return
	}
	user := r.PathValue("user")
	if err := m.SetServerUserPassword(r.Context(), pathID(r), user, in.Host, in.Password, in.Confirm); err != nil {
		writeDatabaseError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"updated": user})
}
