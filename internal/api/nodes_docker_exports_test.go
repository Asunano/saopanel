package api

// P4a-8 BFF tests: POST /api/v1/images/save mints docker.image (write) and
// forwards the body byte for byte; GET /api/v1/images/exports/{name}/download
// streams the agent's tar without an approval. The 4 MiB bound, the admin gate
// and the home-node 409 all run before a BFF call, so a rejected save mints no
// token and a rejected download reads nothing.

import (
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"saopanel/internal/bff"
)

func TestP4aAgentDockerImageSave(t *testing.T) {
	const body = `{"reference":"nginx:1.25"}`
	for _, path := range []string{
		"/api/v1/images/save",
		"/api/nodes/n1/v1/images/save",
	} {
		t.Run(path, func(t *testing.T) {
			client := &proxyBFF{resp: bff.Response{
				Status:      http.StatusOK,
				Body:        []byte(`{"ok":true,"data":{"reference":"nginx:1.25","name":"nginx_1.25-20261204T070000Z.tar","bytes":4096}}`),
				ContentType: "application/json; charset=utf-8",
			}}
			h := newInventoryHandler(newProxyNodes(), client)
			rec := doAgentWriteAs(t, h, "alice", http.MethodPost, path, body)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
			}
			if client.req.Method != http.MethodPost || client.req.Path != agentDockerImageSavePath {
				t.Fatalf("request = %s %s", client.req.Method, client.req.Path)
			}
			if got := string(client.req.BodyBytes); got != body {
				t.Fatalf("body bytes = %q, want %q", got, body)
			}
			if client.req.Body != nil {
				t.Fatal("save used Body; the approval hash binds BodyBytes")
			}
			ap := client.req.Approval
			if ap == nil || ap.Tool != "docker.image" || ap.Risk != bff.ApprovalRiskWrite ||
				ap.NodeID != "n1" || ap.Actor != "alice" {
				t.Fatalf("approval = %+v", ap)
			}
			if got := client.req.Header.Get("X-Approval-Token"); got != "" {
				t.Fatalf("browser approval header forwarded: %q", got)
			}
		})
	}
}

func TestP4aAgentDockerImageSaveGates(t *testing.T) {
	const body = `{"reference":"nginx:1.25"}`

	// No home node: /api/v1 cannot pick a Docker daemon.
	client := &proxyBFF{}
	nodes := proxyNodes{inventoryTestNodes: newInventoryNode()}
	h := newInventoryHandler(nodes, client)
	rec := doAgentWriteAs(t, h, "alice", http.MethodPost, "/api/v1/images/save", body)
	if rec.Code != http.StatusConflict || decodedErrorCode(t, rec) != "node_required" {
		t.Fatalf("no home: status = %d code = %q", rec.Code, decodedErrorCode(t, rec))
	}
	if client.calls != 0 {
		t.Fatalf("bff calls = %d, want 0", client.calls)
	}

	// Admin only, like every Docker write.
	client = &proxyBFF{}
	o := Options{Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Nodes: newProxyNodes(), BFF: client}
	rec = doAgentWrite(t, http.HandlerFunc(o.handleAgentDockerImageSave),
		http.MethodPost, "/api/v1/images/save", body, nil)
	if rec.Code != http.StatusForbidden || decodedErrorCode(t, rec) != "admin_required" {
		t.Fatalf("non-admin: status = %d code = %q", rec.Code, decodedErrorCode(t, rec))
	}
	if client.calls != 0 {
		t.Fatalf("bff calls = %d, want 0", client.calls)
	}

	// The body reader stops one byte over 4 MiB before an approval is minted.
	client = &proxyBFF{}
	h = newInventoryHandler(newProxyNodes(), client)
	huge := `{"reference":"` + strings.Repeat("a", agentWriteBodyMax) + `"}`
	rec = doAgentWriteAs(t, h, "alice", http.MethodPost, "/api/v1/images/save", huge)
	if rec.Code != http.StatusRequestEntityTooLarge ||
		decodedErrorCode(t, rec) != "payload_too_large" {
		t.Fatalf("oversize: status = %d code = %q", rec.Code, decodedErrorCode(t, rec))
	}
	if client.calls != 0 {
		t.Fatalf("bff calls = %d, want 0", client.calls)
	}

	// A GET on the save route is a method error, not a buffered image read.
	rec = doProxy(t, h, http.MethodGet, "/api/v1/images/save", nil)
	if rec.Code != http.StatusMethodNotAllowed || decodedErrorCode(t, rec) != "method_not_allowed" {
		t.Fatalf("GET: status = %d code = %q", rec.Code, decodedErrorCode(t, rec))
	}
}

func TestP4aAgentDockerImageSaveAgentUnauthorized(t *testing.T) {
	client := &proxyBFF{resp: bff.Response{
		Status: http.StatusUnauthorized, Body: []byte(`{"ok":false}`),
		ContentType: "application/json",
	}}
	h := newInventoryHandler(newProxyNodes(), client)
	rec := doAgentWriteAs(t, h, "alice", http.MethodPost, "/api/v1/images/save",
		`{"reference":"nginx:1.25"}`)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503: %s", rec.Code, rec.Body.String())
	}
	if code := decodedErrorCode(t, rec); code != "agent_api_unavailable" {
		t.Fatalf("code = %q", code)
	}
}

// p4aDockerExportResponse is the agent's tar answer: the headers a browser needs,
// plus the two the panel must never forward.
func p4aDockerExportResponse(status int, body string, extra map[string]string) *http.Response {
	h := http.Header{
		"Content-Type":        {"application/x-tar"},
		"Content-Disposition": {`attachment; filename="nginx_1.25-20261204T070000Z.tar"`},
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

func TestP4aAgentDockerImageExportDownload(t *testing.T) {
	const name = "nginx_1.25-20261204T070000Z.tar"
	const body = "docker-save-tar-bytes"
	resp := p4aDockerExportResponse(http.StatusOK, body, map[string]string{
		"Content-Length": strconv.Itoa(len(body)),
	})
	client := &streamBFF{resp: resp}
	h := newInventoryHandler(newProxyNodes(), client)

	rec := doProxy(t, h, http.MethodGet,
		"/api/nodes/n1/v1/images/exports/"+name+"/download?inline=1",
		map[string]string{
			"Range":             "bytes=0-4",
			"If-Modified-Since": "Wed, 21 Oct 2015 07:28:00 GMT",
			"Cookie":            "saopanel_session=secret",
			"Origin":            "https://panel.example",
			"X-Approval-Token":  "browser-token",
		})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if client.calls != 1 || client.addr != "http://127.0.0.1:7443" {
		t.Fatalf("bff calls = %d addr = %q", client.calls, client.addr)
	}
	if client.req.Method != http.MethodGet ||
		client.req.Path != agentDockerExportsPath+"/"+name+"/download" {
		t.Fatalf("request = %s %s", client.req.Method, client.req.Path)
	}
	if client.req.RawQuery != "inline=1" {
		t.Fatalf("raw query = %q", client.req.RawQuery)
	}
	if client.req.Approval != nil {
		t.Fatalf("download carried approval %+v", client.req.Approval)
	}
	if got := client.req.Header.Get("Range"); got != "bytes=0-4" {
		t.Fatalf("range = %q", got)
	}
	if got := client.req.Header.Get("If-Modified-Since"); got != "Wed, 21 Oct 2015 07:28:00 GMT" {
		t.Fatalf("if-modified-since = %q", got)
	}
	for _, name := range []string{"Cookie", "Origin", "X-Approval-Token"} {
		if v := client.req.Header.Get(name); v != "" {
			t.Fatalf("%s forwarded to the agent: %q", name, v)
		}
	}
	wantP4aDockerExportHeaders(t, rec.Header(), len(body))
	if rec.Body.String() != body {
		t.Fatalf("body = %q, want %q", rec.Body.String(), body)
	}
}

// wantP4aDockerExportHeaders pins the headers a tar download keeps and proves the
// agent-only headers stayed behind.
func wantP4aDockerExportHeaders(t *testing.T, h http.Header, length int) {
	t.Helper()
	for name, want := range map[string]string{
		"Content-Type":        "application/x-tar",
		"Content-Length":      strconv.Itoa(length),
		"Content-Disposition": `attachment; filename="nginx_1.25-20261204T070000Z.tar"`,
		"Accept-Ranges":       "bytes",
	} {
		if got := h.Get(name); got != want {
			t.Fatalf("%s = %q, want %q", name, got, want)
		}
	}
	for _, name := range []string{"Set-Cookie", "Location"} {
		if v := h.Get(name); v != "" {
			t.Fatalf("%s leaked from the agent: %q", name, v)
		}
	}
}

// TestP4aAgentDockerImageExportDownloadHomeShape keeps /api/v1/... on the persisted
// home node, the same resolution every other Docker read uses.
func TestP4aAgentDockerImageExportDownloadHomeShape(t *testing.T) {
	const name = "nginx_1.25-20261204T070000Z.tar"
	client := &streamBFF{resp: p4aDockerExportResponse(http.StatusOK, "tar", nil)}
	h := newInventoryHandler(newProxyNodes(), client)

	rec := doProxy(t, h, http.MethodGet,
		"/api/v1/images/exports/"+name+"/download", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if client.addr != "http://127.0.0.1:7443" ||
		client.req.Path != agentDockerExportsPath+"/"+name+"/download" {
		t.Fatalf("addr = %q path = %q", client.addr, client.req.Path)
	}
	if client.req.Approval != nil {
		t.Fatalf("download carried approval %+v", client.req.Approval)
	}
}

func TestP4aAgentDockerImageExportDownloadHead(t *testing.T) {
	resp := p4aDockerExportResponse(http.StatusOK, "tar", map[string]string{
		"Content-Length": "4096",
	})
	client := &streamBFF{resp: resp}
	h := newInventoryHandler(newProxyNodes(), client)

	rec := doProxy(t, h, http.MethodHead,
		"/api/v1/images/exports/nginx_1.25-20261204T070000Z.tar/download", nil)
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
}

func TestP4aAgentDockerImageExportDownloadGates(t *testing.T) {
	const name = "nginx_1.25-20261204T070000Z.tar"

	// No home node: the panel refuses before reading from an unchosen machine.
	client := &streamBFF{}
	nodes := proxyNodes{inventoryTestNodes: newInventoryNode()}
	h := newInventoryHandler(nodes, client)
	rec := doProxy(t, h, http.MethodGet,
		"/api/v1/images/exports/"+name+"/download", nil)
	if rec.Code != http.StatusConflict || decodedErrorCode(t, rec) != "node_required" {
		t.Fatalf("no home: status = %d code = %q", rec.Code, decodedErrorCode(t, rec))
	}
	if client.calls != 0 {
		t.Fatalf("bff calls = %d, want 0", client.calls)
	}

	// The browser session is still valid; only the node credential is not.
	client = &streamBFF{resp: p4aDockerExportResponse(http.StatusUnauthorized, `{"ok":false}`, nil)}
	h = newInventoryHandler(newProxyNodes(), client)
	rec = doProxy(t, h, http.MethodGet,
		"/api/v1/images/exports/"+name+"/download", nil)
	if rec.Code != http.StatusServiceUnavailable ||
		decodedErrorCode(t, rec) != "agent_api_unavailable" {
		t.Fatalf("401 mapping: status = %d code = %q", rec.Code, decodedErrorCode(t, rec))
	}
}

func TestP4aAgentDockerImageExportDownloadFailuresPassThrough(t *testing.T) {
	cases := []struct {
		name   string
		status int
		body   string
	}{
		{"missing", http.StatusNotFound,
			`{"ok":false,"error":{"code":"docker_image_not_found","message":"导出文件不存在或已过期"}}`},
		{"unservable", http.StatusConflict,
			`{"ok":false,"error":{"code":"docker_image_invalid","message":"导出文件不是普通文件"}}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resp := p4aDockerExportResponse(tc.status, tc.body, map[string]string{
				"Content-Type":   "application/json; charset=utf-8",
				"Content-Length": strconv.Itoa(len(tc.body)),
			})
			client := &streamBFF{resp: resp}
			h := newInventoryHandler(newProxyNodes(), client)
			rec := doProxy(t, h, http.MethodGet,
				"/api/v1/images/exports/nginx_1.25-20261204T070000Z.tar/download", nil)
			if rec.Code != tc.status {
				t.Fatalf("status = %d, want %d: %s", rec.Code, tc.status, rec.Body.String())
			}
			if got := rec.Header().Get("Content-Type"); got != "application/json; charset=utf-8" {
				t.Fatalf("Content-Type = %q", got)
			}
			if rec.Body.String() != tc.body {
				t.Fatalf("body = %q, want %q", rec.Body.String(), tc.body)
			}
		})
	}
}

func TestP4aAgentDockerImageExportDownloadRejects(t *testing.T) {
	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodDelete, http.MethodPatch} {
		client := &streamBFF{}
		h := newInventoryHandler(newProxyNodes(), client)
		rec := doProxy(t, h, method,
			"/api/nodes/n1/v1/images/exports/nginx_1.25-20261204T070000Z.tar/download", nil)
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

// TestP4aAgentDockerImageExportNameShape refuses a name that is not one segment
// before the BFF is asked. The wildcard keeps the panel from forwarding a
// traversal or a deeper action to the agent.
func TestP4aAgentDockerImageExportNameShape(t *testing.T) {
	targets := []string{
		"/api/v1/images/exports/../download",
		"/api/v1/images/exports/%2e%2e/download",
		"/api/v1/images/exports/a%2Fb/download",
		"/api/v1/images/exports/a%5Cb/download",
		"/api/v1/images/exports//download",
		"/api/v1/images/exports/foo",
		"/api/v1/images/exports/foo/download/extra",
	}
	for _, target := range targets {
		t.Run(target, func(t *testing.T) {
			client := &streamBFF{}
			h := newInventoryHandler(newProxyNodes(), client)
			rec := doProxy(t, h, http.MethodGet, target, nil)
			if rec.Code != http.StatusMethodNotAllowed {
				t.Fatalf("status = %d, want 405: %s", rec.Code, rec.Body.String())
			}
			if client.calls != 0 {
				t.Fatalf("bff calls = %d, want 0", client.calls)
			}
		})
	}
}

// TestP4aAgentDockerImageExportNoStreamBFF: a panel whose BFF cannot stream must
// not fall back to the buffered read path for an image archive.
func TestP4aAgentDockerImageExportNoStreamBFF(t *testing.T) {
	client := &proxyBFF{}
	h := newInventoryHandler(newProxyNodes(), client)
	rec := doProxy(t, h, http.MethodGet,
		"/api/v1/images/exports/nginx_1.25-20261204T070000Z.tar/download", nil)
	if rec.Code != http.StatusServiceUnavailable ||
		decodedErrorCode(t, rec) != "agent_api_unavailable" {
		t.Fatalf("status = %d code = %q", rec.Code, decodedErrorCode(t, rec))
	}
	if client.calls != 0 {
		t.Fatalf("buffered BFF calls = %d, want 0", client.calls)
	}
}
