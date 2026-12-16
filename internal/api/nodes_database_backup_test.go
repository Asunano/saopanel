package api

// P4d-5c: the BFF byte routes of the database backup surface. The catalogue
// reads and the seven mutations are pinned in nodes_database_test.go and
// nodes_database_write_test.go; these cases pin the streaming download, the
// exact route the agent serves as a file body. The destructive restore is in
// nodes_database_backup_restore_test.go.

import (
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"
)

// databaseBackupDownloadResponse is the agent's archive answer: the file
// headers a browser needs, plus the two the panel must never forward.
func databaseBackupDownloadResponse(status int, body string, extra map[string]string) *http.Response {
	h := http.Header{
		"Content-Type":        {"application/gzip"},
		"Content-Disposition": {`attachment; filename="app-20260101.sql.gz"`},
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

// TestAgentDatabaseBackupDownload pins the wire contract: the agent path is
// rebuilt, only the range and validator cross inward, and a GET streams the
// archive body with the headers that name and resume it.
func TestAgentDatabaseBackupDownload(t *testing.T) {
	const body = "\x1f\x8b\x08\x00archive-bytes"
	resp := databaseBackupDownloadResponse(http.StatusOK, body, map[string]string{
		"Content-Length": strconv.Itoa(len(body)),
	})
	client := &streamBFF{resp: resp}
	h := newInventoryHandler(newProxyNodes(), client)

	rec := doProxy(t, h, http.MethodGet,
		"/api/nodes/n1/v1/database/backups/bk_1/download?inline=1",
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
	if client.req.Method != http.MethodGet ||
		client.req.Path != "/v1/database/backups/bk_1/download" {
		t.Fatalf("request = %s %s", client.req.Method, client.req.Path)
	}
	if client.req.RawQuery != "inline=1" {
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
		"Content-Type":        "application/gzip",
		"Content-Length":      strconv.Itoa(len(body)),
		"Content-Disposition": `attachment; filename="app-20260101.sql.gz"`,
		"Accept-Ranges":       "bytes",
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

// TestAgentDatabaseBackupDownloadHomeShape keeps /api/v1/... on the persisted
// home node, the same resolution every other database read uses.
func TestAgentDatabaseBackupDownloadHomeShape(t *testing.T) {
	client := &streamBFF{resp: databaseBackupDownloadResponse(http.StatusOK, "archive", nil)}
	h := newInventoryHandler(newProxyNodes(), client)

	rec := doProxy(t, h, http.MethodGet, "/api/v1/database/backups/bk_1/download", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if client.addr != "http://127.0.0.1:7443" ||
		client.req.Path != "/v1/database/backups/bk_1/download" {
		t.Fatalf("addr = %q path = %q", client.addr, client.req.Path)
	}
}

// TestAgentDatabaseBackupDownloadHead: a HEAD keeps the metadata and writes no
// byte of the body it will not send.
func TestAgentDatabaseBackupDownloadHead(t *testing.T) {
	resp := databaseBackupDownloadResponse(http.StatusOK, "archive", map[string]string{
		"Content-Length": "4096",
	})
	client := &streamBFF{resp: resp}
	h := newInventoryHandler(newProxyNodes(), client)

	rec := doProxy(t, h, http.MethodHead, "/api/v1/database/backups/bk_1/download", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if client.req.Method != http.MethodHead {
		t.Fatalf("agent method = %q, want HEAD", client.req.Method)
	}
	if rec.Body.Len() != 0 {
		t.Fatalf("HEAD wrote a body: %q", rec.Body.String())
	}
	if got := rec.Header().Get("Content-Length"); got != "4096" {
		t.Fatalf("Content-Length = %q", got)
	}
	if got := rec.Header().Get("Content-Disposition"); !strings.Contains(got, "app-20260101.sql.gz") {
		t.Fatalf("Content-Disposition = %q", got)
	}
}

// TestAgentDatabaseBackupDownloadUnknownNode: an explicit node the registry
// does not know is a 404 before the BFF is asked.
func TestAgentDatabaseBackupDownloadUnknownNode(t *testing.T) {
	client := &streamBFF{}
	h := newInventoryHandler(newProxyNodes(), client)

	rec := doProxy(t, h, http.MethodGet,
		"/api/nodes/missing/v1/database/backups/bk_1/download", nil)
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

// TestAgentDatabaseBackupDownloadAgentNotFound: the agent's own 404 (unknown
// backup) is the answer the browser needs, body and type included.
func TestAgentDatabaseBackupDownloadAgentNotFound(t *testing.T) {
	const body = `{"ok":false,"error":{"code":"database_backup_not_found","message":"no such backup"}}`
	resp := databaseBackupDownloadResponse(http.StatusNotFound, body, map[string]string{
		"Content-Type":   "application/json; charset=utf-8",
		"Content-Length": strconv.Itoa(len(body)),
	})
	client := &streamBFF{resp: resp}
	h := newInventoryHandler(newProxyNodes(), client)

	rec := doProxy(t, h, http.MethodGet, "/api/v1/database/backups/bk_1/download", nil)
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

// TestAgentDatabaseBackupDownloadNotReady: a ready-route 409 (the backup has no
// archive yet or the schema is busy) passes through unchanged.
func TestAgentDatabaseBackupDownloadNotReady(t *testing.T) {
	const body = `{"ok":false,"error":{"code":"database_backup_not_ready","message":"no archive yet"}}`
	resp := databaseBackupDownloadResponse(http.StatusConflict, body, map[string]string{
		"Content-Type":   "application/json; charset=utf-8",
		"Content-Length": strconv.Itoa(len(body)),
	})
	client := &streamBFF{resp: resp}
	h := newInventoryHandler(newProxyNodes(), client)

	rec := doProxy(t, h, http.MethodGet, "/api/v1/database/backups/bk_1/download", nil)
	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409: %s", rec.Code, rec.Body.String())
	}
	if rec.Body.String() != body {
		t.Fatalf("body = %q, want %q", rec.Body.String(), body)
	}
}

// TestAgentDatabaseBackupDownloadNoHomeNode: /api/v1/... cannot pick a node on
// its own, so the panel refuses before a dump is read from an unchosen machine.
func TestAgentDatabaseBackupDownloadNoHomeNode(t *testing.T) {
	nodes := proxyNodes{inventoryTestNodes: newInventoryNode()}
	client := &streamBFF{}
	h := newInventoryHandler(nodes, client)

	rec := doProxy(t, h, http.MethodGet, "/api/v1/database/backups/bk_1/download", nil)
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

// TestAgentDatabaseBackupDownloadAgentUnauthorized: the browser session is
// still valid; only the panel's node credential is not.
func TestAgentDatabaseBackupDownloadAgentUnauthorized(t *testing.T) {
	client := &streamBFF{resp: databaseBackupDownloadResponse(http.StatusUnauthorized, `{"ok":false}`, nil)}
	h := newInventoryHandler(newProxyNodes(), client)

	rec := doProxy(t, h, http.MethodGet, "/api/v1/database/backups/bk_1/download", nil)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503: %s", rec.Code, rec.Body.String())
	}
	if code := decodedErrorCode(t, rec); code != "agent_api_unavailable" {
		t.Fatalf("code = %q", code)
	}
}

// TestAgentDatabaseBackupDownloadRejectsWrites keeps the exact route from
// becoming a buffered database write or a second read of the same path.
func TestAgentDatabaseBackupDownloadRejectsWrites(t *testing.T) {
	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodDelete, http.MethodPatch} {
		client := &streamBFF{}
		h := newInventoryHandler(newProxyNodes(), client)
		rec := doProxy(t, h, method, "/api/nodes/n1/v1/database/backups/bk_1/download", nil)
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

// TestAgentDatabaseBackupActionSubpath keeps an action word a leaf: a deeper
// path under the download or the restore names no agent route, and a GET must
// not turn into a buffered read of it.
func TestAgentDatabaseBackupActionSubpath(t *testing.T) {
	cases := []struct{ method, path string }{
		{http.MethodGet, "/api/v1/database/backups/bk_1/download/extra"},
		{http.MethodHead, "/api/nodes/n1/v1/database/backups/bk_1/download/"},
		{http.MethodPost, "/api/v1/database/backups/bk_1/restore/extra"},
		{http.MethodGet, "/api/nodes/n1/v1/database/backups/bk_1/restore/extra"},
	}
	for _, tc := range cases {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			client := &streamBFF{}
			h := newInventoryHandler(newProxyNodes(), client)
			rec := doProxy(t, h, tc.method, tc.path, nil)
			if rec.Code != http.StatusMethodNotAllowed {
				t.Fatalf("status = %d, want 405: %s", rec.Code, rec.Body.String())
			}
			if code := decodedErrorCode(t, rec); code != "method_not_allowed" {
				t.Fatalf("code = %q", code)
			}
			if client.calls != 0 {
				t.Fatalf("bff calls = %d, want 0", client.calls)
			}
		})
	}
}
