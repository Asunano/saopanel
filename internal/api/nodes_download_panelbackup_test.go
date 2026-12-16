package api

// Panel-backup downloads share the streamed BFF route with /v1/files/download.
// These tests pin what that adds: the route lives under /v1/logs/, whose own
// catch-all buffers at 4 MiB, so the static route must win, the body must not be
// held to that bound, and the browser must still get its filename.

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"saopanel/internal/bff"
)

const panelBackupName = "panel-20260101T000000Z.db"

// panelBackupDownloadResponse is one agent answer for a panel self-backup: the
// headers ServeContent sends, the filename header the browser needs, and the two
// headers the panel must never forward.
func panelBackupDownloadResponse(status int, body string, extra map[string]string) *http.Response {
	h := http.Header{
		"Content-Type":        {"application/octet-stream"},
		"Content-Disposition": {`attachment; filename="` + panelBackupName + `"`},
		"Accept-Ranges":       {"bytes"},
		"Last-Modified":       {"Thu, 01 Jan 2026 00:00:00 GMT"},
		"Set-Cookie":          {"agent_session=secret"},
		"Location":            {"/elsewhere"},
	}
	for k, v := range extra {
		h.Set(k, v)
	}
	return &http.Response{
		StatusCode: status,
		Header:     h,
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

// TestAgentPanelBackupDownloadProxies covers both address shapes: the explicit
// node id resolves that node, /api/v1/... resolves the home node, and the agent
// path is the logs one rather than the file one.
func TestAgentPanelBackupDownloadProxies(t *testing.T) {
	const body = "SQLite format 3\x00"
	for _, tc := range []struct{ name, path string }{
		{"node id", "/api/nodes/n1/v1/logs/panel-backups/download?name=" + panelBackupName},
		{"home node", "/api/v1/logs/panel-backups/download?name=" + panelBackupName},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := &streamBFF{resp: panelBackupDownloadResponse(http.StatusOK, body,
				map[string]string{"Content-Length": strconv.Itoa(len(body)), "ETag": `"backup:abc"`})}
			h := newInventoryHandler(newProxyNodes(), client)

			rec := doProxy(t, h, http.MethodGet, tc.path, map[string]string{
				"Range":             "bytes=0-3",
				"If-Modified-Since": "Thu, 01 Jan 2026 00:00:00 GMT",
				"Cookie":            "saopanel_session=secret",
				"Origin":            "https://panel.example",
			})
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
			}
			assertPanelBackupRequest(t, client)
			assertPanelBackupDownload(t, rec, body)
		})
	}
}

// assertPanelBackupRequest pins what reached the agent: the logs download path,
// the node, the name query and only the two whitelisted browser headers.
func assertPanelBackupRequest(t *testing.T, client *streamBFF) {
	t.Helper()
	if client.calls != 1 || client.addr != "http://127.0.0.1:7443" {
		t.Fatalf("bff calls = %d addr = %q", client.calls, client.addr)
	}
	if client.req.Method != http.MethodGet || client.req.Path != "/v1/logs/panel-backups/download" {
		t.Fatalf("request = %s %s", client.req.Method, client.req.Path)
	}
	if client.req.NodeID != "n1" {
		t.Fatalf("node id = %q", client.req.NodeID)
	}
	if client.req.RawQuery != "name="+panelBackupName {
		t.Fatalf("raw query = %q", client.req.RawQuery)
	}
	if got := client.req.Header.Get("Range"); got != "bytes=0-3" {
		t.Fatalf("range = %q", got)
	}
	if got := client.req.Header.Get("If-Modified-Since"); got != "Thu, 01 Jan 2026 00:00:00 GMT" {
		t.Fatalf("if-modified-since = %q", got)
	}
	for _, name := range []string{"Cookie", "Origin"} {
		if v := client.req.Header.Get(name); v != "" {
			t.Fatalf("%s forwarded to the agent: %q", name, v)
		}
	}
}

// assertPanelBackupDownload pins the browser-visible half: the seven download
// headers cross, the agent's cookie and redirect do not, and the bytes arrive.
func assertPanelBackupDownload(t *testing.T, rec *httptest.ResponseRecorder, body string) {
	t.Helper()
	for name, want := range map[string]string{
		"Content-Type":        "application/octet-stream",
		"Content-Length":      strconv.Itoa(len(body)),
		"Content-Disposition": `attachment; filename="` + panelBackupName + `"`,
		"Accept-Ranges":       "bytes",
		"ETag":                `"backup:abc"`,
		"Last-Modified":       "Thu, 01 Jan 2026 00:00:00 GMT",
	} {
		if got := rec.Header().Get(name); got != want {
			t.Fatalf("%s = %q, want %q", name, got, want)
		}
	}
	for _, name := range []string{"Set-Cookie", "Location"} {
		if v := rec.Header().Get(name); v != "" {
			t.Fatalf("%s leaked from the agent: %q", name, v)
		}
	}
	if rec.Body.String() != body {
		t.Fatalf("body = %q, want %q", rec.Body.String(), body)
	}
}

// TestAgentPanelBackupDownloadBeatsLogsReadCatchAll: without a stream the
// dedicated route answers 503; the buffered /v1/logs/* read never runs, so a
// real backup cannot be truncated by the 4 MiB JSON bound.
func TestAgentPanelBackupDownloadBeatsLogsReadCatchAll(t *testing.T) {
	client := &proxyBFF{resp: bff.Response{Status: http.StatusOK, ContentType: "application/json"}}
	h := newInventoryHandler(newProxyNodes(), client)

	rec := doProxy(t, h, http.MethodGet,
		"/api/v1/logs/panel-backups/download?name="+panelBackupName, nil)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503: %s", rec.Code, rec.Body.String())
	}
	if code := decodedErrorCode(t, rec); code != "agent_api_unavailable" {
		t.Fatalf("code = %q", code)
	}
	if client.calls != 0 {
		t.Fatalf("buffered read calls = %d, want 0", client.calls)
	}
}

// TestAgentPanelBackupDownloadLargeBody: a body above the 4 MiB buffered bound
// crosses whole. Five MiB is the smallest size that would have failed under the
// logs read proxy.
func TestAgentPanelBackupDownloadLargeBody(t *testing.T) {
	body := strings.Repeat("x", 5<<20+3)
	client := &streamBFF{resp: panelBackupDownloadResponse(http.StatusOK, body,
		map[string]string{"Content-Length": strconv.Itoa(len(body))})}
	h := newInventoryHandler(newProxyNodes(), client)

	rec := doProxy(t, h, http.MethodGet,
		"/api/v1/logs/panel-backups/download?name="+panelBackupName, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if rec.Body.Len() != len(body) {
		t.Fatalf("body length = %d, want %d", rec.Body.Len(), len(body))
	}
	if got := rec.Header().Get("Content-Length"); got != strconv.Itoa(len(body)) {
		t.Fatalf("Content-Length = %q, want %d", got, len(body))
	}
	if got := rec.Header().Get("Content-Disposition"); !strings.Contains(got, panelBackupName) {
		t.Fatalf("Content-Disposition = %q", got)
	}
}

// TestAgentPanelBackupDownloadRange: a resumed download keeps its 206, its
// Content-Range and its part length.
func TestAgentPanelBackupDownloadRange(t *testing.T) {
	const part = "0123456789abcdef"
	client := &streamBFF{resp: panelBackupDownloadResponse(http.StatusPartialContent, part,
		map[string]string{
			"Content-Length": strconv.Itoa(len(part)),
			"Content-Range":  "bytes 1048576-1048591/5242880",
		})}
	h := newInventoryHandler(newProxyNodes(), client)

	rec := doProxy(t, h, http.MethodGet,
		"/api/v1/logs/panel-backups/download?name="+panelBackupName,
		map[string]string{"Range": "bytes=1048576-1048591"})
	if rec.Code != http.StatusPartialContent {
		t.Fatalf("status = %d, want 206: %s", rec.Code, rec.Body.String())
	}
	for name, want := range map[string]string{
		"Content-Range":  "bytes 1048576-1048591/5242880",
		"Accept-Ranges":  "bytes",
		"Content-Length": strconv.Itoa(len(part)),
	} {
		if got := rec.Header().Get(name); got != want {
			t.Fatalf("%s = %q, want %q", name, got, want)
		}
	}
	if rec.Body.String() != part {
		t.Fatalf("body = %q, want %q", rec.Body.String(), part)
	}
}

// TestAgentPanelBackupDownloadHead: HEAD carries the length and the filename
// but no bytes.
func TestAgentPanelBackupDownloadHead(t *testing.T) {
	client := &streamBFF{resp: panelBackupDownloadResponse(http.StatusOK, "SQLite format 3\x00",
		map[string]string{"Content-Length": "16"})}
	h := newInventoryHandler(newProxyNodes(), client)

	rec := doProxy(t, h, http.MethodHead,
		"/api/v1/logs/panel-backups/download?name="+panelBackupName, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if client.req.Method != http.MethodHead {
		t.Fatalf("agent method = %q, want HEAD", client.req.Method)
	}
	if rec.Body.Len() != 0 {
		t.Fatalf("HEAD wrote a body: %q", rec.Body.String())
	}
	if got := rec.Header().Get("Content-Length"); got != "16" {
		t.Fatalf("Content-Length = %q", got)
	}
	if got := rec.Header().Get("Content-Disposition"); !strings.Contains(got, panelBackupName) {
		t.Fatalf("Content-Disposition = %q", got)
	}
}

// TestAgentPanelBackupDownloadNotModified: 304 keeps the validators that made
// the browser ask, and drops the length a bodyless response cannot have.
func TestAgentPanelBackupDownloadNotModified(t *testing.T) {
	hdr := http.Header{}
	hdr.Set("Last-Modified", "Thu, 01 Jan 2026 00:00:00 GMT")
	hdr.Set("ETag", `"backup:abc"`)
	hdr.Set("Content-Length", "5242880")
	client := &streamBFF{resp: &http.Response{
		StatusCode: http.StatusNotModified,
		Header:     hdr,
		Body:       http.NoBody,
	}}
	h := newInventoryHandler(newProxyNodes(), client)

	rec := doProxy(t, h, http.MethodGet,
		"/api/v1/logs/panel-backups/download?name="+panelBackupName,
		map[string]string{"If-Modified-Since": "Thu, 01 Jan 2026 00:00:00 GMT"})
	if rec.Code != http.StatusNotModified {
		t.Fatalf("status = %d, want 304: %s", rec.Code, rec.Body.String())
	}
	if rec.Body.Len() != 0 {
		t.Fatalf("304 wrote a body: %q", rec.Body.String())
	}
	if got := rec.Header().Get("Last-Modified"); got != "Thu, 01 Jan 2026 00:00:00 GMT" {
		t.Fatalf("Last-Modified = %q", got)
	}
	if got := rec.Header().Get("ETag"); got != `"backup:abc"` {
		t.Fatalf("ETag = %q", got)
	}
	if got := rec.Header().Get("Content-Length"); got != "" {
		t.Fatalf("304 kept Content-Length %q", got)
	}
}

// TestAgentPanelBackupDownloadRejectsWriteMethods keeps the static route from
// turning a write under /v1/logs/ into a buffered read.
func TestAgentPanelBackupDownloadRejectsWriteMethods(t *testing.T) {
	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodDelete} {
		client := &streamBFF{}
		h := newInventoryHandler(newProxyNodes(), client)
		rec := doProxy(t, h, method,
			"/api/v1/logs/panel-backups/download?name="+panelBackupName, nil)
		if rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("%s: status = %d, want 405: %s", method, rec.Code, rec.Body.String())
		}
		if code := decodedErrorCode(t, rec); code != "method_not_allowed" {
			t.Fatalf("%s: code = %q", method, code)
		}
		if client.calls != 0 {
			t.Fatalf("%s: bff calls = %d, want 0", method, client.calls)
		}
	}
}

// TestAgentPanelBackupDownloadAgent401IsUnavailable: the node credential is
// stale, not the browser session.
func TestAgentPanelBackupDownloadAgent401IsUnavailable(t *testing.T) {
	client := &streamBFF{resp: panelBackupDownloadResponse(http.StatusUnauthorized, `{"ok":false}`, nil)}
	h := newInventoryHandler(newProxyNodes(), client)

	rec := doProxy(t, h, http.MethodGet,
		"/api/v1/logs/panel-backups/download?name="+panelBackupName, nil)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503: %s", rec.Code, rec.Body.String())
	}
	if code := decodedErrorCode(t, rec); code != "agent_api_unavailable" {
		t.Fatalf("code = %q", code)
	}
}
