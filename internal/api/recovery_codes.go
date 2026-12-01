package api

// Recovery-code rotation shares the disable-2FA shape: password plus a live
// second factor, the same per-IP limiter and the same generic 422 answer.

import (
	"errors"
	"net/http"

	"saopanel/internal/auth"
)

func (o Options) handleRegenerateRecoveryCodes(w http.ResponseWriter, r *http.Request) {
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
	res, err := o.Auth.RegenerateRecoveryCodesFor(r.Context(), u.ID, in.Password, in.Code)
	switch {
	case errors.Is(err, auth.ErrInvalidCredentials), errors.Is(err, auth.ErrInvalidSecondFactor):
		if o.Limiter != nil {
			o.Limiter.Fail(ip)
		}
		writeError(w, http.StatusUnprocessableEntity, "invalid_credentials",
			"invalid password or one-time code")
	case errors.Is(err, auth.ErrTOTPNotEnabled):
		writeError(w, http.StatusConflict, "not_enabled", "two-factor authentication is not enabled")
	case errors.Is(err, auth.ErrTOTPUnavailable):
		writeError(w, http.StatusServiceUnavailable, "two_factor_unavailable",
			"two-factor authentication is unavailable")
	case err != nil:
		o.Logger.Error("regenerate recovery codes", "err", err)
		writeError(w, http.StatusInternalServerError, "internal", "cannot regenerate recovery codes")
	default:
		if o.Limiter != nil {
			o.Limiter.Succeed(ip)
		}
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, http.StatusOK, res)
	}
}
