package api

import "net/http"

// writePHPMyAdminTwoFactorRequired keeps the phpMyAdmin page usable as a page:
// a browser gets HTML with a link to the setup card, while XHR gets the same
// stable JSON code as the rest of the API.
func (o Options) writePHPMyAdminTwoFactorRequired(w http.ResponseWriter, r *http.Request) {
	if isNavigation(r) {
		writePHPMyAdminHTML(w, http.StatusForbidden, "需要两步验证",
			`<p>当前面板监听公网地址，必须先启用两步验证才能打开 phpMyAdmin。</p>
<p><a href="/settings#2fa">去启用两步验证</a> · <a href="/">返回面板</a></p>`)
		return
	}
	writeError(w, http.StatusForbidden, "two_factor_setup_required",
		"enable two-factor authentication before using phpMyAdmin")
}

// writePHPMyAdminTwoFactorUnavailable is fail-closed: if the TOTP state cannot
// be read, neither a browser nor an XHR may reach the database console.
func (o Options) writePHPMyAdminTwoFactorUnavailable(w http.ResponseWriter, r *http.Request) {
	if isNavigation(r) {
		writePHPMyAdminHTML(w, http.StatusServiceUnavailable, "无法确认两步验证状态",
			`<p>面板无法读取两步验证状态，phpMyAdmin 已暂时关闭。</p>
<p><a href="/">返回面板</a></p>`)
		return
	}
	writeError(w, http.StatusServiceUnavailable, "two_factor_unavailable",
		"cannot verify two-factor authentication state")
}
