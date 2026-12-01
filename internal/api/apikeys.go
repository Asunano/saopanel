package api

// Administrator-only API key management. The plaintext token appears exactly
// once, in the create response; every other shape carries only the prefix.

import (
	"context"
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"

	"saopanel/internal/auth"
)

// APIKeyAdmin is the optional auth-service surface for key management.
type APIKeyAdmin interface {
	ListAPIKeys(ctx context.Context) ([]auth.APIKey, error)
	CreateAPIKey(ctx context.Context, actor string, in auth.APIKeyCreate) (auth.APIKey, string, error)
	RevokeAPIKey(ctx context.Context, actor string, id int64) error
}

type apiKeyCreateBody struct {
	Name      string   `json:"name"`
	Role      string   `json:"role"`
	Scopes    []string `json:"scopes,omitempty"`
	ExpiresAt int64    `json:"expires_at,omitempty"`
}

func (o Options) apiKeyAdmin(w http.ResponseWriter) (APIKeyAdmin, bool) {
	ka, ok := o.Auth.(APIKeyAdmin)
	if !ok {
		writeError(w, http.StatusServiceUnavailable, "internal", "api key management is not wired")
		return nil, false
	}
	return ka, true
}

func (o Options) handleListAPIKeys(w http.ResponseWriter, r *http.Request) {
	ka, ok := o.apiKeyAdmin(w)
	if !ok {
		return
	}
	keys, err := ka.ListAPIKeys(r.Context())
	if err != nil {
		o.Logger.Error("list api keys", "err", err)
		writeError(w, http.StatusInternalServerError, "internal", "cannot list api keys")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"keys": keys})
}

func (o Options) handleCreateAPIKey(w http.ResponseWriter, r *http.Request) {
	ka, ok := o.apiKeyAdmin(w)
	if !ok {
		return
	}
	var body apiKeyCreateBody
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_args", err.Error())
		return
	}
	me, _ := UserFrom(r.Context())
	key, token, err := ka.CreateAPIKey(r.Context(), me.Username, auth.APIKeyCreate{
		Name: body.Name, Role: body.Role, Scopes: body.Scopes, ExpiresAt: body.ExpiresAt,
	})
	if err != nil {
		writeAPIKeyError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusCreated, map[string]any{"key": key, "token": token})
}

func (o Options) handleRevokeAPIKey(w http.ResponseWriter, r *http.Request) {
	ka, ok := o.apiKeyAdmin(w)
	if !ok {
		return
	}
	id, ok := auth.ParseAPIKeyID(chi.URLParam(r, "id"))
	if !ok {
		writeError(w, http.StatusUnprocessableEntity, "args_invalid", "invalid api key id")
		return
	}
	me, _ := UserFrom(r.Context())
	if err := ka.RevokeAPIKey(r.Context(), me.Username, id); err != nil {
		writeAPIKeyError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"revoked": id})
}

func writeAPIKeyError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, auth.ErrAPIKeyNotFound):
		writeError(w, http.StatusNotFound, "api_key_not_found", err.Error())
	case errors.Is(err, auth.ErrAPIKeyName), errors.Is(err, auth.ErrAPIKeyExpiry),
		errors.Is(err, auth.ErrRoleInvalid), errors.Is(err, auth.ErrScopeInvalid):
		writeError(w, http.StatusUnprocessableEntity, "invalid_args", err.Error())
	default:
		writeError(w, http.StatusInternalServerError, "internal", err.Error())
	}
}
