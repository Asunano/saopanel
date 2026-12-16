package api

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

// agentDownloadResponse is one agent download answer with the headers a real
// file server sends, plus the two the panel must never forward.
func agentDownloadResponse(status int, body string, extra map[string]string) *http.Response {
	h := http.Header{
		"Content-Type":        {"application/octet-stream"},
		"Content-Disposition": {`attachment; filename=report.csv`},
		"Accept-Ranges":       {"bytes"},
		"Last-Modified":       {"Wed, 21 Oct 2015 07:28:00 GMT"},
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

// TestAgentDownloadProxiesBodyAndHeaders pins the whole wire contract: the agent
// path and query are rebuilt instead of forwarded verbatim, only the range and
// validator cross inward, and only the nine download headers cross outward.
func TestAgentDownloadProxiesBodyAndHeaders(t *testing.T) {
	const body = "id,name\n1,web\n"
	client := &streamBFF{resp: agentDownloadResponse(http.StatusOK, body,
		map[string]string{"Content-Length": strconv.Itoa(len(body)), "ETag": `"file:abc"`})}
	h := newInventoryHandler(newProxyNodes(), client)

	rec := doProxy(t, h, http.MethodGet,
		"/api/nodes/n1/v1/files/download?path=%2Fdata%2Fwww%2Freport.csv",
		map[string]string{
			"Range":             "bytes=0-4",
			"If-Modified-Since": "Wed, 21 Oct 2015 07:28:00 GMT",
			"Cookie":            "saopanel_session=secret",
			"Origin":            "https://panel.example",
		})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if client.calls != 1 || client.addr != "http://127.0.0.1:7443" {
		t.Fatalf("bff calls = %d addr = %q", client.calls, client.addr)
	}
	if client.req.Method != http.MethodGet || client.req.Path != "/v1/files/download" {
		t.Fatalf("request = %s %s", client.req.Method, client.req.Path)
	}
	if client.req.RawQuery != "path=%2Fdata%2Fwww%2Freport.csv" {
		t.Fatalf("raw query = %q", client.req.RawQuery)
	}
	if got := client.req.Header.Get("Range"); got != "bytes=0-4" {
		t.Fatalf("range = %q", got)
	}
	if got := client.req.Header.Get("If-Modified-Since"); got != "Wed, 21 Oct 2015 07:28:00 GMT" {
		t.Fatalf("if-modified-since = %q", got)
	}
	for _, name := range []string{"Cookie", "Origin"} {
		if v := client.req.Header.Get(name); v != "" {
			t.Fatalf("%s forwarded to the agent: %q", name, v)
		}
	}
	for name, want := range map[string]string{
		"Content-Type":        "application/octet-stream",
		"Content-Length":      strconv.Itoa(len(body)),
		"Content-Disposition": `attachment; filename=report.csv`,
		"Accept-Ranges":       "bytes",
		"ETag":                `"file:abc"`,
		"Last-Modified":       "Wed, 21 Oct 2015 07:28:00 GMT",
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

// TestAgentDownloadKeepsNoStoreAndNosniff pins the two headers a backup bundle
// or an image tar must keep on the way to the browser: without them a proxy or
// the browser cache can leave container data on disk. The copy runs without the
// router, because the panel's own middleware already sets nosniff and would
// hide a whitelist that drops the agent's value.
func TestAgentDownloadKeepsNoStoreAndNosniff(t *testing.T) {
	o := Options{Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	resp := agentDownloadResponse(http.StatusOK, "tar-bytes", map[string]string{
		"Cache-Control":          "no-store",
		"X-Content-Type-Options": "nosniff",
	})
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/files/download?path=%2Fdata%2Freport.csv", nil)
	o.copyAgentDownload(rec, req, "n1", resp)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	for name, want := range map[string]string{
		"Cache-Control":          "no-store",
		"X-Content-Type-Options": "nosniff",
	} {
		if got := rec.Header().Get(name); got != want {
			t.Fatalf("%s = %q, want %q", name, got, want)
		}
	}
	if rec.Body.String() != "tar-bytes" {
		t.Fatalf("body = %q", rec.Body.String())
	}
}

// TestAgentDownloadRangePassesThrough keeps a resumed download honest: the 206,
// its Content-Range and its part length reach the browser unchanged.
func TestAgentDownloadRangePassesThrough(t *testing.T) {
	const body = "1,web"
	client := &streamBFF{resp: agentDownloadResponse(http.StatusPartialContent, body,
		map[string]string{"Content-Length": strconv.Itoa(len(body)), "Content-Range": "bytes 10-14/99"})}
	h := newInventoryHandler(newProxyNodes(), client)

	rec := doProxy(t, h, http.MethodGet, "/api/v1/files/download?path=%2Fdata%2Freport.csv",
		map[string]string{"Range": "bytes=10-14"})
	if rec.Code != http.StatusPartialContent {
		t.Fatalf("status = %d, want 206: %s", rec.Code, rec.Body.String())
	}
	for name, want := range map[string]string{
		"Content-Range":  "bytes 10-14/99",
		"Accept-Ranges":  "bytes",
		"Content-Length": strconv.Itoa(len(body)),
	} {
		if got := rec.Header().Get(name); got != want {
			t.Fatalf("%s = %q, want %q", name, got, want)
		}
	}
	if rec.Body.String() != body {
		t.Fatalf("body = %q, want %q", rec.Body.String(), body)
	}
}

// TestAgentDownloadHeadWritesNoBody: a HEAD still carries the length and the
// filename, but the panel must not copy a byte of the body it will not send.
func TestAgentDownloadHeadWritesNoBody(t *testing.T) {
	client := &streamBFF{resp: agentDownloadResponse(http.StatusOK, "id,name\n",
		map[string]string{"Content-Length": "8"})}
	h := newInventoryHandler(newProxyNodes(), client)

	rec := doProxy(t, h, http.MethodHead, "/api/v1/files/download?path=%2Fdata%2Freport.csv", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if client.req.Method != http.MethodHead {
		t.Fatalf("agent method = %q, want HEAD", client.req.Method)
	}
	if rec.Body.Len() != 0 {
		t.Fatalf("HEAD wrote a body: %q", rec.Body.String())
	}
	if got := rec.Header().Get("Content-Length"); got != "8" {
		t.Fatalf("Content-Length = %q", got)
	}
	if got := rec.Header().Get("Content-Disposition"); !strings.Contains(got, "report.csv") {
		t.Fatalf("Content-Disposition = %q", got)
	}
}

// TestAgentDownloadNotModified: a 304 has no body and no length, and the
// validators that made the client ask must survive.
func TestAgentDownloadNotModified(t *testing.T) {
	hdr := http.Header{}
	hdr.Set("Last-Modified", "Wed, 21 Oct 2015 07:28:00 GMT")
	hdr.Set("ETag", `"file:abc"`)
	// A stray length must not survive: a 304 has no body to measure.
	hdr.Set("Content-Length", "99")
	client := &streamBFF{resp: &http.Response{
		StatusCode: http.StatusNotModified,
		Header:     hdr,
		Body:       http.NoBody,
	}}
	h := newInventoryHandler(newProxyNodes(), client)

	rec := doProxy(t, h, http.MethodGet, "/api/v1/files/download?path=%2Fdata%2Freport.csv",
		map[string]string{"If-Modified-Since": "Wed, 21 Oct 2015 07:28:00 GMT"})
	if rec.Code != http.StatusNotModified {
		t.Fatalf("status = %d, want 304: %s", rec.Code, rec.Body.String())
	}
	if rec.Body.Len() != 0 {
		t.Fatalf("304 wrote a body: %q", rec.Body.String())
	}
	if got := rec.Header().Get("Last-Modified"); got != "Wed, 21 Oct 2015 07:28:00 GMT" {
		t.Fatalf("Last-Modified = %q", got)
	}
	if got := rec.Header().Get("ETag"); got != `"file:abc"` {
		t.Fatalf("ETag = %q", got)
	}
	if got := rec.Header().Get("Content-Length"); got != "" {
		t.Fatalf("304 kept Content-Length %q", got)
	}
}

// TestAgentDownloadPassesAgentErrorsThrough: the agent's own 4xx is the answer
// the browser needs (path_not_found), so its status, JSON body and type cross.
func TestAgentDownloadPassesAgentErrorsThrough(t *testing.T) {
	const body = `{"ok":false,"error":{"code":"path_not_found","message":"path does not exist"}}`
	client := &streamBFF{resp: agentDownloadResponse(http.StatusNotFound, body, map[string]string{
		"Content-Type":   "application/json; charset=utf-8",
		"Content-Length": strconv.Itoa(len(body)),
	})}
	h := newInventoryHandler(newProxyNodes(), client)

	rec := doProxy(t, h, http.MethodGet, "/api/v1/files/download?path=%2Fdata%2Fgone.csv", nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404: %s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Content-Type"); got != "application/json; charset=utf-8" {
		t.Fatalf("Content-Type = %q", got)
	}
	if rec.Body.String() != body {
		t.Fatalf("body = %q, want %q", rec.Body.String(), body)
	}
}

// TestAgentDownloadAgent401IsUnavailable: the browser session is still valid;
// only the panel's node credential is not.
func TestAgentDownloadAgent401IsUnavailable(t *testing.T) {
	client := &streamBFF{resp: agentDownloadResponse(http.StatusUnauthorized, `{"ok":false}`, nil)}
	h := newInventoryHandler(newProxyNodes(), client)

	rec := doProxy(t, h, http.MethodGet, "/api/v1/files/download?path=%2Fdata%2Freport.csv", nil)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503: %s", rec.Code, rec.Body.String())
	}
	if code := decodedErrorCode(t, rec); code != "agent_api_unavailable" {
		t.Fatalf("code = %q", code)
	}
}

// TestAgentDownloadNoHomeNode: /api/v1/... is ambiguous without a home node, so
// the panel refuses instead of downloading from a machine nobody chose.
func TestAgentDownloadNoHomeNode(t *testing.T) {
	nodes := proxyNodes{inventoryTestNodes: newInventoryNode()}
	client := &streamBFF{}
	h := newInventoryHandler(nodes, client)

	rec := doProxy(t, h, http.MethodGet, "/api/v1/files/download?path=%2Fdata%2Freport.csv", nil)
	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409: %s", rec.Code, rec.Body.String())
	}
	if code := decodedErrorCode(t, rec); code != "node_required" {
		t.Fatalf("code = %q", code)
	}
	if client.calls != 0 {
		t.Fatalf("bff calls = %d, want 0", client.calls)
	}
}

func TestAgentDownloadUnknownNode(t *testing.T) {
	client := &streamBFF{}
	h := newInventoryHandler(newProxyNodes(), client)

	rec := doProxy(t, h, http.MethodGet, "/api/nodes/missing/v1/files/download?path=%2Fdata%2Freport.csv", nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404: %s", rec.Code, rec.Body.String())
	}
	if code := decodedErrorCode(t, rec); code != "node_not_found" {
		t.Fatalf("code = %q", code)
	}
	if client.calls != 0 {
		t.Fatalf("bff calls = %d, want 0", client.calls)
	}
}

// TestAgentDownloadRejectsWriteMethods keeps the exact route from becoming a
// buffered read (or a write) now that it shadows /v1/files/*.
func TestAgentDownloadRejectsWriteMethods(t *testing.T) {
	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodDelete} {
		client := &streamBFF{}
		h := newInventoryHandler(newProxyNodes(), client)
		rec := doProxy(t, h, method, "/api/v1/files/download?path=%2Fdata%2Freport.csv", nil)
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
