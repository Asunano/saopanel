package api

// No-email password recovery on the entrance page. The page is reachable
// without a session by construction (it is the door), so this handler is the
// public reset surface that does not depend on the SPA. It carries the same
// HMAC form token and origin check as the login form, and shares the per-IP
// limiter: a wrong token is a failed attempt.
//
// Responses never distinguish an unknown username from a bad, expired or spent
// token. That is the only useful anti-enumeration rule here; the token itself
// is 256 random bits, so guessing is not a threat model.

import (
	"errors"
	"net/http"
	"strings"

	"saopanel/internal/auth"
)

const (
	forgotMissingMessage  = "请填写用户名、重置令牌和新密码"
	forgotInvalidMessage  = "用户名、令牌或密码不正确"
	forgotPolicyMessage   = "密码不符合要求：至少 10 位，且包含大小写、数字、符号中的至少三类，不能包含用户名"
	forgotMismatchMessage = "两次输入的密码不一致"
	forgotSuccessMessage  = "密码已重置，请使用新密码登录"
)

// entranceQueryView is the view for a GET (or a request whose form has not
// been parsed yet). Only the query can select the forgot mode there.
func (o Options) entranceQueryView(r *http.Request, next string) entranceView {
	v := o.entranceView(r, next)
	v.Forgot = !v.Setup && r.URL.Query().Get("forgot") == "1"
	return v
}

// entrancePostView may read PostFormValue, so it is only valid after
// ParseForm. It keeps the forgot form on screen after a validation failure.
func (o Options) entrancePostView(r *http.Request, next string) entranceView {
	v := o.entranceView(r, next)
	v.Forgot = !v.Setup &&
		(r.PostFormValue("mode") == "forgot" || r.URL.Query().Get("forgot") == "1")
	return v
}

func (o Options) entranceForgot(w http.ResponseWriter, r *http.Request, next, ip string) {
	v := o.entrancePostView(r, next)
	v.Username = strings.TrimSpace(r.PostFormValue("username"))
	token := strings.TrimSpace(r.PostFormValue("token"))
	password := r.PostFormValue("password")
	if password == "" {
		password = r.PostFormValue("new_password")
	}
	if v.Username == "" || token == "" || password == "" {
		v.Error = forgotMissingMessage
		o.renderEntrance(w, r, http.StatusUnprocessableEntity, v)
		return
	}
	if confirm := r.PostFormValue("confirm"); confirm != "" && password != confirm {
		v.Error = forgotMismatchMessage
		o.renderEntrance(w, r, http.StatusOK, v)
		return
	}
	pm, ok := o.Auth.(PasswordManager)
	if !ok {
		o.Logger.Error("entrance reset: password management is not wired")
		v.Error = "重置暂时不可用，请联系管理员"
		o.renderEntrance(w, r, http.StatusServiceUnavailable, v)
		return
	}
	if _, err := pm.ResetPasswordWithToken(r.Context(), v.Username, token, password); err != nil {
		switch {
		case errors.Is(err, auth.ErrResetTokenInvalid):
			if o.Limiter != nil {
				o.Limiter.Fail(ip)
			}
			v.Error = forgotInvalidMessage
			o.renderEntrance(w, r, http.StatusUnauthorized, v)
		case errors.Is(err, auth.ErrPasswordPolicy):
			v.Error = forgotPolicyMessage
			o.renderEntrance(w, r, http.StatusUnprocessableEntity, v)
		default:
			o.Logger.Error("entrance password reset failed", "err", err)
			v.Error = "重置失败，请稍后重试"
			o.renderEntrance(w, r, http.StatusInternalServerError, v)
		}
		return
	}
	if o.Limiter != nil {
		o.Limiter.Succeed(ip)
	}
	v.Forgot = false
	v.Error = ""
	v.Notice = forgotSuccessMessage
	o.renderEntrance(w, r, http.StatusOK, v)
}
