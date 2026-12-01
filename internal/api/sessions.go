package api

// Administrator session inventory endpoints. Both routes sit behind
// requireAuth + requireAdmin, so a restricted public-bind session cannot see
// or revoke other devices before it has enabled its second factor.

import (
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"

	"saopanel/internal/auth"
)

func (o Options) handleListSessions(w http.ResponseWriter, r *http.Request) {
	if !o.authWired(w) {
		return
	}
	sessions, err := o.Auth.ListSessions(r.Context(), sessionToken(r))
	switch {
	case errors.Is(err, auth.ErrSessionNotFound):
		writeError(w, http.StatusUnauthorized, "unauthenticated", "login required")
	case err != nil:
		o.Logger.Error("list sessions", "err", err)
		writeError(w, http.StatusInternalServerError, "internal", "cannot list sessions")
	default:
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, http.StatusOK, map[string]any{"sessions": sessions})
	}
}

func (o Options) handleRevokeSession(w http.ResponseWriter, r *http.Request) {
	if !o.authWired(w) {
		return
	}
	id := chi.URLParam(r, "id")
	err := o.Auth.RevokeSession(r.Context(), sessionToken(r), id)
	switch {
	case errors.Is(err, auth.ErrCannotRevokeCurrentSession):
		writeError(w, http.StatusConflict, "cannot_revoke_current_session",
			"the current session cannot be revoked here; use logout")
	case errors.Is(err, auth.ErrSessionNotFound):
		writeError(w, http.StatusNotFound, "session_not_found", "session not found")
	case err != nil:
		o.Logger.Error("revoke session", "err", err)
		writeError(w, http.StatusInternalServerError, "internal", "cannot revoke session")
	default:
		writeJSON(w, http.StatusOK, map[string]any{"revoked": id})
	}
}
