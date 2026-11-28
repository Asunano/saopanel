package database

import (
	"encoding/json"
	"io"
	"net/http"
)

// Account lifecycle HTTP. The shapes mirror the existing user routes: an
// .../approval endpoint mints the nonce, the write endpoint spends it.
func (m *Module) handleCreateUserApproval(w http.ResponseWriter, r *http.Request) {
	var in AccountInput
	if err := json.NewDecoder(io.LimitReader(r.Body, 8<<10)).Decode(&in); err != nil {
		writeError(w, http.StatusUnprocessableEntity, "args_invalid", "bad json: "+err.Error())
		return
	}
	nonce, err := m.CreateUserApproval(r.Context(), pathID(r), in)
	if err != nil {
		writeDatabaseError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"nonce": nonce})
}

func (m *Module) handleCreateUser(w http.ResponseWriter, r *http.Request) {
	var in AccountInput
	if err := json.NewDecoder(io.LimitReader(r.Body, 8<<10)).Decode(&in); err != nil {
		writeError(w, http.StatusUnprocessableEntity, "args_invalid", "bad json: "+err.Error())
		return
	}
	user, err := m.CreateUser(r.Context(), pathID(r), in)
	if err != nil {
		writeDatabaseError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"created": accountRef(user)})
}

func (m *Module) handleDropUserApproval(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Host    string `json:"host"`
		Confirm string `json:"confirm"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 8<<10)).Decode(&in); err != nil {
		writeError(w, http.StatusUnprocessableEntity, "args_invalid", "bad json: "+err.Error())
		return
	}
	nonce, err := m.DropUserApproval(r.Context(), pathID(r), r.PathValue("user"), in.Host, in.Confirm)
	if err != nil {
		writeDatabaseError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"nonce": nonce})
}

// handleDropUser reads host and confirm from the query string, as the documented
// shape has them, and the nonce from the body (or the query, for a client that
// sends no body with DELETE).
func (m *Module) handleDropUser(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Approval string `json:"approval"`
	}
	_ = json.NewDecoder(io.LimitReader(r.Body, 4<<10)).Decode(&in)
	query := r.URL.Query()
	if in.Approval == "" {
		in.Approval = query.Get("approval")
	}
	user, err := m.DropUser(r.Context(), pathID(r), DropInput{
		User: r.PathValue("user"), Host: query.Get("host"),
		Confirm: query.Get("confirm"), Approval: in.Approval,
	})
	if err != nil {
		writeDatabaseError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"dropped": accountRef(user)})
}

// accountRef is the response shape of both writes: the account, not its flags.
func accountRef(u User) map[string]string {
	return map[string]string{"user": u.Name, "host": u.Host}
}
