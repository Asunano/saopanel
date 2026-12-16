package api

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"saopanel/internal/auth"
)

// serveEntrance handles both methods on the entrance path. GET shows the login
// (or first-run) page, POST is its form target: the whole login happens here
// because the SPA is not reachable before the gate is open.
func (o Options) serveEntrance(w http.ResponseWriter, r *http.Request) {
	next := safeNext(r.URL.Query().Get("next"))
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		o.entranceGet(w, r, next)
	case http.MethodPost:
		o.entrancePost(w, r, next)
	default:
		w.Header().Set("Allow", "GET, HEAD, POST")
		v := o.entranceQueryView(r, next)
		v.Error = "不支持的请求方法"
		o.renderEntrance(w, r, http.StatusMethodNotAllowed, v)
	}
}

// entranceGet always shows the form. A session cookie is never enough to open
// the panel from here: doing so turns a stale (or merely still-valid) session
// into a silent auto-login, so a wrong password followed by "forgot" and a
// refresh would land inside the panel. Only entrancePost may issue the gate
// and session, after the password (and second factor, when enabled) succeeds.
//
// The GET deliberately leaves an existing sp_session alone. It cannot tell a
// stale cookie from the live session of an SPA tab that is still open, and
// clearing the shared cookie would log those tabs out (and give any page a
// logout-CSRF). The cookie is redundant for the entrance because this handler
// does not consult it; a stale one expires on its own, while a valid one keeps
// /api/auth/session working for the already-open panel.
func (o Options) entranceGet(w http.ResponseWriter, r *http.Request, next string) {
	o.renderEntrance(w, r, http.StatusOK, o.entranceQueryView(r, next))
}

// entrancePost checks the request before touching the password: origin, form
// limit, CSRF, then the shared login limiter. Each failure renders the page
// again (or a JSON error) and returns.
func (o Options) entrancePost(w http.ResponseWriter, r *http.Request, next string) {
	// A cross-site form post cannot know the CSRF value (it is derived from the
	// entrance path), and the Origin check rejects it a second time. Both are
	// needed: CSRF also covers a leaked path, Origin also covers a leaked CSRF.
	if !sameOrigin(r) {
		o.Logger.Warn("entrance: cross-origin post rejected",
			"origin", r.Header.Get("Origin"), "host", r.Host)
		writeError(w, http.StatusForbidden, "forbidden", "cross-origin request rejected")
		return
	}

	path := o.Gate.Path()
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	if err := r.ParseForm(); err != nil {
		v := o.entranceQueryView(r, next)
		v.Error = "表单无法解析"
		o.renderEntrance(w, r, http.StatusBadRequest, v)
		return
	}
	if subtleCompare(r.PostFormValue("csrf"), csrfToken(path, o.Gate.Epoch())) != 1 {
		writeError(w, http.StatusForbidden, "forbidden", "invalid form token")
		return
	}
	if v := r.PostFormValue("next"); v != "" {
		next = safeNext(v)
	}

	ip := o.clientIP(r)
	if o.Limiter != nil && !o.Limiter.Allow(ip) {
		o.auditRateLimited(r, ip)
		v := o.entrancePostView(r, next)
		v.Error = "尝试过于频繁，请稍后再试"
		o.renderEntrance(w, r, http.StatusTooManyRequests, v)
		return
	}
	if r.PostFormValue("mode") == "forgot" || r.URL.Query().Get("forgot") == "1" {
		o.entranceForgot(w, r, next, ip)
		return
	}
	if challenge := r.PostFormValue("challenge"); challenge != "" {
		o.entranceSecondFactor(w, r, next, ip, challenge)
		return
	}
	o.entranceLogin(w, r, next, ip)
}

// entranceLogin creates the account on first run, then authenticates. The two
// cookies are only handed out after a successful Login.
func (o Options) entranceLogin(w http.ResponseWriter, r *http.Request, next, ip string) {
	v := o.entranceView(r, next)
	v.Username = strings.TrimSpace(r.PostFormValue("username"))
	password := r.PostFormValue("password")
	if o.Auth == nil {
		o.renderEntrance(w, r, http.StatusServiceUnavailable, v)
		return
	}

	if v.Setup {
		if password != r.PostFormValue("confirm") {
			v.Error = "两次输入的密码不一致"
			o.renderEntrance(w, r, http.StatusOK, v)
			return
		}
		if _, err := o.Auth.Setup(r.Context(), v.Username, password); err != nil {
			v.Error = setupError(err)
			o.renderEntrance(w, r, http.StatusOK, v)
			return
		}
	}

	res, err := o.Auth.Login(r.Context(), auth.LoginInput{
		Username: v.Username, Password: password,
		IP: ip, UserAgent: r.UserAgent(),
		RestrictedIfNoSecondFactor: o.Require2FAOnPublic,
	})
	if err != nil {
		if o.Limiter != nil {
			o.Limiter.Fail(ip)
		}
		v.Error = "用户名或密码不正确"
		if !errors.Is(err, auth.ErrInvalidCredentials) {
			o.Logger.Error("entrance login failed", "err", err)
			v.Error = "登录失败，请稍后重试"
		}
		o.renderEntrance(w, r, http.StatusUnauthorized, v)
		return
	}
	if res.TwoFactorRequired {
		v.TwoFactor = true
		v.Challenge = res.Challenge
		o.renderEntrance(w, r, http.StatusOK, v)
		return
	}
	if o.Limiter != nil {
		o.Limiter.Succeed(ip)
	}
	setSessionCookie(w, r, res.Token, res.Expires)
	o.issueGate(w, r)
	http.Redirect(w, r, next, http.StatusFound)
}

// entranceSecondFactor is the second POST after the password was accepted. It
// uses the same limiter as the password stage and only issues cookies after a
// complete login.
func (o Options) entranceSecondFactor(w http.ResponseWriter, r *http.Request, next, ip, challenge string) {
	v := o.entranceView(r, next)
	v.TwoFactor = true
	v.Challenge = challenge
	code := strings.TrimSpace(r.PostFormValue("code"))
	res, err := o.Auth.LoginSecondFactor(r.Context(), challenge, code, ip, r.UserAgent())
	if err != nil {
		if o.Limiter != nil && errors.Is(err, auth.ErrInvalidCredentials) {
			o.Limiter.Fail(ip)
		}
		v.Error = "验证码或恢复码不正确"
		if !errors.Is(err, auth.ErrInvalidCredentials) {
			o.Logger.Error("entrance second factor failed", "err", err)
			v.Error = "登录失败，请稍后重试"
		}
		o.renderEntrance(w, r, http.StatusUnauthorized, v)
		return
	}
	if o.Limiter != nil {
		o.Limiter.Succeed(ip)
	}
	setSessionCookie(w, r, res.Token, res.Expires)
	o.issueGate(w, r)
	http.Redirect(w, r, next, http.StatusFound)
}

// entranceView fills the fields every render needs. Callers only set Error or
// Username on top; the CSRF token is bound to the current path and epoch.
func (o Options) entranceView(r *http.Request, next string) entranceView {
	path := o.Gate.Path()
	return entranceView{
		Setup:   o.setupRequired(r),
		Next:    next,
		Action:  "/" + path,
		CSRF:    csrfToken(path, o.Gate.Epoch()),
		Version: o.Version,
	}
}

func (o Options) setupRequired(r *http.Request) bool {
	if o.DevMode || o.Auth == nil {
		return false
	}
	has, err := o.Auth.HasUsers(r.Context())
	return err == nil && !has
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
