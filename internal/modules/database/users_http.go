package database

import (
	"encoding/json"
	"io"
	"net/http"
)

func (m *Module) handleUsers(w http.ResponseWriter, r *http.Request) {
	res, err := m.ListUsers(r.Context(), pathID(r))
	if err != nil {
		writeDatabaseError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (m *Module) handleUserGrants(w http.ResponseWriter, r *http.Request) {
	res, err := m.UserGrants(r.Context(), pathID(r), r.PathValue("user"), r.URL.Query().Get("host"))
	if err != nil {
		writeDatabaseError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (m *Module) handlePasswordApproval(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Host    string `json:"host"`
		Confirm string `json:"confirm"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 8<<10)).Decode(&in); err != nil {
		writeError(w, http.StatusUnprocessableEntity, "args_invalid", "bad json: "+err.Error())
		return
	}
	nonce, err := m.PasswordApproval(r.Context(), pathID(r), r.PathValue("user"), in.Host, in.Confirm)
	if err != nil {
		writeDatabaseError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"nonce": nonce})
}

func (m *Module) handlePassword(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Host     string `json:"host"`
		Password string `json:"password"`
		Approval string `json:"approval"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 8<<10)).Decode(&in); err != nil {
		writeError(w, http.StatusUnprocessableEntity, "args_invalid", "bad json: "+err.Error())
		return
	}
	if err := m.SetPassword(r.Context(), pathID(r), r.PathValue("user"), in.Host, in.Password, in.Approval); err != nil {
		writeDatabaseError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"updated": r.PathValue("user")})
}

func (m *Module) handleGrantApproval(w http.ResponseWriter, r *http.Request) {
	m.handleGrantDecision(w, r, false, true)
}

func (m *Module) handleGrant(w http.ResponseWriter, r *http.Request) {
	m.handleGrantDecision(w, r, false, false)
}

func (m *Module) handleRevokeApproval(w http.ResponseWriter, r *http.Request) {
	m.handleGrantDecision(w, r, true, true)
}

func (m *Module) handleRevoke(w http.ResponseWriter, r *http.Request) {
	m.handleGrantDecision(w, r, true, false)
}

func (m *Module) handleGrantDecision(w http.ResponseWriter, r *http.Request, revoke, approvalOnly bool) {
	var in struct {
		User       string   `json:"user"`
		Host       string   `json:"host"`
		Scope      string   `json:"scope"`
		Privileges []string `json:"privileges"`
		Confirm    string   `json:"confirm"`
		Approval   string   `json:"approval"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 32<<10)).Decode(&in); err != nil {
		writeError(w, http.StatusUnprocessableEntity, "args_invalid", "bad json: "+err.Error())
		return
	}
	grant := GrantInput{User: in.User, Host: in.Host, Scope: in.Scope, Privileges: in.Privileges, Confirm: in.Confirm}
	if approvalOnly {
		nonce, err := m.GrantApproval(r.Context(), pathID(r), grant, revoke)
		if err != nil {
			writeDatabaseError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"nonce": nonce})
		return
	}
	if err := m.ApplyGrant(r.Context(), pathID(r), grant, in.Approval, revoke); err != nil {
		writeDatabaseError(w, err)
		return
	}
	action := "granted"
	if revoke {
		action = "revoked"
	}
	writeJSON(w, http.StatusOK, map[string]any{"updated": in.User, "action": action})
}
