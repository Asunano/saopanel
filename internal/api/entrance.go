package api

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"saopanel/internal/auth"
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
			next := r.URL.Path
			if next == "" || strings.HasPrefix(next, "//") {
				next = "/"
			}
			target := "/" + path + "?next=" + url.QueryEscape(next)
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
	if o.Limiter != nil && !o.Limiter.Probe(clientIP(r)) {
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

// ---- the entrance page ----------------------------------------------------

type entranceView struct {
	Setup    bool
	Error    string
	Username string
	Next     string
	Action   string
	CSRF     string
	Version  string
}

// The entrance page is assembled by hand instead of with html/template.
//
// html/template pulls in text/template and the unicode tables: 2.1MB on a
// binary with a 3MB growth budget. The page has one user-controlled value
// (the username echoed back after a failed attempt) and it goes through
// html.EscapeString, so the escaping guarantee is the same one html/template
// gives — without the parser, the context analyser and their tables.
const entranceHead = `<!doctype html>
<html lang="zh-CN">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<meta name="referrer" content="no-referrer">
<meta name="robots" content="noindex,nofollow">
<title>saopanel</title>
<style>
:root{color-scheme:light}
*{box-sizing:border-box}
body{margin:0;min-height:100vh;display:grid;place-items:center;background:#f4f5f7;
  font:15px/1.6 -apple-system,BlinkMacSystemFont,"Segoe UI","Noto Sans SC",sans-serif;color:#1f2329}
.card{width:min(92vw,360px);background:#fff;border:1px solid #e6e8eb;border-radius:14px;
  padding:30px 28px 26px;box-shadow:0 10px 30px rgba(16,24,40,.06)}
.brand{display:flex;align-items:center;gap:10px;margin-bottom:6px}
.mark{width:32px;height:32px;border-radius:9px;background:#2563eb;color:#fff;display:grid;
  place-items:center;font-weight:700}
.name{font-weight:650;font-size:17px;letter-spacing:.2px}
.sub{margin:0 0 20px;color:#6b7280;font-size:13px}
label{display:block;margin:0 0 14px}
label span{display:block;font-size:12.5px;color:#4b5563;margin-bottom:6px}
input{width:100%;padding:10px 12px;border:1px solid #d5d9df;border-radius:9px;font-size:14px;
  background:#fff;color:inherit}
input:focus{outline:2px solid #bfd3ff;border-color:#2563eb}
button{width:100%;margin-top:6px;padding:11px;border:0;border-radius:9px;background:#2563eb;
  color:#fff;font-size:14.5px;font-weight:600;cursor:pointer}
button:hover{background:#1d4ed8}
.err{margin:0 0 16px;padding:9px 12px;border-radius:9px;background:#fef2f2;color:#b42318;
  font-size:13px;border:1px solid #fecdca}
.hint{margin:18px 0 0;color:#8a9099;font-size:12px;text-align:center}
</style>
</head>
<body>
<main class="card">
  <div class="brand"><span class="mark">S</span><span class="name">saopanel</span></div>
`

// renderEntrance writes the page. Every interpolated value is escaped: the
// username is typed by whoever is at the door, and the rest come from config.
func (o Options) renderEntrance(w http.ResponseWriter, r *http.Request, status int, v entranceView) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Robots-Tag", "noindex, nofollow")
	w.WriteHeader(status)
	if r.Method == http.MethodHead {
		return
	}

	esc := html.EscapeString
	var b strings.Builder
	b.Grow(len(entranceHead) + 1024)
	b.WriteString(entranceHead)

	if v.Setup {
		b.WriteString(`<p class="sub">首次使用，设置管理员账号</p>`)
	} else {
		b.WriteString(`<p class="sub">登录到服务器管理面板</p>`)
	}
	if v.Error != "" {
		b.WriteString(`<p class="err">` + esc(v.Error) + `</p>`)
	}

	fmt.Fprintf(&b, `<form method="post" action="%s" autocomplete="on">`, esc(v.Action))
	fmt.Fprintf(&b, `<input type="hidden" name="csrf" value="%s">`, esc(v.CSRF))
	fmt.Fprintf(&b, `<input type="hidden" name="next" value="%s">`, esc(v.Next))
	fmt.Fprintf(&b, `<label><span>用户名</span><input name="username" value="%s" autocomplete="username" required`, esc(v.Username))
	if v.Setup {
		b.WriteString(` autofocus`)
	}
	b.WriteString(`></label>`)

	autocomplete := "current-password"
	if v.Setup {
		autocomplete = "new-password"
	}
	fmt.Fprintf(&b, `<label><span>密码</span><input name="password" type="password" autocomplete="%s" required`, autocomplete)
	if !v.Setup {
		b.WriteString(` autofocus`)
	}
	b.WriteString(`></label>`)

	if v.Setup {
		b.WriteString(`<label><span>确认密码</span><input name="confirm" type="password" autocomplete="new-password" required></label>`)
		b.WriteString(`<button type="submit">创建并进入面板</button>`)
	} else {
		b.WriteString(`<button type="submit">登录</button>`)
	}
	fmt.Fprintf(&b, `</form><p class="hint">saopanel %s · 登录后即在根路径</p></main></body></html>`, esc(v.Version))

	if _, err := io.WriteString(w, b.String()); err != nil {
		o.Logger.Debug("render entrance page", "err", err)
	}
}

// serveEntrance handles both methods on the entrance path. GET shows the login
// (or first-run) page, POST is its form target: the whole login happens here
// because the SPA is not reachable before the gate is open.
func (o Options) serveEntrance(w http.ResponseWriter, r *http.Request) {
	path := o.Gate.Path()
	next := safeNext(r.URL.Query().Get("next"))

	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		// Already logged in: this is the "gate expired, session alive" case.
		// Re-issue and go home instead of asking for the password again.
		if o.hasSession(r) {
			o.issueGate(w, r)
			http.Redirect(w, r, next, http.StatusFound)
			return
		}
		o.renderEntrance(w, r, http.StatusOK, entranceView{
			Setup:   o.setupRequired(r),
			Next:    next,
			Action:  "/" + path,
			CSRF:    csrfToken(path, o.Gate.Epoch()),
			Version: o.Version,
		})
		return
	}

	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "GET, HEAD, POST")
		o.renderEntrance(w, r, http.StatusMethodNotAllowed, entranceView{
			Setup: o.setupRequired(r), Next: next, Action: "/" + path,
			CSRF: csrfToken(path, o.Gate.Epoch()), Version: o.Version,
			Error: "不支持的请求方法",
		})
		return
	}

	// A cross-site form post cannot know the CSRF value (it is derived from the
	// entrance path), and the Origin check rejects it a second time. Both are
	// needed: CSRF also covers a leaked path, Origin also covers a leaked CSRF.
	if !sameOrigin(r) {
		o.Logger.Warn("entrance: cross-origin post rejected",
			"origin", r.Header.Get("Origin"), "host", r.Host)
		writeError(w, http.StatusForbidden, "forbidden", "cross-origin request rejected")
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	if err := r.ParseForm(); err != nil {
		o.renderEntrance(w, r, http.StatusBadRequest, entranceView{
			Setup: o.setupRequired(r), Next: next, Action: "/" + path,
			CSRF: csrfToken(path, o.Gate.Epoch()), Version: o.Version,
			Error: "表单无法解析",
		})
		return
	}
	if subtleCompare(r.PostFormValue("csrf"), csrfToken(path, o.Gate.Epoch())) != 1 {
		writeError(w, http.StatusForbidden, "forbidden", "invalid form token")
		return
	}
	if v := r.PostFormValue("next"); v != "" {
		next = safeNext(v)
	}

	ip := clientIP(r)
	if o.Limiter != nil && !o.Limiter.Allow(ip) {
		o.renderEntrance(w, r, http.StatusTooManyRequests, entranceView{
			Setup: o.setupRequired(r), Next: next, Action: "/" + path,
			CSRF: csrfToken(path, o.Gate.Epoch()), Version: o.Version,
			Error: "尝试过于频繁，请稍后再试",
		})
		return
	}

	username := strings.TrimSpace(r.PostFormValue("username"))
	password := r.PostFormValue("password")
	setup := o.setupRequired(r)
	view := entranceView{
		Setup: setup, Next: next, Action: "/" + path,
		CSRF: csrfToken(path, o.Gate.Epoch()), Version: o.Version, Username: username,
	}

	if o.Auth == nil {
		o.renderEntrance(w, r, http.StatusServiceUnavailable, view)
		return
	}

	var err error
	if setup {
		if password != r.PostFormValue("confirm") {
			view.Error = "两次输入的密码不一致"
			o.renderEntrance(w, r, http.StatusOK, view)
			return
		}
		if _, err = o.Auth.Setup(r.Context(), username, password); err != nil {
			view.Error = setupError(err)
			o.renderEntrance(w, r, http.StatusOK, view)
			return
		}
	}

	_, token, expires, err := o.Auth.Login(r.Context(), username, password, ip, r.UserAgent())
	if err != nil {
		if o.Limiter != nil {
			o.Limiter.Fail(ip)
		}
		view.Error = "用户名或密码不正确"
		if !errors.Is(err, auth.ErrInvalidCredentials) {
			o.Logger.Error("entrance login failed", "err", err)
			view.Error = "登录失败，请稍后重试"
		}
		o.renderEntrance(w, r, http.StatusUnauthorized, view)
		return
	}
	if o.Limiter != nil {
		o.Limiter.Succeed(ip)
	}
	setSessionCookie(w, r, token, expires)
	o.issueGate(w, r)
	http.Redirect(w, r, next, http.StatusFound)
}

func (o Options) setupRequired(r *http.Request) bool {
	if o.DevMode || o.Auth == nil {
		return false
	}
	has, err := o.Auth.HasUsers(r.Context())
	return err == nil && !has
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

// csrfToken is derivable only by someone who knows the entrance path, which is
// exactly the property the gate already relies on.
func csrfToken(path string, epoch int) string {
	mac := hmac.New(sha256.New, []byte(path))
	fmt.Fprintf(mac, "csrf|%d", epoch)
	return hex.EncodeToString(mac.Sum(nil))[:24]
}

func subtleCompare(a, b string) int {
	if len(a) != len(b) {
		return 0
	}
	var diff byte
	for i := 0; i < len(a); i++ {
		diff |= a[i] ^ b[i]
	}
	if diff == 0 {
		return 1
	}
	return 0
}

// safeNext only accepts a local absolute path. "//evil.example" is a protocol
// relative URL to another host, so it is rejected along with anything that
// does not start with a single slash.
func safeNext(v string) string {
	if v == "" || !strings.HasPrefix(v, "/") || strings.HasPrefix(v, "//") {
		return "/"
	}
	if u, err := url.Parse(v); err != nil || u.Host != "" || u.Scheme != "" {
		return "/"
	}
	return v
}

// sameOrigin is the second line of defence behind the CSRF token, not the
// first. An absent Origin (older browsers) or "null" (opaque origin: some
// privacy modes and automation contexts) cannot be judged, so the request is
// allowed to proceed to the CSRF check. A real cross-site post always carries
// its own origin and is rejected here.
func sameOrigin(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" || origin == "null" {
		return true
	}
	u, err := url.Parse(origin)
	if err != nil {
		return false
	}
	return strings.EqualFold(u.Host, r.Host)
}

func setupError(err error) string {
	switch {
	case errors.Is(err, auth.ErrUserExists):
		return "管理员已存在，请直接登录"
	case errors.Is(err, auth.ErrWeakPassword):
		return "密码至少 8 位"
	case errors.Is(err, auth.ErrInvalidUsername):
		return "用户名需 3–32 位，仅限字母、数字、. _ -"
	default:
		return "创建失败，请稍后重试"
	}
}

// ---- settings API ---------------------------------------------------------

type entranceResponse struct {
	Enabled    bool   `json:"enabled"`
	Path       string `json:"path"`
	PathEpoch  int    `json:"path_epoch"`
	GateTTLSec int    `json:"gate_ttl_sec"`
	GateTTL    string `json:"gate_ttl"`
}

func (o Options) entranceState() entranceResponse {
	ttl := o.Gate.TTL()
	return entranceResponse{
		Enabled:    o.Gate.Enabled(),
		Path:       o.Gate.Path(),
		PathEpoch:  o.Gate.Epoch(),
		GateTTLSec: int(ttl.Seconds()),
		GateTTL:    gate.FormatTTL(ttl),
	}
}

func (o Options) handleEntranceGet(w http.ResponseWriter, r *http.Request) {
	if o.Gate == nil {
		writeError(w, http.StatusServiceUnavailable, "internal", "entrance is not wired")
		return
	}
	writeJSON(w, http.StatusOK, o.entranceState())
}

// handleEntrancePut changes the switch and the lifetime. The path itself is not
// settable: it has exactly one way to change (reset), so there is one place
// that increments the epoch and invalidates every cookie.
func (o Options) handleEntrancePut(w http.ResponseWriter, r *http.Request) {
	if o.Gate == nil {
		writeError(w, http.StatusServiceUnavailable, "internal", "entrance is not wired")
		return
	}
	var in struct {
		Enabled *bool   `json:"enabled"`
		GateTTL *string `json:"gate_ttl"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_args", err.Error())
		return
	}
	if in.GateTTL != nil {
		d, err := gate.ParseTTL(*in.GateTTL)
		if err != nil {
			writeError(w, http.StatusUnprocessableEntity, "invalid_args", err.Error())
			return
		}
		if err := o.Gate.SetTTL(d); err != nil {
			o.Logger.Error("set gate ttl", "err", err)
			writeError(w, http.StatusInternalServerError, "internal", "cannot save gate_ttl")
			return
		}
	}
	if in.Enabled != nil {
		if err := o.Gate.SetEnabled(*in.Enabled); err != nil {
			writeError(w, http.StatusUnprocessableEntity, "invalid_args", err.Error())
			return
		}
	}
	writeJSON(w, http.StatusOK, o.entranceState())
}

func (o Options) handleEntranceReset(w http.ResponseWriter, r *http.Request) {
	if o.Gate == nil {
		writeError(w, http.StatusServiceUnavailable, "internal", "entrance is not wired")
		return
	}
	path, err := o.Gate.Reset()
	if err != nil {
		o.Logger.Error("reset entrance", "err", err)
		writeError(w, http.StatusInternalServerError, "internal", "cannot reset the entrance")
		return
	}
	// The admin who clicked reset keeps working: hand them a cookie for the new
	// epoch. Every other device's gate cookie is now invalid, which is the
	// point of the reset.
	o.issueGate(w, r)
	resp := o.entranceState()
	writeJSON(w, http.StatusOK, resp)
	o.Logger.Info("entrance reset", "path_len", len(path), "epoch", resp.PathEpoch)
}
