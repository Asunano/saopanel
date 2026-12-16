package api

// Session gates. They stay in their own file so the login handlers and this
// policy layer each fit the size budget.

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"saopanel/internal/auth"
	"saopanel/pkg/tool"
)

// APIKeyAuthenticator is the optional half of the auth service that resolves
// `Authorization: Bearer pk_...`. It stays separate from Auth so the router
// tests' fake does not have to grow ten methods it never calls.
type APIKeyAuthenticator interface {
	AuthenticateAPIKey(ctx context.Context, token string) (auth.User, bool, error)
}

// twoFactorSetupBlocked reports the runtime public-bind policy. It is shared
// by the JSON API gate and the phpMyAdmin page gate: a session that predates
// the policy, or whose 2FA was just disabled, must be re-evaluated on every
// request. Loopback and the explicit config-off path never query TOTP state.
func (o Options) twoFactorSetupBlocked(ctx context.Context, userID int64) (bool, error) {
	if !o.Require2FAOnPublic {
		return false, nil
	}
	if o.Auth == nil {
		return false, errors.New("auth is not wired")
	}
	st, err := o.Auth.TOTPStatusFor(ctx, userID)
	if err != nil {
		return false, err
	}
	return !st.Enabled, nil
}

// serveDev presents -dev as an admin, while preserving a principal a caller
// already injected (the invoke tests do, and future dev tooling may).
func (o Options) serveDev(next http.Handler, w http.ResponseWriter, r *http.Request) {
	if current, ok := r.Context().Value(userKey{}).(auth.User); ok && current.Username != "" {
		next.ServeHTTP(w, r)
		return
	}
	dev := auth.User{ID: 0, Username: "dev", Role: "admin"}
	next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), userKey{}, dev)))
}

// requireAuth rejects unauthenticated API calls with 401, which is the only
// signal the SPA needs to redirect to /login.
func (o Options) requireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if o.DevMode {
			o.serveDev(next, w, r)
			return
		}
		if o.Auth == nil {
			next.ServeHTTP(w, r)
			return
		}
		// csrfMiddleware may have already validated a bearer API key and
		// attached the principal. Reusing it avoids a second hash lookup and
		// keeps the API-key exemption limited to real keys.
		if u, ok := UserFrom(r.Context()); ok && u.APIKey {
			next.ServeHTTP(w, r)
			return
		}
		if token := bearerToken(r); token != "" {
			u, ok := o.apiKeyPrincipal(w, r, token)
			if !ok {
				return
			}
			// An API key is a script credential, not an interactive session:
			// the 2FA-setup restriction is a browser policy. The key's role and
			// scopes are its complete authorization.
			next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), userKey{}, u)))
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
		if !o.enforceSessionPolicy(w, r, u) {
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), userKey{}, u)))
	})
}

// enforceSessionPolicy applies the two session-level restrictions that are
// evaluated per request: a forced password rotation and the public-bind 2FA
// setup requirement. The bool is false when a response was already written.
func (o Options) enforceSessionPolicy(w http.ResponseWriter, r *http.Request, u auth.User) bool {
	// A forced rotation is checked before the 2FA restriction: changing the
	// password is the one action such a session may still take, and it must
	// remain reachable when both flags are set.
	if u.MustChangePassword && !mustChangePathAllowed(r.URL.Path) {
		writeError(w, http.StatusForbidden, "password_change_required",
			"change the password before using the panel")
		return false
	}
	// Public-bind policy is a runtime check, not only a login-time flag. This
	// covers sessions that predate the switch and a full session whose 2FA was
	// just disabled. A status read failure is fail-closed: the panel cannot
	// prove the second factor is on.
	policyBlocked, err := o.twoFactorSetupBlocked(r.Context(), u.ID)
	if err != nil {
		o.Logger.Error("two-factor status check failed", "err", err)
		writeError(w, http.StatusServiceUnavailable, "two_factor_unavailable",
			"cannot verify two-factor authentication state")
		return false
	}
	if (u.Restricted || policyBlocked) && !restrictedPathAllowed(r.URL.Path) {
		writeError(w, http.StatusForbidden, "two_factor_setup_required",
			"enable two-factor authentication before using this endpoint")
		return false
	}
	return true
}

// apiKeyPrincipal validates a bearer key and writes the 401/500/503 response
// itself. The bool is false when a response was already written.
func (o Options) apiKeyPrincipal(w http.ResponseWriter, r *http.Request, token string) (auth.User, bool) {
	if !strings.HasPrefix(token, "pk_") {
		writeError(w, http.StatusUnauthorized, "invalid_api_key", "invalid api key")
		return auth.User{}, false
	}
	au, ok := o.Auth.(APIKeyAuthenticator)
	if !ok {
		writeError(w, http.StatusServiceUnavailable, "internal", "api keys are not wired")
		return auth.User{}, false
	}
	u, valid, err := au.AuthenticateAPIKey(r.Context(), token)
	if err != nil {
		o.Logger.Error("api key lookup failed", "err", err)
		writeError(w, http.StatusInternalServerError, "internal", "api key lookup failed")
		return auth.User{}, false
	}
	if !valid {
		writeError(w, http.StatusUnauthorized, "invalid_api_key", "invalid api key")
		return auth.User{}, false
	}
	return u, true
}

// restrictedPathAllowed is the complete surface of a restricted session:
// enough to see the app shell, log out and finish 2FA setup. Business APIs are
// deliberately absent.
func restrictedPathAllowed(path string) bool {
	switch path {
	case "/api/modules", "/api/auth/session", "/api/auth/logout",
		"/api/auth/password", "/api/auth/2fa/status", "/api/auth/2fa/setup",
		"/api/auth/2fa/enable", "/api/auth/2fa/disable":
		return true
	}
	// Everything else is denied, including recovery-code rotation: a session
	// that has not satisfied the public-bind policy may only finish setup.
	return false
}

// mustChangePathAllowed is the complete surface of a forced-password-rotation
// session: read the bootstrap, log out, or set the new password. Everything
// else, including 2FA enrolment, waits until the inherited password is gone.
func mustChangePathAllowed(path string) bool {
	return path == "/api/auth/session" || path == "/api/auth/logout" ||
		path == "/api/auth/password"
}

// requireAdmin is a role gate for administrator-only handler groups. Per-account
// 2FA deliberately does not use it: every human account owns its own factor.
func (o Options) requireAdmin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, ok := UserFrom(r.Context())
		if !ok || !auth.IsAdmin(u.Role) {
			writeError(w, http.StatusForbidden, "admin_required", "administrator session required")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// adminOK is the in-handler administrator gate for the BFF v1 write surface.
// The router cannot use requireAdmin there: one handler dispatches both reads
// and writes, so each write handler checks the principal itself. A script API
// key is allowed when its role is admin — unlike requireAdminSession this is
// not an interactive-only operation, and the agent still verifies the approval
// token. The bool is false when the 403 was already written.
func (o Options) adminOK(w http.ResponseWriter, r *http.Request) bool {
	if u, ok := UserFrom(r.Context()); ok && auth.IsAdmin(u.Role) {
		return true
	}
	writeError(w, http.StatusForbidden, "admin_required", "administrator role required")
	return false
}

// requireAdminSession is the stricter variant for identity and system
// configuration. A script key must not be able to mint another admin, rewrite
// the IP allowlist or rotate the entrance path, even when it carries the
// destructive scope: those are human-session operations.
func (o Options) requireAdminSession(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, ok := UserFrom(r.Context())
		if !ok || !auth.IsAdmin(u.Role) {
			writeError(w, http.StatusForbidden, "admin_required", "administrator session required")
			return
		}
		if u.APIKey {
			writeError(w, http.StatusForbidden, "session_required",
				"this operation requires an interactive administrator session, not an API key")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// requireInteractiveSession allows every signed-in human account but refuses
// a script API key. Per-account security actions (2FA, recovery codes) must be
// available to viewer/operator accounts too, while a key cannot enrol a second
// factor for the person who minted it.
func (o Options) requireInteractiveSession(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, ok := UserFrom(r.Context())
		if !ok {
			writeError(w, http.StatusUnauthorized, "unauthenticated", "login required")
			return
		}
		if u.APIKey {
			writeError(w, http.StatusForbidden, "session_required",
				"this operation requires an interactive session, not an API key")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// bearerToken extracts the Bearer scheme case-insensitively and returns "" for
// any other Authorization header.
func bearerToken(r *http.Request) string {
	raw := strings.TrimSpace(r.Header.Get("Authorization"))
	const prefix = "bearer "
	if len(raw) <= len(prefix) || !strings.EqualFold(raw[:len(prefix)], prefix) {
		return ""
	}
	return strings.TrimSpace(raw[len(prefix):])
}

// allowRisk is the small role gate for REST endpoints that are writes but do
// not go through invoke (job submit/cancel, approval decisions). It uses the
// same policy as the tool gate so a viewer cannot bypass the risk model by
// calling a job route directly.
func (o Options) allowRisk(w http.ResponseWriter, r *http.Request, risk tool.Risk) bool {
	u, ok := UserFrom(r.Context())
	if !ok {
		if o.DevMode {
			return true
		}
		writeError(w, http.StatusUnauthorized, "unauthenticated", "login required")
		return false
	}
	if !auth.Can(u.Role, risk) {
		writeError(w, http.StatusForbidden, "permission_denied",
			"this role may not perform the requested operation")
		return false
	}
	if u.APIKey && risk == tool.RiskDestructive && !auth.AllowsDestructive(u.Scopes) {
		writeError(w, http.StatusForbidden, "permission_denied",
			"this api key may not run destructive tools")
		return false
	}
	return true
}

type userKey struct{}

// UserFrom returns the authenticated user attached by requireAuth.
func UserFrom(ctx context.Context) (auth.User, bool) {
	u, ok := ctx.Value(userKey{}).(auth.User)
	return u, ok
}

// agentWriteActor names the human (or key) behind a BFF write for the agent's
// audit trail; a request with no username falls back to local-admin.
func agentWriteActor(r *http.Request) string {
	if u, ok := UserFrom(r.Context()); ok && strings.TrimSpace(u.Username) != "" {
		return u.Username
	}
	return "local-admin"
}
