package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"saopanel/internal/auth"
	"saopanel/internal/core/audit"
)

// Auth is the auth service surface the transport needs. Interface so router
// tests can inject a fake without a database.
type Auth interface {
	HasUsers(ctx context.Context) (bool, error)
	Setup(ctx context.Context, username, password string) (auth.User, error)
	Login(ctx context.Context, in auth.LoginInput) (auth.LoginResult, error)
	LoginSecondFactor(ctx context.Context, challenge, code, ip, ua string) (auth.LoginResult, error)
	Session(ctx context.Context, token string) (auth.User, bool, error)
	Logout(ctx context.Context, token string) error
	TOTPStatusFor(ctx context.Context, userID int64) (auth.TOTPStatus, error)
	BeginTOTPSetupFor(ctx context.Context, userID int64) (auth.TOTPSetup, error)
	EnableTOTPFor(ctx context.Context, userID int64, code, sessionToken string) (auth.TOTPEnableResult, error)
	DisableTOTPFor(ctx context.Context, userID int64, password, code string) error
	ListSessions(ctx context.Context, currentToken string) ([]auth.SessionInfo, error)
	RevokeSession(ctx context.Context, currentToken, id string) error
	RegenerateRecoveryCodesFor(ctx context.Context, userID int64, password, code string) (auth.TOTPRecoveryResult, error)
}

// sessionResponse is the SPA's bootstrap call: it decides between the login
// page, the first-run wizard and the dashboard before any other request fires.
type sessionResponse struct {
	Authenticated          bool       `json:"authenticated"`
	SetupRequired          bool       `json:"setup_required"`
	TwoFactorEnabled       bool       `json:"two_factor_enabled,omitempty"`
	TwoFactorSetupRequired bool       `json:"two_factor_setup_required"`
	MustChangePassword     bool       `json:"must_change_password"`
	Dev                    bool       `json:"dev,omitempty"`
	User                   *auth.User `json:"user,omitempty"`
}

func (o Options) handleSession(w http.ResponseWriter, r *http.Request) {
	// The login/setup forms need this before they submit. Doing it here keeps
	// the token readable (not HttpOnly) while the session remains HttpOnly.
	issueCSRFCookie(w, r, false)
	w.Header().Set("Cache-Control", "no-store")
	resp := sessionResponse{Dev: o.DevMode}

	if o.DevMode {
		// -dev disables authentication (01 §3.3). The build tag keeps this
		// path out of release binaries entirely; DevMode is only ever true
		// there.
		resp.Authenticated = true
		resp.User = &auth.User{ID: 0, Username: "dev", Role: "admin"}
		writeJSON(w, http.StatusOK, resp)
		return
	}
	if o.Auth == nil {
		writeError(w, http.StatusServiceUnavailable, "internal", "auth is not wired")
		return
	}

	has, err := o.Auth.HasUsers(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal", "cannot read users")
		return
	}
	resp.SetupRequired = !has

	if u, ok, err := o.Auth.Session(r.Context(), sessionToken(r)); err != nil {
		writeError(w, http.StatusInternalServerError, "internal", "cannot read session")
		return
	} else if ok {
		resp.Authenticated = true
		resp.User = &u
		resp.TwoFactorSetupRequired = u.Restricted
		resp.MustChangePassword = u.MustChangePassword
		if st, err := o.Auth.TOTPStatusFor(r.Context(), u.ID); err == nil {
			resp.TwoFactorEnabled = st.Enabled
			if o.Require2FAOnPublic && !st.Enabled {
				resp.TwoFactorSetupRequired = true
			}
		} else if o.Require2FAOnPublic {
			// Fail closed: the bootstrap cannot prove 2FA is on.
			resp.TwoFactorSetupRequired = true
		}
	}
	writeJSON(w, http.StatusOK, resp)
}

type credentials struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

func (o Options) handleSetup(w http.ResponseWriter, r *http.Request) {
	if o.Auth == nil {
		writeError(w, http.StatusServiceUnavailable, "internal", "auth is not wired")
		return
	}
	var in credentials
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_args", err.Error())
		return
	}
	u, err := o.Auth.Setup(r.Context(), in.Username, in.Password)
	switch {
	case errors.Is(err, auth.ErrUserExists):
		writeError(w, http.StatusConflict, "conflict", "administrator already exists")
		return
	case errors.Is(err, auth.ErrWeakPassword), errors.Is(err, auth.ErrInvalidUsername):
		writeError(w, http.StatusUnprocessableEntity, "invalid_args", err.Error())
		return
	case err != nil:
		o.Logger.Error("setup failed", "err", err)
		writeError(w, http.StatusInternalServerError, "internal", "cannot create administrator")
		return
	}
	// Log the new admin straight in: setup is the one moment the password is
	// known to be correct, asking for it again is pure friction. On a public
	// bind this is a restricted session until TOTP is enabled.
	res, err := o.Auth.Login(r.Context(), auth.LoginInput{
		Username: in.Username, Password: in.Password,
		IP: o.clientIP(r), UserAgent: r.UserAgent(),
		RestrictedIfNoSecondFactor: o.Require2FAOnPublic,
	})
	resp := map[string]any{"user": u, "must_change_password": false}
	if err == nil && !res.TwoFactorRequired {
		setSessionCookie(w, r, res.Token, res.Expires)
		resp["must_change_password"] = res.User.MustChangePassword
		if res.User.Restricted {
			resp["two_factor_setup_required"] = true
		}
	}
	writeJSON(w, http.StatusOK, resp)
}

func (o Options) handleLogin(w http.ResponseWriter, r *http.Request) {
	if o.Auth == nil {
		writeError(w, http.StatusServiceUnavailable, "internal", "auth is not wired")
		return
	}
	ip := o.clientIP(r)
	if o.Limiter != nil && !o.Limiter.Allow(ip) {
		o.auditRateLimited(r, ip)
		writeError(w, http.StatusTooManyRequests, "rate_limited", "too many attempts, try again later")
		return
	}

	var in credentials
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_args", err.Error())
		return
	}
	res, err := o.Auth.Login(r.Context(), auth.LoginInput{
		Username: in.Username, Password: in.Password,
		IP: ip, UserAgent: r.UserAgent(),
		RestrictedIfNoSecondFactor: o.Require2FAOnPublic,
	})
	if err != nil {
		if o.Limiter != nil && errors.Is(err, auth.ErrInvalidCredentials) {
			o.Limiter.Fail(ip)
		}
		if errors.Is(err, auth.ErrInvalidCredentials) {
			writeError(w, http.StatusUnauthorized, "invalid_credentials",
				"invalid username, password or one-time code")
			return
		}
		o.Logger.Error("login failed", "err", err)
		writeError(w, http.StatusInternalServerError, "internal", "login failed")
		return
	}
	if res.TwoFactorRequired {
		// Password accepted, login not complete: no cookie is set and the
		// limiter's failure history is untouched.
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, http.StatusAccepted, map[string]any{
			"two_factor_required": true,
			"challenge":           res.Challenge,
			"expires_in":          int(time.Until(res.ChallengeExpires).Seconds()),
		})
		return
	}
	if o.Limiter != nil {
		o.Limiter.Succeed(ip)
	}
	setSessionCookie(w, r, res.Token, res.Expires)
	body := map[string]any{"user": res.User, "must_change_password": res.User.MustChangePassword}
	if res.User.Restricted {
		body["two_factor_setup_required"] = true
	}
	writeJSON(w, http.StatusOK, body)
}

func (o Options) handleLoginSecondFactor(w http.ResponseWriter, r *http.Request) {
	if o.Auth == nil {
		writeError(w, http.StatusServiceUnavailable, "internal", "auth is not wired")
		return
	}
	ip := o.clientIP(r)
	if o.Limiter != nil && !o.Limiter.Allow(ip) {
		o.auditRateLimited(r, ip)
		writeError(w, http.StatusTooManyRequests, "rate_limited", "too many attempts, try again later")
		return
	}
	var in struct {
		Challenge string `json:"challenge"`
		Code      string `json:"code"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_args", err.Error())
		return
	}
	if strings.TrimSpace(in.Challenge) == "" || strings.TrimSpace(in.Code) == "" {
		writeError(w, http.StatusBadRequest, "invalid_args", "challenge and code are required")
		return
	}
	res, err := o.Auth.LoginSecondFactor(r.Context(), in.Challenge, in.Code, ip, r.UserAgent())
	if err != nil {
		if o.Limiter != nil && errors.Is(err, auth.ErrInvalidCredentials) {
			o.Limiter.Fail(ip)
		}
		if errors.Is(err, auth.ErrInvalidCredentials) {
			writeError(w, http.StatusUnauthorized, "invalid_credentials",
				"invalid username, password or one-time code")
			return
		}
		o.Logger.Error("second factor failed", "err", err)
		writeError(w, http.StatusInternalServerError, "internal", "login failed")
		return
	}
	if o.Limiter != nil {
		o.Limiter.Succeed(ip)
	}
	setSessionCookie(w, r, res.Token, res.Expires)
	writeJSON(w, http.StatusOK, map[string]any{
		"user": res.User, "must_change_password": res.User.MustChangePassword,
	})
}

func (o Options) handleLogout(w http.ResponseWriter, r *http.Request) {
	if o.Auth != nil {
		if err := o.Auth.Logout(r.Context(), sessionToken(r)); err != nil {
			o.Logger.Warn("logout failed", "err", err)
		}
	}
	// Logging out closes the door as well as the session: the next visit must
	// go through the entrance again (06 §3.2.1).
	clearSessionCookie(w, r)
	clearGateCookie(w, r)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func sessionToken(r *http.Request) string {
	if c, err := r.Cookie(auth.SessionCookie); err == nil {
		return c.Value
	}
	return ""
}

func setSessionCookie(w http.ResponseWriter, r *http.Request, token string, expires time.Time) {
	http.SetCookie(w, &http.Cookie{
		Name:     auth.SessionCookie,
		Value:    token,
		Path:     "/",
		Expires:  expires,
		MaxAge:   int(time.Until(expires).Seconds()),
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
		Secure:   isHTTPS(r),
	})
	// Rotate on every login/session creation so a token observed before
	// authentication cannot be replayed after it.
	issueCSRFCookie(w, r, true)
}

func clearSessionCookie(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name:     auth.SessionCookie,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
		Secure:   isHTTPS(r),
	})
	clearCSRFCookie(w, r)
}

// isHTTPS trusts the socket, plus X-Forwarded-Proto only when the request
// arrived from a trusted proxy. ipAllowlist attaches that decision for every
// request; direct handler calls fall back to the secure loopback-only default.
func isHTTPS(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	trusted, ok := r.Context().Value(trustedProxyKey{}).(bool)
	if !ok {
		trusted = isLoopbackRemote(r.RemoteAddr)
	}
	return trusted && strings.EqualFold(strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")), "https")
}

// auditRateLimited records the request that the limiter refused. The username
// is unknown at this point (the body is not read), so the event names only the
// address.
func (o Options) auditRateLimited(r *http.Request, ip string) {
	audit.Emit(r.Context(), audit.Event{
		Event: "auth.login_rate_limited",
		Extra: map[string]any{"ip": truncateString(ip, 200)},
	})
}

func truncateString(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

// decodeJSON enforces a 1MB body and rejects unknown fields: a typo in the SPA
// must fail loudly, and a huge body must never be read into memory (01 §3.3).
func decodeJSON(r *http.Request, dst any) error {
	r.Body = http.MaxBytesReader(nil, r.Body, 1<<20)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	return nil
}
