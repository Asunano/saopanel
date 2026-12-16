package api

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"net/http"
	"strings"
	"time"
)

// CSRFCookie is readable by the SPA on purpose: it is the cookie half of the
// double-submit pair. The session cookie stays HttpOnly.
const CSRFCookie = "saopanel_csrf"

const (
	csrfHeader     = "X-CSRF-Token"
	csrfTokenBytes = 32
	csrfCookieTTL  = 7 * 24 * time.Hour
)

// csrfMiddleware enforces double-submit CSRF for every unsafe cookie request.
// The exceptions are deliberate and narrow: /agent and /mcp authenticate with
// a bearer credential, phpMyAdmin has its own anti-CSRF tokens, entrance form
// posts carry a path-derived HMAC token, and the token reset endpoint has no
// ambient session at all (the body token is the credential).
func (o Options) csrfMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if o.DevMode || csrfSafeMethod(r.Method) || o.csrfExempt(r) {
			next.ServeHTTP(w, r)
			return
		}
		if token := bearerToken(r); strings.HasPrefix(token, "pk_") {
			u, ok := o.apiKeyPrincipal(w, r, token)
			if !ok {
				return
			}
			next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), userKey{}, u)))
			return
		}
		c, err := r.Cookie(CSRFCookie)
		header := strings.TrimSpace(r.Header.Get(csrfHeader))
		if err != nil || c.Value == "" || header == "" ||
			subtle.ConstantTimeCompare([]byte(c.Value), []byte(header)) != 1 {
			writeError(w, http.StatusForbidden, "csrf_invalid",
				"invalid or missing CSRF token")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func csrfSafeMethod(method string) bool {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return true
	default:
		return false
	}
}

func (o Options) csrfExempt(r *http.Request) bool {
	switch r.URL.Path {
	case "/healthz", "/api/health", "/agent", "/agent/tunnel":
		return true
	case "/api/auth/password/reset":
		// The token in the body is the only credential: this endpoint reads no
		// session cookie, so a cross-site form has nothing to ride on and a
		// 256-bit single-use token is not guessable. The entrance form posts to
		// the gate path instead and keeps its own HMAC CSRF token.
		return true
	}
	// /mcp authenticates script keys with a Bearer header and sessions with a
	// cookie. It skips the global check so requireAuth can answer 401 for a
	// missing credential; requireSessionCSRF below re-applies the same
	// double-submit check after the principal is known.
	if r.URL.Path == "/mcp" {
		return true
	}
	if isPHPMyAdminPath(r.URL.Path) {
		return true
	}
	return o.Gate != nil && o.Gate.Path() != "" && isEntrance(r.URL.Path, o.Gate.Path())
}

// requireSessionCSRF is the /mcp variant of csrfMiddleware. It runs after
// requireAuth, so a request with no credential is already a 401. Bearer API
// keys are exempt (a browser cannot attach one cross-site); a cookie session
// still needs the double-submit pair.
func (o Options) requireSessionCSRF(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, ok := UserFrom(r.Context())
		if o.DevMode || !ok || u.APIKey {
			next.ServeHTTP(w, r)
			return
		}
		c, err := r.Cookie(CSRFCookie)
		header := strings.TrimSpace(r.Header.Get(csrfHeader))
		if err != nil || c.Value == "" || header == "" ||
			subtle.ConstantTimeCompare([]byte(c.Value), []byte(header)) != 1 {
			writeError(w, http.StatusForbidden, "csrf_invalid",
				"invalid or missing CSRF token")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// ensureCSRFCookie keeps an existing token or issues a new one. Login calls
// this with rotate=true to avoid token fixation; the session bootstrap calls
// it with rotate=false so a refresh does not churn the token.
func issueCSRFCookie(w http.ResponseWriter, r *http.Request, rotate bool) {
	if !rotate {
		if c, err := r.Cookie(CSRFCookie); err == nil && looksLikeCSRFCookie(c.Value) {
			return
		}
	}
	http.SetCookie(w, &http.Cookie{
		Name:     CSRFCookie,
		Value:    newCSRFCookie(),
		Path:     "/",
		MaxAge:   int(csrfCookieTTL.Seconds()),
		Expires:  time.Now().Add(csrfCookieTTL),
		HttpOnly: false,
		SameSite: http.SameSiteStrictMode,
		Secure:   isHTTPS(r),
	})
}

func clearCSRFCookie(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name:     CSRFCookie,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: false,
		SameSite: http.SameSiteStrictMode,
		Secure:   isHTTPS(r),
	})
}

func newCSRFCookie() string {
	var b [csrfTokenBytes]byte
	if _, err := rand.Read(b[:]); err != nil {
		// A predictable token would silently weaken the control. Panic is
		// recovered by the router and becomes a 500, never a weak cookie.
		panic("saopanel: cannot generate CSRF token")
	}
	return base64.RawURLEncoding.EncodeToString(b[:])
}

func looksLikeCSRFCookie(value string) bool {
	if len(value) != base64.RawURLEncoding.EncodedLen(csrfTokenBytes) {
		return false
	}
	raw, err := base64.RawURLEncoding.DecodeString(value)
	return err == nil && len(raw) == csrfTokenBytes
}
