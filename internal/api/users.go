package api

// Administrator-only account management. The handlers are thin: validation,
// the last-admin rule and audit live in internal/auth. Routes are registered
// behind requireAdmin in router.go.

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"

	"saopanel/internal/auth"
)

// UserAdmin is the optional auth-service surface for account CRUD. Keeping it
// separate from Auth means router tests can use their small fake.
type UserAdmin interface {
	ListUsers(ctx context.Context) ([]auth.UserInfo, error)
	CreateUser(ctx context.Context, actor string, in auth.UserCreate) (auth.UserInfo, error)
	UpdateUser(ctx context.Context, actor string, id int64, in auth.UserPatch) (auth.UserInfo, error)
	SetUserPassword(ctx context.Context, actor string, id int64, password string) error
	DeleteUser(ctx context.Context, actor string, currentUserID, id int64) error
}

type userCreateBody struct {
	Username string   `json:"username"`
	Password string   `json:"password"`
	Role     string   `json:"role"`
	Scopes   []string `json:"scopes,omitempty"`
}

type userPatchBody struct {
	Role     *string   `json:"role,omitempty"`
	Disabled *bool     `json:"disabled,omitempty"`
	Scopes   *[]string `json:"scopes,omitempty"`
}

type passwordResetBody struct {
	Password string `json:"password"`
}

func (o Options) userAdmin(w http.ResponseWriter) (UserAdmin, bool) {
	ua, ok := o.Auth.(UserAdmin)
	if !ok {
		writeError(w, http.StatusServiceUnavailable, "internal", "user management is not wired")
		return nil, false
	}
	return ua, true
}

func (o Options) handleListUsers(w http.ResponseWriter, r *http.Request) {
	ua, ok := o.userAdmin(w)
	if !ok {
		return
	}
	users, err := ua.ListUsers(r.Context())
	if err != nil {
		o.Logger.Error("list users", "err", err)
		writeError(w, http.StatusInternalServerError, "internal", "cannot list users")
		return
	}
	me, _ := UserFrom(r.Context())
	for i := range users {
		users[i].Self = users[i].ID == me.ID
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"users": users})
}

func (o Options) handleCreateUser(w http.ResponseWriter, r *http.Request) {
	ua, ok := o.userAdmin(w)
	if !ok {
		return
	}
	var body userCreateBody
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_args", err.Error())
		return
	}
	me, _ := UserFrom(r.Context())
	u, err := ua.CreateUser(r.Context(), me.Username, auth.UserCreate{
		Username: body.Username, Password: body.Password,
		Role: body.Role, Scopes: body.Scopes,
	})
	if err != nil {
		writeUserError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusCreated, map[string]any{"user": u})
}

func (o Options) handleUpdateUser(w http.ResponseWriter, r *http.Request) {
	ua, ok := o.userAdmin(w)
	if !ok {
		return
	}
	id, ok := userID(w, r)
	if !ok {
		return
	}
	var body userPatchBody
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_args", err.Error())
		return
	}
	me, _ := UserFrom(r.Context())
	u, err := ua.UpdateUser(r.Context(), me.Username, id, auth.UserPatch{
		Role: body.Role, Disabled: body.Disabled, Scopes: body.Scopes,
	})
	if err != nil {
		writeUserError(w, err)
		return
	}
	u.Self = u.ID == me.ID
	writeJSON(w, http.StatusOK, map[string]any{"user": u})
}

func (o Options) handleResetUserPassword(w http.ResponseWriter, r *http.Request) {
	ua, ok := o.userAdmin(w)
	if !ok {
		return
	}
	id, ok := userID(w, r)
	if !ok {
		return
	}
	var body passwordResetBody
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_args", err.Error())
		return
	}
	me, _ := UserFrom(r.Context())
	if err := ua.SetUserPassword(r.Context(), me.Username, id, body.Password); err != nil {
		writeUserError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "sessions_revoked": true})
}

func (o Options) handleDeleteUser(w http.ResponseWriter, r *http.Request) {
	ua, ok := o.userAdmin(w)
	if !ok {
		return
	}
	id, ok := userID(w, r)
	if !ok {
		return
	}
	me, _ := UserFrom(r.Context())
	if err := ua.DeleteUser(r.Context(), me.Username, me.ID, id); err != nil {
		writeUserError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": id})
}

func userID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusUnprocessableEntity, "args_invalid", "invalid user id")
		return 0, false
	}
	return id, true
}

func writeUserError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, auth.ErrUserNotFound):
		writeError(w, http.StatusNotFound, "user_not_found", err.Error())
	case errors.Is(err, auth.ErrUsernameTaken):
		writeError(w, http.StatusConflict, "username_taken", err.Error())
	case errors.Is(err, auth.ErrLastAdmin):
		writeError(w, http.StatusConflict, "last_admin", err.Error())
	case errors.Is(err, auth.ErrCannotDeleteSelf):
		writeError(w, http.StatusConflict, "cannot_delete_self", err.Error())
	case errors.Is(err, auth.ErrWeakPassword), errors.Is(err, auth.ErrPasswordPolicy),
		errors.Is(err, auth.ErrInvalidUsername), errors.Is(err, auth.ErrRoleInvalid),
		errors.Is(err, auth.ErrScopeInvalid):
		writeError(w, http.StatusUnprocessableEntity, "invalid_args", err.Error())
	default:
		writeError(w, http.StatusInternalServerError, "internal", err.Error())
	}
}
