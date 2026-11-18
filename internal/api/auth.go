package api

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"strings"
	"time"

	"saopanel/internal/auth"
)

// Auth is the auth service surface the transport needs. Interface so router
// tests can inject a fake without a database.
type Auth interface {
	HasUsers(ctx context.Context) (bool, error)
	Setup(ctx context.Context, username, password string) (auth.User, error)
	Login(ctx context.Context, username, password, ip, ua string) (auth.User, string, time.Time, error)
	Session(ctx context.Context, token string) (auth.User, bool, error)
	Logout(ctx context.Context, token string) error
}

// sessionResponse is the SPA's bootstrap call: it decides between the login
// page, the first-run wizard and the dashboard before any other request fires.
type sessionResponse struct {
	Authenticated bool       `json:"authenticated"`
	SetupRequired bool       `json:"setup_required"`
	Dev           bool       `json:"dev,omitempty"`
	User          *auth.User `json:"user,omitempty"`
}

func (o Options) handleSession(w http.ResponseWriter, r *http.Request) {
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
	// known to be correct, asking for it again is pure friction.
	if _, token, expires, err := o.Auth.Login(r.Context(), in.Username, in.Password, clientIP(r), r.UserAgent()); err == nil {
		setSessionCookie(w, r, token, expires)
	}
	writeJSON(w, http.StatusOK, map[string]any{"user": u})
}

func (o Options) handleLogin(w http.ResponseWriter, r *http.Request) {
	if o.Auth == nil {
		writeError(w, http.StatusServiceUnavailable, "internal", "auth is not wired")
		return
	}
	ip := clientIP(r)
	if o.Limiter != nil && !o.Limiter.Allow(ip) {
		writeError(w, http.StatusTooManyRequests, "rate_limited", "too many attempts, try again later")
		return
	}

	var in credentials
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_args", err.Error())
		return
	}
	u, token, expires, err := o.Auth.Login(r.Context(), in.Username, in.Password, ip, r.UserAgent())
	if err != nil {
		if o.Limiter != nil {
			o.Limiter.Fail(ip)
		}
		if errors.Is(err, auth.ErrInvalidCredentials) {
			writeError(w, http.StatusUnauthorized, "unauthenticated", "invalid username or password")
			return
		}
		o.Logger.Error("login failed", "err", err)
		writeError(w, http.StatusInternalServerError, "internal", "login failed")
		return
	}
	if o.Limiter != nil {
		o.Limiter.Succeed(ip)
	}
	setSessionCookie(w, r, token, expires)
	writeJSON(w, http.StatusOK, map[string]any{"user": u})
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

// requireAuth rejects unauthenticated API calls with 401, which is the only
// signal the SPA needs to redirect to /login.
func (o Options) requireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if o.DevMode || o.Auth == nil {
			next.ServeHTTP(w, r)
			return
		}
		u, ok, err := o.Auth.Session(r.Context(), sessionToken(r))
		if err != nil {
			writeError(w, http.StatusInternalServerError, "internal", "session lookup failed")
			return
		}
		if !ok {
			writeError(w, http.StatusUnauthorized, "unauthenticated", "login required")
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), userKey{}, u)))
	})
}

type userKey struct{}

// UserFrom returns the authenticated user attached by requireAuth.
func UserFrom(ctx context.Context) (auth.User, bool) {
	u, ok := ctx.Value(userKey{}).(auth.User)
	return u, ok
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
		SameSite: http.SameSiteLaxMode,
		Secure:   isHTTPS(r),
	})
}

func clearSessionCookie(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name:     auth.SessionCookie,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   isHTTPS(r),
	})
}

// isHTTPS trusts the socket, plus X-Forwarded-Proto only when the request
// arrived over loopback (i.e. from our own reverse proxy).
func isHTTPS(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil && host == "127.0.0.1" {
		return strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
	}
	return false
}

// clientIP is the socket address; X-Forwarded-For is honoured only from
// loopback (01 §3.3: trusted proxies only).
func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	if host == "127.0.0.1" || host == "::1" {
		if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
			if first, _, ok := strings.Cut(xff, ","); ok {
				return strings.TrimSpace(first)
			}
			return strings.TrimSpace(xff)
		}
	}
	return host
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
