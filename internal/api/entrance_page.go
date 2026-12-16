package api

import (
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"strings"
)

// entranceView is everything the page shows. The zero value is a plain login
// form; Setup switches it to the first-run account creation.
type entranceView struct {
	Setup     bool
	TwoFactor bool
	Forgot    bool
	Error     string
	Notice    string
	Username  string
	Challenge string
	Next      string
	Action    string
	CSRF      string
	Version   string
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
.ok{margin:0 0 16px;padding:9px 12px;border-radius:9px;background:#ecfdf3;color:#067647;
  font-size:13px;border:1px solid #abefc6}
.hint{margin:18px 0 0;color:#8a9099;font-size:12px;text-align:center}
.hint a{color:#2563eb;text-decoration:none}
.hint a:hover{text-decoration:underline}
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

	var b strings.Builder
	b.Grow(len(entranceHead) + 1024)
	b.WriteString(entranceHead)
	writeEntranceIntro(&b, v)
	switch {
	case v.TwoFactor:
		writeTwoFactorForm(&b, v)
	case v.Forgot:
		writeForgotForm(&b, v)
	default:
		writePasswordForm(&b, v)
	}
	writeEntranceTail(&b, v)

	if _, err := io.WriteString(w, b.String()); err != nil {
		o.Logger.Debug("render entrance page", "err", err)
	}
}

func writeEntranceIntro(b *strings.Builder, v entranceView) {
	esc := html.EscapeString
	if v.Setup {
		b.WriteString(`<p class="sub">首次使用，设置管理员账号</p>`)
	} else if v.TwoFactor {
		b.WriteString(`<p class="sub">两步验证：输入验证器里的 6 位码或恢复码</p>`)
	} else if v.Forgot {
		b.WriteString(`<p class="sub">输入管理员提供的重置令牌</p>`)
	} else {
		b.WriteString(`<p class="sub">登录到服务器管理面板</p>`)
	}
	if v.Notice != "" {
		b.WriteString(`<p class="ok">` + esc(v.Notice) + `</p>`)
	}
	if v.Error != "" {
		b.WriteString(`<p class="err">` + esc(v.Error) + `</p>`)
	}
}

func writeTwoFactorForm(b *strings.Builder, v entranceView) {
	esc := html.EscapeString
	fmt.Fprintf(b, `<form method="post" action="%s" autocomplete="on">`, esc(v.Action))
	fmt.Fprintf(b, `<input type="hidden" name="csrf" value="%s">`, esc(v.CSRF))
	fmt.Fprintf(b, `<input type="hidden" name="next" value="%s">`, esc(v.Next))
	fmt.Fprintf(b, `<input type="hidden" name="challenge" value="%s">`, esc(v.Challenge))
	b.WriteString(`<label><span>验证码 / 恢复码</span><input name="code" inputmode="text" ` +
		`autocomplete="one-time-code" autofocus required></label>`)
	b.WriteString(`<button type="submit">验证并登录</button>`)
}

func writePasswordForm(b *strings.Builder, v entranceView) {
	esc := html.EscapeString
	fmt.Fprintf(b, `<form method="post" action="%s" autocomplete="on">`, esc(v.Action))
	fmt.Fprintf(b, `<input type="hidden" name="csrf" value="%s">`, esc(v.CSRF))
	fmt.Fprintf(b, `<input type="hidden" name="next" value="%s">`, esc(v.Next))
	fmt.Fprintf(b, `<label><span>用户名</span><input name="username" value="%s" autocomplete="username" required`, esc(v.Username))
	if v.Setup {
		b.WriteString(` autofocus`)
	}
	b.WriteString(`></label>`)

	autocomplete := "current-password"
	if v.Setup {
		autocomplete = "new-password"
	}
	fmt.Fprintf(b, `<label><span>密码</span><input name="password" type="password" autocomplete="%s" required`, autocomplete)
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
}

// writeForgotForm is the no-email recovery form. It is shown without a
// session: username + the one-time token an administrator handed out + the new
// password. The token is not echoed back after a failed attempt.
func writeForgotForm(b *strings.Builder, v entranceView) {
	esc := html.EscapeString
	fmt.Fprintf(b, `<form method="post" action="%s" autocomplete="on">`, esc(v.Action))
	fmt.Fprintf(b, `<input type="hidden" name="csrf" value="%s">`, esc(v.CSRF))
	fmt.Fprintf(b, `<input type="hidden" name="next" value="%s">`, esc(v.Next))
	b.WriteString(`<input type="hidden" name="mode" value="forgot">`)
	fmt.Fprintf(b, `<label><span>用户名</span><input name="username" value="%s" autocomplete="username" required autofocus></label>`, esc(v.Username))
	b.WriteString(`<label><span>重置令牌</span><input name="token" autocomplete="one-time-code" required></label>`)
	b.WriteString(`<label><span>新密码</span><input name="password" type="password" autocomplete="new-password" required></label>`)
	b.WriteString(`<label><span>确认新密码</span><input name="confirm" type="password" autocomplete="new-password" required></label>`)
	b.WriteString(`<button type="submit">重置密码</button>`)
}

func writeEntranceTail(b *strings.Builder, v entranceView) {
	esc := html.EscapeString
	if v.Setup {
		fmt.Fprintf(b, `</form><p class="hint">saopanel %s</p></main></body></html>`, esc(v.Version))
		return
	}
	if v.TwoFactor {
		b.WriteString(`</form><p class="hint"><a href="` + esc(v.Action) + `">返回重新登录</a> · saopanel ` +
			esc(v.Version) + `</p></main></body></html>`)
		return
	}
	if v.Forgot {
		fmt.Fprintf(b, `</form><p class="hint"><a href="%s">返回登录</a> · saopanel %s</p></main></body></html>`,
			esc(forgotBackLink(v)), esc(v.Version))
		return
	}
	fmt.Fprintf(b, `</form><p class="hint"><a href="%s">忘记密码？</a> · saopanel %s · 登录后即在根路径</p></main></body></html>`,
		esc(forgotLink(v)), esc(v.Version))
}

// forgotLink and forgotBackLink keep next= alive across the two modes. The
// values are escaped by the caller; the action is a root-relative entrance
// path, never a user-supplied URL.
func forgotLink(v entranceView) string {
	if v.Next == "" || v.Next == "/" {
		return v.Action + "?forgot=1"
	}
	return v.Action + "?forgot=1&next=" + url.QueryEscape(v.Next)
}

func forgotBackLink(v entranceView) string {
	if v.Next == "" || v.Next == "/" {
		return v.Action
	}
	return v.Action + "?next=" + url.QueryEscape(v.Next)
}
