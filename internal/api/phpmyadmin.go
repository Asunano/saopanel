package api

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"

	"github.com/go-chi/chi/v5"

	"saopanel/internal/auth"
	"saopanel/internal/gate"
)

const (
	// phpMyAdminPrefix is the only public path for the app. The trailing slash
	// matters: with it, every relative URL phpMyAdmin emits stays below the
	// prefix, and its cookies can be scoped to the same subtree.
	phpMyAdminPrefix = "/phpmyadmin"
	phpMyAdminBase   = phpMyAdminPrefix + "/"

	defaultPHPMyAdminURL = "http://127.0.0.1:8081"
)

func isPHPMyAdminPath(path string) bool {
	return path == phpMyAdminPrefix || strings.HasPrefix(path, phpMyAdminBase)
}

// mountPHPMyAdmin keeps the route table honest: phpMyAdmin is not an API and
// not part of the SPA. It sits behind its own page-auth wrapper so a browser
// whose session expired gets the login screen instead of a JSON 401.
func mountPHPMyAdmin(r chi.Router, o Options) {
	p := newPHPMyAdminProxy(o.PHPMyAdminURL, o.Logger, o.clientIP)
	r.Group(func(r chi.Router) {
		r.Use(o.phpMyAdminAuth)
		r.Handle(phpMyAdminPrefix, p)
		r.Handle(phpMyAdminBase+"*", p)
	})
}

// phpMyAdminAuth is requireAuth with one difference: a navigation goes back to
// the SPA login page with a return path, while a fetch still gets JSON. Any
// missing auth wiring fails closed; this proxy may not become an anonymous
// database console.
func (o Options) phpMyAdminAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if o.DevMode {
			next.ServeHTTP(w, r)
			return
		}
		if o.Auth == nil {
			writeError(w, http.StatusServiceUnavailable, "internal", "auth is not wired")
			return
		}
		u, ok, err := o.Auth.Session(r.Context(), sessionToken(r))
		if err != nil {
			writeError(w, http.StatusInternalServerError, "internal", "session lookup failed")
			return
		}
		if !ok {
			if isNavigation(r) {
				target := "/login?next=" + url.QueryEscape(r.URL.RequestURI())
				w.Header().Set("Cache-Control", "no-store")
				http.Redirect(w, r, target, http.StatusFound)
				return
			}
			writeError(w, http.StatusUnauthorized, "unauthenticated", "login required")
			return
		}
		if !auth.IsAdmin(u.Role) {
			if isNavigation(r) {
				writePHPMyAdminAdminRequired(w)
				return
			}
			writeError(w, http.StatusForbidden, "admin_required", "administrator role required")
			return
		}
		policyBlocked, err := o.twoFactorSetupBlocked(r.Context(), u.ID)
		if err != nil {
			o.Logger.Error("phpmyadmin: two-factor status check failed", "err", err)
			o.writePHPMyAdminTwoFactorUnavailable(w, r)
			return
		}
		if u.Restricted || policyBlocked {
			o.writePHPMyAdminTwoFactorRequired(w, r)
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), userKey{}, u)))
	})
}

func writePHPMyAdminAdminRequired(w http.ResponseWriter) {
	writePHPMyAdminHTML(w, http.StatusForbidden, "需要管理员权限",
		`<p>phpMyAdmin 只对管理员开放。</p>
<p><a href="/database">返回数据库页</a></p>`)
}

func writePHPMyAdminHTML(w http.ResponseWriter, status int, title, body string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Frame-Options", "SAMEORIGIN")
	w.Header().Set("Permissions-Policy", "geolocation=(), microphone=(), camera=()")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; frame-ancestors 'none'")
	w.WriteHeader(status)
	_, _ = fmt.Fprintf(w, `<!doctype html>
<html lang="zh-CN">
<head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><title>%s</title></head>
<body>
<h1>%s</h1>
%s
</body>
</html>`, title, title, body)
}

type phpMyAdminProxy struct {
	target   *url.URL
	proxy    *httputil.ReverseProxy
	logger   *slog.Logger
	clientIP func(*http.Request) string
	err      error
}

func newPHPMyAdminProxy(raw string, logger *slog.Logger, clientIP func(*http.Request) string) *phpMyAdminProxy {
	if logger == nil {
		logger = slog.Default()
	}
	if clientIP == nil {
		clientIP = func(r *http.Request) string {
			if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
				return host
			}
			return r.RemoteAddr
		}
	}
	p := &phpMyAdminProxy{logger: logger, clientIP: clientIP}
	target, err := parsePHPMyAdminTarget(raw)
	if err != nil {
		p.err = err
		logger.Error("phpmyadmin: invalid upstream", "err", err)
		return p
	}
	p.target = target
	p.proxy = &httputil.ReverseProxy{
		Rewrite:        p.rewrite,
		ModifyResponse: p.modifyResponse,
		ErrorHandler:   p.proxyError,
	}
	return p
}

// parsePHPMyAdminTarget accepts only a loopback origin. phpMyAdmin's nginx
// vhost is loopback by design; allowing an arbitrary URL here would turn a
// panel login into an SSRF pivot.
func parsePHPMyAdminTarget(raw string) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		raw = defaultPHPMyAdminURL
	}
	u, err := url.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("parse %q: %w", raw, err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, fmt.Errorf("unsupported scheme %q", u.Scheme)
	}
	if u.Host == "" || u.User != nil {
		return nil, fmt.Errorf("invalid host")
	}
	if (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
		return nil, fmt.Errorf("upstream must be an origin")
	}
	host := u.Hostname()
	ip := net.ParseIP(host)
	if host != "localhost" && (ip == nil || !ip.IsLoopback()) {
		return nil, fmt.Errorf("upstream host %q is not loopback", host)
	}
	return u, nil
}

func (p *phpMyAdminProxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if p.err != nil {
		http.Error(w, "phpMyAdmin 入口未配置：上游地址无效。", http.StatusServiceUnavailable)
		return
	}
	if r.URL.Path == phpMyAdminPrefix {
		http.Redirect(w, r, phpMyAdminBase+querySuffix(r.URL.RawQuery), http.StatusTemporaryRedirect)
		return
	}
	p.proxy.ServeHTTP(w, r)
}

func querySuffix(raw string) string {
	if raw == "" {
		return ""
	}
	return "?" + raw
}

func (p *phpMyAdminProxy) rewrite(pr *httputil.ProxyRequest) {
	pr.SetURL(p.target)
	path := strings.TrimPrefix(pr.In.URL.Path, phpMyAdminPrefix)
	if path == "" {
		path = "/"
	}
	pr.Out.URL.Path = path
	pr.Out.URL.RawPath = ""
	if pr.In.Host != "" {
		pr.Out.Host = pr.In.Host
	}

	proto := "http"
	if isHTTPS(pr.In) {
		proto = "https"
	}
	pr.Out.Header.Set("X-Forwarded-Host", pr.In.Host)
	pr.Out.Header.Set("X-Forwarded-Proto", proto)
	pr.Out.Header.Set("X-Forwarded-For", p.clientIP(pr.In))
	pr.Out.Header.Set("X-Forwarded-Prefix", phpMyAdminPrefix)
	stripPanelCookies(pr.Out)
}

// stripPanelCookies keeps the panel session and gate out of phpMyAdmin. They
// are not credentials for this app, and forwarding them would put the panel
// token in a PHP process that never needs it.
func stripPanelCookies(r *http.Request) {
	cookies := r.Cookies()
	if len(cookies) == 0 {
		return
	}
	r.Header.Del("Cookie")
	for _, c := range cookies {
		if c.Name == auth.SessionCookie || c.Name == gate.Cookie {
			continue
		}
		r.AddCookie(c)
	}
}

func (p *phpMyAdminProxy) modifyResponse(resp *http.Response) error {
	if resp == nil {
		return nil
	}
	resp.Header.Del("X-Powered-By")
	resp.Header.Set("X-Robots-Tag", "noindex, nofollow")
	if resp.Header.Get("X-Frame-Options") == "" {
		resp.Header.Set("X-Frame-Options", "SAMEORIGIN")
	}
	resp.Header.Set("Permissions-Policy", "geolocation=(), microphone=(), camera=()")
	if resp.Header.Get("X-Content-Type-Options") == "" {
		resp.Header.Set("X-Content-Type-Options", "nosniff")
	}
	if resp.Header.Get("Referrer-Policy") == "" {
		resp.Header.Set("Referrer-Policy", "same-origin")
	}

	locations := resp.Header.Values("Location")
	if len(locations) > 0 {
		resp.Header.Del("Location")
		for _, loc := range locations {
			resp.Header.Add("Location", p.rewriteLocation(loc, resp.Request))
		}
	}
	p.rewriteSetCookies(resp)
	return nil
}

// rewriteLocation handles nginx/phpMyAdmin redirects that point at the
// upstream root. The proxy path is invisible to the vhost, so without this a
// saved form or login redirect would jump to /index.php on the panel origin.
func (p *phpMyAdminProxy) rewriteLocation(loc string, req *http.Request) string {
	loc = strings.TrimSpace(loc)
	if loc == "" {
		return loc
	}
	u, err := url.Parse(loc)
	if err != nil {
		if strings.HasPrefix(loc, "/") && !strings.HasPrefix(loc, "//") {
			return phpMyAdminBase + strings.TrimPrefix(loc, "/")
		}
		return loc
	}
	if u.IsAbs() || u.Host != "" {
		if (req == nil || !sameHost(u.Host, req.Host)) && !sameHost(u.Host, p.target.Host) {
			return loc
		}
		if u.Path == phpMyAdminPrefix || strings.HasPrefix(u.Path, phpMyAdminBase) {
			return relativeURL(u)
		}
		return phpMyAdminBase + strings.TrimPrefix(u.EscapedPath(), "/") + urlSuffix(u)
	}
	if u.Path == phpMyAdminPrefix || strings.HasPrefix(u.Path, phpMyAdminBase) {
		return loc
	}
	if strings.HasPrefix(loc, "/") && !strings.HasPrefix(loc, "//") {
		return phpMyAdminBase + strings.TrimPrefix(loc, "/")
	}
	if strings.HasPrefix(u.Path, "/") {
		u.Path = phpMyAdminBase + strings.TrimPrefix(u.Path, "/")
		return u.String()
	}
	return loc
}

// sameHost ignores a port difference: nginx's absolute redirect from the 8081
// vhost names its own local port, but the browser can only follow the panel's
// origin.
func sameHost(a, b string) bool {
	return strings.EqualFold(hostOnly(a), hostOnly(b))
}

func hostOnly(hostport string) string {
	if host, _, err := net.SplitHostPort(hostport); err == nil {
		return host
	}
	return strings.Trim(hostport, "[]")
}

func relativeURL(u *url.URL) string {
	return u.EscapedPath() + urlSuffix(u)
}

func urlSuffix(u *url.URL) string {
	suffix := ""
	if u.RawQuery != "" {
		suffix += "?" + u.RawQuery
	}
	if u.Fragment != "" {
		suffix += "#" + u.EscapedFragment()
	}
	return suffix
}

// rewriteSetCookies scopes phpMyAdmin cookies to the proxy path. The vhost sees
// / as its root and would otherwise issue Path=/, which makes every panel
// request carry database-console cookies it has no use for. Panel cookies set
// by the upstream are dropped outright.
func (p *phpMyAdminProxy) rewriteSetCookies(resp *http.Response) {
	cookies := resp.Cookies()
	if len(cookies) == 0 {
		return
	}
	resp.Header.Del("Set-Cookie")
	for _, c := range cookies {
		if c.Name == auth.SessionCookie || c.Name == gate.Cookie {
			continue
		}
		c.Path = phpMyAdminBase
		resp.Header.Add("Set-Cookie", c.String())
	}
}

func (p *phpMyAdminProxy) proxyError(w http.ResponseWriter, r *http.Request, err error) {
	p.logger.Warn("phpmyadmin: upstream failed", "err", err, "path", r.URL.Path)
	w.Header().Set("Cache-Control", "no-store")
	http.Error(w, "phpMyAdmin 未运行或无法连接。请在应用商店确认 phpMyAdmin、nginx 与 PHP-FPM 已启动。",
		http.StatusBadGateway)
}
