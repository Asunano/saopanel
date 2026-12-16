package api

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"saopanel/internal/bff"
)

// TestAgentUploadProxiesBodyAndApproval pins the upload wire contract: the
// bytes travel as BodyBytes (the approval hash binds them), the idempotency key
// and preconditions cross, and the browser's own approval header does not.
func TestAgentUploadProxiesBodyAndApproval(t *testing.T) {
	client := &proxyBFF{resp: bff.Response{
		Status:      http.StatusOK,
		Body:        []byte(`{"ok":true,"data":{"path":"/srv/big.bin","bytes":5}}`),
		ETag:        `"file:new"`,
		ContentType: "application/json; charset=utf-8",
	}}
	h := newInventoryHandler(newProxyNodes(), client)

	rec := doAgentWrite(t, h, http.MethodPost,
		"/api/nodes/n1/v1/files/upload?path=%2Fsrv%2Fbig.bin", "hello",
		map[string]string{
			"Idempotency-Key":  "upload-key-1",
			"If-None-Match":    "*",
			"Content-Type":     "application/octet-stream",
			"X-Approval-Token": "browser-supplied",
			"Cookie":           "saopanel_session=secret",
			"Origin":           "https://panel.example",
		})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if client.calls != 1 || client.addr != "http://127.0.0.1:7443" {
		t.Fatalf("bff calls = %d addr = %q", client.calls, client.addr)
	}
	if client.req.Method != http.MethodPost || client.req.Path != agentFileUploadPath {
		t.Fatalf("request = %s %s", client.req.Method, client.req.Path)
	}
	if client.req.RawQuery != "path=%2Fsrv%2Fbig.bin" {
		t.Fatalf("raw query = %q", client.req.RawQuery)
	}
	if got := readProxyBody(t, client); got != "hello" {
		t.Fatalf("body = %q", got)
	}
	if client.req.Body != nil {
		t.Fatal("upload used Body; the approval hash binds BodyBytes")
	}
	for name, want := range map[string]string{
		"Idempotency-Key": "upload-key-1", "If-None-Match": "*",
		"Content-Type": "application/octet-stream",
	} {
		if got := client.req.Header.Get(name); got != want {
			t.Fatalf("%s = %q, want %q", name, got, want)
		}
	}
	checkWriteApproval(t, client, "files.upload")
	for _, name := range []string{"Cookie", "Origin", "Referer"} {
		if v := client.req.Header.Get(name); v != "" {
			t.Fatalf("%s forwarded to the agent: %q", name, v)
		}
	}
	if got := rec.Header().Get("ETag"); got != `"file:new"` {
		t.Fatalf("etag = %q", got)
	}
	if rec.Body.String() != `{"ok":true,"data":{"path":"/srv/big.bin","bytes":5}}` {
		t.Fatalf("body = %q", rec.Body.String())
	}
}

// TestAgentUploadHomeShape uses /api/v1/... so the persisted home node, not a
// path id, resolves the target. It is the shape the file page calls.
func TestAgentUploadHomeShape(t *testing.T) {
	client := &proxyBFF{resp: bff.Response{Status: http.StatusOK}}
	h := newInventoryHandler(newProxyNodes(), client)

	rec := doAgentWrite(t, h, http.MethodPost,
		"/api/v1/files/upload?path=%2Fsrv%2Fapp.bin", "bytes", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if client.req.Path != agentFileUploadPath || client.req.Method != http.MethodPost {
		t.Fatalf("request = %s %s", client.req.Method, client.req.Path)
	}
	checkWriteApproval(t, client, "files.upload")
}

// TestAgentUploadStatusPassthrough keeps the agent's precondition answers
// intact: a 409, a 428 and its current etag are the page's conflict signal.
func TestAgentUploadStatusPassthrough(t *testing.T) {
	cases := []struct {
		name   string
		status int
		body   string
		etag   string
	}{
		{"already exists", http.StatusConflict,
			`{"ok":false,"error":{"code":"already_exists"}}`, ""},
		{"precondition required", http.StatusPreconditionRequired,
			`{"ok":false,"error":{"code":"precondition_required"}}`, `"file:old"`},
		{"payload too large", http.StatusRequestEntityTooLarge,
			`{"ok":false,"error":{"code":"payload_too_large"}}`, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := &proxyBFF{resp: bff.Response{
				Status: tc.status, Body: []byte(tc.body), ETag: tc.etag,
				ContentType: "application/json; charset=utf-8",
			}}
			h := newInventoryHandler(newProxyNodes(), client)
			rec := doAgentWrite(t, h, http.MethodPost,
				"/api/v1/files/upload?path=%2Fsrv%2Fapp.bin", "x", nil)
			if rec.Code != tc.status || rec.Body.String() != tc.body {
				t.Fatalf("answer = %d %q, want %d %q", rec.Code, rec.Body, tc.status, tc.body)
			}
			if tc.etag != "" && rec.Header().Get("ETag") != tc.etag {
				t.Fatalf("etag = %q, want %q", rec.Header().Get("ETag"), tc.etag)
			}
		})
	}
}

// zeroReader streams the 64 MiB+1 oversize body without materialising it in
// the test; the handler's buffer is the only large allocation.
type zeroReader struct{}

func (zeroReader) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = 0
	}
	return len(p), nil
}

func TestAgentUploadBodyTooLarge(t *testing.T) {
	client := &proxyBFF{resp: bff.Response{Status: http.StatusOK}}
	h := newInventoryHandler(newProxyNodes(), client)

	req := httptest.NewRequest(http.MethodPost,
		"/api/v1/files/upload?path=%2Fsrv%2Fbig.bin",
		io.LimitReader(zeroReader{}, agentUploadBodyMax+1))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, want 413: %s", rec.Code, rec.Body.String())
	}
	if code := decodedErrorCode(t, rec); code != "payload_too_large" {
		t.Fatalf("code = %q", code)
	}
	if client.calls != 0 {
		t.Fatalf("bff calls = %d, want 0", client.calls)
	}
}

// TestAgentUploadAcceptsPastWriteBound proves the upload route did not inherit
// the 4 MiB small-write reader: a body the content endpoint would reject passes
// through unchanged.
func TestAgentUploadAcceptsPastWriteBound(t *testing.T) {
	client := &proxyBFF{resp: bff.Response{Status: http.StatusOK}}
	h := newInventoryHandler(newProxyNodes(), client)
	body := strings.Repeat("x", agentWriteBodyMax+1)

	rec := doAgentWrite(t, h, http.MethodPost,
		"/api/v1/files/upload?path=%2Fsrv%2Fbig.bin", body, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if len(client.req.BodyBytes) != len(body) {
		t.Fatalf("body bytes = %d, want %d", len(client.req.BodyBytes), len(body))
	}
}

func TestAgentUploadNoHomeNode(t *testing.T) {
	nodes := proxyNodes{inventoryTestNodes: newInventoryNode()}
	client := &proxyBFF{}
	h := newInventoryHandler(nodes, client)

	rec := doAgentWrite(t, h, http.MethodPost,
		"/api/v1/files/upload?path=%2Fsrv%2Fapp.bin", strings.Repeat("x", 4), nil)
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
