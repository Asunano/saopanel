package api

// Password management handlers. Three operations need a live human session and
// one is reachable without one:
//
//   - self change: any signed-in account, current password required, current
//     cookie kept and every other session revoked;
//   - admin reset: administrator re-authenticates with their own password; API
//     keys are rejected by requireAdminSession before this file runs;
//   - reset-token issue: same re-authentication, plaintext returned once;
//   - token reset: no session, but a single-use 256-bit token and the shared
//     per-IP limiter. The response is identical for an unknown user, a wrong
//     token, an expired token and a spent token.
//
// A password or token never reaches a log line. The audit events carry user
// ids, names, counts and reasons only.

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"saopanel/internal/auth"
	"saopanel/internal/core/audit"
)

// PasswordManager is the optional auth-service surface for credential changes.
// Keeping it separate from Auth means router tests' fake does not grow methods
// it never calls.
type PasswordManager interface {
	ChangeOwnPassword(ctx context.Context, userID int64, currentToken, currentPassword, newPassword string) (int64, error)
	AdminResetPassword(ctx context.Context, actorID, targetID int64,
		actingPassword, newPassword string, forceChange bool) (int64, error)
	IssuePasswordResetToken(ctx context.Context, actorID, targetID int64,
		actingPassword string) (auth.PasswordResetGrant, error)
	ResetPasswordWithToken(ctx context.Context, username, token, newPassword string) (int64, error)
}

type selfPasswordBody struct {
	CurrentPassword string `json:"current_password"`
	NewPassword     string `json:"new_password"`
}

type adminPasswordBody struct {
	CurrentPassword string `json:"current_password"`
	Password        string `json:"password"`
	ForceChange     *bool  `json:"force_change,omitempty"`
}

type resetTokenBody struct {
	CurrentPassword string `json:"current_password"`
}

type tokenResetBody struct {
	Username    string `json:"username"`
	Token       string `json:"token"`
	NewPassword string `json:"new_password"`
}

func (o Options) passwordManager(w http.ResponseWriter) (PasswordManager, bool) {
	pm, ok := o.Auth.(PasswordManager)
	if !ok {
		writeError(w, http.StatusServiceUnavailable, "internal", "password management is not wired")
		return nil, false
	}
	return pm, true
}

func (o Options) handleChangeOwnPassword(w http.ResponseWriter, r *http.Request) {
	pm, ok := o.passwordManager(w)
	if !ok {
		return
	}
	me, _ := UserFrom(r.Context())
	if me.APIKey {
		writeError(w, http.StatusForbidden, "session_required",
			"this operation requires an interactive session, not an API key")
		return
	}
	var body selfPasswordBody
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_args", err.Error())
		return
	}
	if strings.TrimSpace(body.CurrentPassword) == "" || body.NewPassword == "" {
		writeError(w, http.StatusUnprocessableEntity, "invalid_args",
			"current_password and new_password are required")
		return
	}
	ip := o.clientIP(r)
	if !o.allowPasswordAttempt(w, r, ip) {
		return
	}
	revoked, err := pm.ChangeOwnPassword(r.Context(), me.ID, sessionToken(r),
		body.CurrentPassword, body.NewPassword)
	if err != nil {
		if errors.Is(err, auth.ErrInvalidCurrentPassword) {
			o.failPasswordAttempt(ip)
		}
		writeUserError(w, err)
		return
	}
	o.succeedPasswordAttempt(ip)
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "sessions_revoked": revoked, "must_change_password": false,
	})
}

func (o Options) handleResetUserPassword(w http.ResponseWriter, r *http.Request) {
	pm, ok := o.passwordManager(w)
	if !ok {
		return
	}
	id, ok := userID(w, r)
	if !ok {
		return
	}
	var body adminPasswordBody
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_args", err.Error())
		return
	}
	if strings.TrimSpace(body.CurrentPassword) == "" || body.Password == "" {
		writeError(w, http.StatusUnprocessableEntity, "invalid_args",
			"current_password and password are required")
		return
	}
	forceChange := true
	if body.ForceChange != nil {
		forceChange = *body.ForceChange
	}
	me, _ := UserFrom(r.Context())
	ip := o.clientIP(r)
	if !o.allowPasswordAttempt(w, r, ip) {
		return
	}
	revoked, err := pm.AdminResetPassword(r.Context(), me.ID, id,
		body.CurrentPassword, body.Password, forceChange)
	if err != nil {
		if errors.Is(err, auth.ErrInvalidCurrentPassword) {
			o.failPasswordAttempt(ip)
		}
		writeUserError(w, err)
		return
	}
	o.succeedPasswordAttempt(ip)
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "user_id": id, "sessions_revoked": revoked, "force_change": forceChange,
	})
}

func (o Options) handleIssuePasswordResetToken(w http.ResponseWriter, r *http.Request) {
	pm, ok := o.passwordManager(w)
	if !ok {
		return
	}
	id, ok := userID(w, r)
	if !ok {
		return
	}
	var body resetTokenBody
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_args", err.Error())
		return
	}
	if strings.TrimSpace(body.CurrentPassword) == "" {
		writeError(w, http.StatusUnprocessableEntity, "invalid_args", "current_password is required")
		return
	}
	me, _ := UserFrom(r.Context())
	ip := o.clientIP(r)
	if !o.allowPasswordAttempt(w, r, ip) {
		return
	}
	grant, err := pm.IssuePasswordResetToken(r.Context(), me.ID, id, body.CurrentPassword)
	if err != nil {
		if errors.Is(err, auth.ErrInvalidCurrentPassword) {
			o.failPasswordAttempt(ip)
		}
		writeUserError(w, err)
		return
	}
	o.succeedPasswordAttempt(ip)
	// The token must never be cached by a proxy or a browser.
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "username": grant.Username, "token": grant.Token,
		"expires_at": grant.ExpiresAt, "expires_in": grant.ExpiresIn,
	})
}

// handleResetWithToken is the public half. It is not behind requireAuth and is
// CSRF-exempt for the same reason: the single-use token in the body is the
// credential, and the request never relies on an ambient cookie. A cross-site
// form cannot guess 256 random bits; the per-IP limiter bounds online attempts.
func (o Options) handleResetWithToken(w http.ResponseWriter, r *http.Request) {
	pm, ok := o.passwordManager(w)
	if !ok {
		return
	}
	var body tokenResetBody
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_args", err.Error())
		return
	}
	if strings.TrimSpace(body.Username) == "" || strings.TrimSpace(body.Token) == "" ||
		body.NewPassword == "" {
		writeError(w, http.StatusUnprocessableEntity, "invalid_args",
			"username, token and new_password are required")
		return
	}
	ip := o.clientIP(r)
	if !o.allowPasswordAttempt(w, r, ip) {
		return
	}
	if _, err := pm.ResetPasswordWithToken(r.Context(), body.Username, body.Token, body.NewPassword); err != nil {
		if errors.Is(err, auth.ErrResetTokenInvalid) {
			o.failPasswordAttempt(ip)
		}
		writeUserError(w, err)
		return
	}
	o.succeedPasswordAttempt(ip)
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (o Options) allowPasswordAttempt(w http.ResponseWriter, r *http.Request, ip string) bool {
	if o.Limiter != nil && !o.Limiter.Allow(ip) {
		audit.Emit(r.Context(), audit.Event{Event: "auth.password_rate_limited",
			Extra: map[string]any{"ip": truncateString(ip, 200)}})
		writeError(w, http.StatusTooManyRequests, "rate_limited",
			"too many attempts, try again later")
		return false
	}
	return true
}

func (o Options) failPasswordAttempt(ip string) {
	if o.Limiter != nil {
		o.Limiter.Fail(ip)
	}
}

func (o Options) succeedPasswordAttempt(ip string) {
	if o.Limiter != nil {
		o.Limiter.Succeed(ip)
	}
}
