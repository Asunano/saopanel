package api

import (
	"net/http"
	"net/url"
	"strings"
	"time"

	"saopanel/internal/gate"
)

// Entrance is the one-time gate (06 §3.2.1). Implemented by gate.State; an
// interface so router tests can drive the gate without touching config files.
type Entrance interface {
	Enabled() bool
	Path() string
	Epoch() int
	TTL() time.Duration
	Token() string
	Valid(string) bool
	SetEnabled(bool) error
	SetTTL(time.Duration) error
	Reset() (string, error)
}

// gateExempt lists the paths that must never be gated.
//
// /healthz is the documented liveness probe (06 §3.3 step 9) and /agent is the
// node handshake: gating either would break monitoring and every node the
// moment a gate cookie expires. /api/health stays reachable too because the
// M0-5 memory harness and `saopanel healthcheck` predate /healthz; it exposes
// no user data.
var gateExempt = map[string]bool{
	"/healthz":     true,
	"/api/health":  true,
	"/agent":       true,
	"/favicon.ico": true,
}

// gateMiddleware is the whole gate: one door, one cookie, everything else 404.
func (o Options) gateMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if o.Gate == nil || gateExempt[r.URL.Path] {
			next.ServeHTTP(w, r)
			return
		}

		path := o.Gate.Path()
		atEntrance := path != "" && isEntrance(r.URL.Path, path)

		if !o.Gate.Enabled() {
			// Gate off: "/" is the panel and the entrance path is gone. It must
			// 404 rather than fall through to the SPA, otherwise turning the
			// gate off would leave a second, permanently accessible entry.
			if atEntrance {
				o.notFoundOrLimited(w, r)
				return
			}
			next.ServeHTTP(w, r)
			return
		}

		if atEntrance {
			o.serveEntrance(w, r)
			return
		}

		if c, err := r.Cookie(gate.Cookie); err == nil && o.Gate.Valid(c.Value) {
			next.ServeHTTP(w, r)
			return
		}

		// Gate expired (or never passed). A still-valid session means this is
		// the same person, not a scanner: send the browser through the
		// entrance, which re-issues the gate and bounces it back. A user who is
		// also logged out gets a plain 404, exactly like an unknown path.
		if o.hasSession(r) && isNavigation(r) {
			target := "/" + path + "?next=" + url.QueryEscape(safeNext(r.URL.Path))
			http.Redirect(w, r, target, http.StatusFound)
			return
		}
		o.notFoundOrLimited(w, r)
	})
}

// isEntrance matches "/<path>" and its trailing-slash spelling only. A deeper
// path is not part of the door: the panel lives at "/" once the gate is open,
// so "/<path>/api/..." is just another 404.
func isEntrance(p, path string) bool {
	return p == "/"+path || p == "/"+path+"/"
}

// notFoundOrLimited counts unmatched paths against the same per-IP budget as
// failed logins. The body and headers are identical for every miss, so probing
// for the entrance cannot be told apart from probing for a random word.
func (o Options) notFoundOrLimited(w http.ResponseWriter, r *http.Request) {
	if o.Limiter != nil && !o.Limiter.Probe(o.clientIP(r)) {
		writeError(w, http.StatusTooManyRequests, "rate_limited", "too many requests")
		return
	}
	writeError(w, http.StatusNotFound, "not_found", "not found")
}

func (o Options) hasSession(r *http.Request) bool {
	if o.DevMode {
		return true
	}
	if o.Auth == nil {
		return false
	}
	_, ok, err := o.Auth.Session(r.Context(), sessionToken(r))
	return err == nil && ok
}

// isNavigation is true for a browser loading a page, false for fetch/XHR. Only
// navigations get the 302-to-entrance treatment: an API call that quietly
// turns into an HTML redirect would break the SPA instead of fixing it.
func isNavigation(r *http.Request) bool {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return false
	}
	return strings.Contains(strings.ToLower(r.Header.Get("Accept")), "text/html")
}

// issueGate sets the gate cookie for the current path and epoch.
func (o Options) issueGate(w http.ResponseWriter, r *http.Request) {
	ttl := o.Gate.TTL()
	http.SetCookie(w, &http.Cookie{
		Name:     gate.Cookie,
		Value:    o.Gate.Token(),
		Path:     "/",
		MaxAge:   int(ttl.Seconds()),
		Expires:  time.Now().Add(ttl),
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
		Secure:   isHTTPS(r),
	})
}

func clearGateCookie(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name:     gate.Cookie,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
		Secure:   isHTTPS(r),
	})
}
