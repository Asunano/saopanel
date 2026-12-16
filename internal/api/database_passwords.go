package api

// P9-2 §3.1.3: the panel's reveal surface for database passwords.
//
// The agent never stores a password and never returns one, so a password the
// panel created or changed is kept by the panel's encrypted secret store
// (internal/core/dbpassword). Revealing it is an explicit, repeatable read with
// no second factor: the operator's session is the gate, and every reveal is
// audited with the account names but never the value.
//
// A password the panel never set has no entry. That is the honest answer for an
// external account: the engine does not publish passwords, so the page offers a
// reset instead of inventing a reveal.

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"saopanel/internal/bff"
	"saopanel/internal/core/audit"
	"saopanel/pkg/agentapi"
)

const (
	// databasePasswordPath is the panel-owned collection. It is not proxied to
	// an agent: the secret lives in the panel, so /api/v1/database/passwords is
	// claimed before the generic read proxy.
	databasePasswordPath = "/v1/database/passwords"

	codeDatabasePasswordNotFound = "database_password_not_saved"
	msgDatabasePasswordNotFound  = "the panel has no saved password for this account; an external password can only be reset"
)

// revealPayload is the one response that may contain a password. No list, log or
// audit detail repeats it.
type revealPayload struct {
	Password  string    `json:"password"`
	Source    string    `json:"source"`
	UpdatedAt time.Time `json:"updated_at"`
}

// mountDatabasePasswordRoutes registers the panel-owned reveal read. It is an
// exact path, so the generic /api/v1/database/* proxy never sees it.
func mountDatabasePasswordRoutes(r chi.Router, o Options) {
	r.With(o.requireAdminSession).Get(databasePasswordPath+"/{server}/{user}", o.handleDatabasePasswordReveal)
	// The optional host part of a MariaDB account travels in the query, not the
	// path: a host pattern can contain characters a path segment should not.
}

// handleDatabasePasswordReveal answers GET /api/v1/database/passwords/{server}/{user}?host=.
func (o Options) handleDatabasePasswordReveal(w http.ResponseWriter, r *http.Request) {
	if !o.adminOK(w, r) {
		return
	}
	if !o.DBPasswords.Has() {
		writeError(w, http.StatusServiceUnavailable, "database_password_store_unavailable",
			"the panel password store is not configured")
		return
	}
	server := strings.TrimSpace(chi.URLParam(r, "server"))
	user := strings.TrimSpace(chi.URLParam(r, "user"))
	host := strings.TrimSpace(r.URL.Query().Get("host"))
	if server == "" || user == "" {
		writeError(w, http.StatusUnprocessableEntity, "args_invalid", "server and user are required")
		return
	}
	secret, found, err := o.DBPasswords.Get(server, user, host)
	if err != nil {
		o.Logger.Error("database password reveal failed", "server", server, "user", user, "err", err)
		writeError(w, http.StatusInternalServerError, "internal", "cannot read the stored password")
		return
	}
	if !found {
		writeError(w, http.StatusNotFound, codeDatabasePasswordNotFound, msgDatabasePasswordNotFound)
		return
	}
	audit.Emit(r.Context(), audit.Event{
		Event: "database.password.reveal", Actor: actorName(r), Module: "database",
		Extra: map[string]any{"server_id": server, "user": user, "host": host},
	})
	writeJSON(w, http.StatusOK, revealPayload{
		Password: secret.Password, Source: secret.Source, UpdatedAt: secret.UpdatedAt,
	})
}

// rememberDatabasePassword stores the plaintext of a successful account write.
// It runs after the agent answered 2xx: a failed create/change never leaves a
// password the engine does not accept.
//
// The body is the one the browser sent. It is already buffered for the approval
// hash, so reading it here adds no second read of the request.
func (o Options) rememberDatabasePassword(r *http.Request, body []byte, resp bff.Response) {
	if !o.DBPasswords.Has() || resp.Status < 200 || resp.Status > 299 {
		return
	}
	segs := strings.Split(chi.URLParam(r, "*"), "/")
	if len(segs) < 3 || segs[0] != "servers" {
		return
	}
	server := strings.TrimSpace(segs[1])
	if server == "" {
		return
	}
	switch {
	case len(segs) == 3 && segs[2] == "users" && r.Method == http.MethodPost:
		o.storeUserPassword(server, body, "user.create")
	case len(segs) == 5 && segs[4] == "password" && r.Method == http.MethodPut:
		o.storeUserPassword(server, body, "user.password")
	case len(segs) == 3 && segs[2] == "root-password" && r.Method == http.MethodPost:
		o.storeRootPassword(server, body, resp.Body)
	}
}

// storeUserPassword reads the create/change body once and stores user, host and
// password. A malformed body is skipped: the agent's answer already decided the
// write succeeded, and a reveal miss is better than failing the response.
func (o Options) storeUserPassword(server string, body []byte, source string) {
	var in struct {
		User     string `json:"user"`
		Host     string `json:"host"`
		Password string `json:"password"`
	}
	if err := json.Unmarshal(body, &in); err != nil {
		return
	}
	in.User = strings.TrimSpace(in.User)
	if in.User == "" || in.Password == "" {
		return
	}
	host := strings.TrimSpace(in.Host)
	if err := o.DBPasswords.Put(server, in.User, host, in.Password, source); err != nil {
		o.Logger.Error("store database password failed", "server", server, "user", in.User, "err", err)
		return
	}
	// MariaDB normalises an omitted host to "%". Storing the same secret under
	// the engine's default host lets the account list's reveal (which passes the
	// host the engine reported) find it even when the create omitted the field.
	if host == "" {
		if err := o.DBPasswords.Put(server, in.User, "%", in.Password, source); err != nil {
			o.Logger.Error("store database password alias failed", "server", server, "user", in.User, "err", err)
		}
	}
}

// storeRootPassword reads the account from the agent's reset response, because
// the engine decides whether it is root or postgres, and the host from the same
// DTO. The request body carries the password.
func (o Options) storeRootPassword(server string, body, responseBody []byte) {
	var in struct {
		Password string `json:"password"`
	}
	if err := json.Unmarshal(body, &in); err != nil || in.Password == "" {
		return
	}
	var env agentapi.Envelope
	if err := json.Unmarshal(responseBody, &env); err != nil {
		return
	}
	raw, err := json.Marshal(env.Data)
	if err != nil {
		return
	}
	var result agentapi.DatabaseRootPasswordResult
	if err := json.Unmarshal(raw, &result); err != nil || result.Account == "" {
		return
	}
	if err := o.DBPasswords.Put(server, result.Account, result.Host, in.Password, "root.password"); err != nil {
		o.Logger.Error("store root password failed", "server", server, "account", result.Account, "err", err)
	}
}
