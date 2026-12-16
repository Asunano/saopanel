// The first frame's theme, decided before the app exists.
//
// index.html ships a light skeleton and light <meta> tags, and src/theme.ts only
// runs once the bundle has loaded — which is after the first paint. A dark
// session would therefore see one white frame on every load. This file closes
// that window: a plain blocking script in <head>, ahead of the skeleton, so the
// browser cannot paint until it has run.
//
// It is a file rather than an inline <script> because the panel's CSP is
// `script-src 'self'` (internal/api/middleware.go) and stays that way.
//
// <body> does not exist yet at this point, so the flag goes on <html>; the
// skeleton has a matching `html[arco-theme='dark']` branch, and src/theme.ts
// keeps the same attribute in step afterwards (Arco's own dark selector,
// `body[arco-theme='dark']`, is untouched by this file).
//
// Keep the key and the dark theme colour in sync with src/theme.ts — the test
// in scripts/boot-bootstrap.test.mjs reads both files and fails on a drift.
;(function () {
  try {
    if (window.localStorage.getItem('saopanel.theme') !== 'dark') return
    var root = document.documentElement
    root.setAttribute('arco-theme', 'dark')
    root.style.colorScheme = 'dark'
    var scheme = document.querySelector('meta[name="color-scheme"]')
    if (scheme) scheme.setAttribute('content', 'dark')
    var themeColor = document.querySelector('meta[name="theme-color"]')
    if (themeColor) themeColor.setAttribute('content', '#17171a')
  } catch (e) {
    // Storage can be unavailable (private mode, blocked cookies, a sandboxed
    // frame). The light skeleton is the documented fallback; nothing else in
    // the boot path depends on this file.
  }
})()
