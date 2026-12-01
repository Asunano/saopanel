package api

import (
	"errors"
	"net/http"

	"saopanel/internal/auth"
)

type totpStatusResponse struct {
	auth.TOTPStatus
	RequiredByPolicy bool   `json:"required_by_policy"`
	Account          string `json:"account"`
}

func (o Options) authWired(w http.ResponseWriter) bool {
	if o.Auth == nil {
		writeError(w, http.StatusServiceUnavailable, "internal", "auth is not wired")
		return false
	}
	return true
}

// twoFactorUser is the session principal for per-account 2FA. There is no
// user id in the request body: a caller can only manage its own factor.
func (o Options) twoFactorUser(w http.ResponseWriter, r *http.Request) (auth.User, bool) {
	u, ok := UserFrom(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "unauthenticated", "login required")
		return auth.User{}, false
	}
	return u, true
}

func (o Options) handleTOTPStatus(w http.ResponseWriter, r *http.Request) {
	if !o.authWired(w) {
		return
	}
	u, ok := o.twoFactorUser(w, r)
	if !ok {
		return
	}
	st, err := o.Auth.TOTPStatusFor(r.Context(), u.ID)
	if err != nil {
		o.Logger.Error("read TOTP status", "err", err)
		writeError(w, http.StatusInternalServerError, "internal", "cannot read two-factor status")
		return
	}
	writeJSON(w, http.StatusOK, totpStatusResponse{
		TOTPStatus:       st,
		RequiredByPolicy: o.Require2FAOnPublic,
		Account:          u.Username,
	})
}

func (o Options) handleTOTPSetup(w http.ResponseWriter, r *http.Request) {
	if !o.authWired(w) {
		return
	}
	u, ok := o.twoFactorUser(w, r)
	if !ok {
		return
	}
	setup, err := o.Auth.BeginTOTPSetupFor(r.Context(), u.ID)
	switch {
	case errors.Is(err, auth.ErrTOTPAlreadyEnabled):
		writeError(w, http.StatusConflict, "already_enabled", "two-factor authentication is already enabled")
	case err != nil:
		o.Logger.Error("begin TOTP setup", "err", err)
		writeError(w, http.StatusInternalServerError, "internal", "cannot start two-factor setup")
	default:
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, http.StatusOK, setup)
	}
}

func (o Options) handleTOTPEnable(w http.ResponseWriter, r *http.Request) {
	if !o.authWired(w) {
		return
	}
	u, ok := o.twoFactorUser(w, r)
	if !ok {
		return
	}
	var in struct {
		Code string `json:"code"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_args", err.Error())
		return
	}
	if in.Code == "" {
		writeError(w, http.StatusBadRequest, "invalid_args", "code is required")
		return
	}
	res, err := o.Auth.EnableTOTPFor(r.Context(), u.ID, in.Code, sessionToken(r))
	switch {
	case errors.Is(err, auth.ErrInvalidSecondFactor):
		// 422, not 401: this request already has a valid administrator
		// session, and a 401 would make the SPA drop that session.
		writeError(w, http.StatusUnprocessableEntity, "invalid_code", "invalid one-time code")
	case errors.Is(err, auth.ErrTOTPAlreadyEnabled):
		writeError(w, http.StatusConflict, "already_enabled", "two-factor authentication is already enabled")
	case errors.Is(err, auth.ErrTOTPSetupNotStarted):
		writeError(w, http.StatusConflict, "not_started", "two-factor setup has not been started")
	case err != nil:
		o.Logger.Error("enable TOTP", "err", err)
		writeError(w, http.StatusInternalServerError, "internal", "cannot enable two-factor authentication")
	default:
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, http.StatusOK, res)
	}
}

func (o Options) handleTOTPDisable(w http.ResponseWriter, r *http.Request) {
	if !o.authWired(w) {
		return
	}
	u, ok := o.twoFactorUser(w, r)
	if !ok {
		return
	}
	ip := o.clientIP(r)
	if o.Limiter != nil && !o.Limiter.Allow(ip) {
		o.auditRateLimited(r, ip)
		writeError(w, http.StatusTooManyRequests, "rate_limited", "too many attempts, try again later")
		return
	}
	var in struct {
		Password string `json:"password"`
		Code     string `json:"code"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_args", err.Error())
		return
	}
	if in.Password == "" || in.Code == "" {
		writeError(w, http.StatusBadRequest, "invalid_args", "password and code are required")
		return
	}
	err := o.Auth.DisableTOTPFor(r.Context(), u.ID, in.Password, in.Code)
	switch {
	case errors.Is(err, auth.ErrInvalidCredentials), errors.Is(err, auth.ErrInvalidSecondFactor):
		if o.Limiter != nil {
			o.Limiter.Fail(ip)
		}
		writeError(w, http.StatusUnprocessableEntity, "invalid_credentials",
			"invalid password or one-time code")
	case errors.Is(err, auth.ErrTOTPNotEnabled):
		writeError(w, http.StatusConflict, "not_enabled", "two-factor authentication is not enabled")
	case err != nil:
		o.Logger.Error("disable TOTP", "err", err)
		writeError(w, http.StatusInternalServerError, "internal", "cannot disable two-factor authentication")
	default:
		if o.Limiter != nil {
			o.Limiter.Succeed(ip)
		}
		writeJSON(w, http.StatusOK, map[string]any{"enabled": false})
	}
}
