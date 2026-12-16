package api

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"saopanel/internal/bff"
	"saopanel/internal/core/panelkey"
	"saopanel/pkg/approvaltoken"
)

// doAgentWrite sends one mutation through the panel handler. It exists next to
// doProxy because a write test has to carry a body.
func doAgentWrite(t *testing.T, h http.Handler, method, path, body string, hdr map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// readProxyBody reads the body the handler put on the BFF request. Writes carry
// BodyBytes because the approval hash binds exactly those bytes.
func readProxyBody(t *testing.T, client *proxyBFF) string {
	t.Helper()
	return string(client.req.BodyBytes)
}

func TestAgentWritePutContent(t *testing.T) {
	client := &proxyBFF{resp: bff.Response{
		Status:      http.StatusOK,
		Body:        []byte(`{"ok":true,"data":{"path":"/srv/app.txt","bytes":5}}`),
		ETag:        `"file:new"`,
		ContentType: "application/json; charset=utf-8",
	}}
	h := newInventoryHandler(newProxyNodes(), client)

	rec := doAgentWrite(t, h, http.MethodPut,
		"/api/nodes/n1/v1/files/content?path=%2Fsrv%2Fapp.txt", "hello",
		map[string]string{
			"If-Match":     `"file:old"`,
			"Content-Type": "text/plain; charset=utf-8",
			"Cookie":       "saopanel_session=secret",
			"Origin":       "https://panel.example",
		})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if client.calls != 1 || client.addr != "http://127.0.0.1:7443" {
		t.Fatalf("bff calls = %d addr = %q", client.calls, client.addr)
	}
	if client.req.Method != http.MethodPut || client.req.Path != "/v1/files/content" {
		t.Fatalf("request = %s %s", client.req.Method, client.req.Path)
	}
	if client.req.RawQuery != "path=%2Fsrv%2Fapp.txt" {
		t.Fatalf("raw query = %q", client.req.RawQuery)
	}
	if got := readProxyBody(t, client); got != "hello" {
		t.Fatalf("body = %q", got)
	}
	for name, want := range map[string]string{
		"If-Match": `"file:old"`, "Content-Type": "text/plain; charset=utf-8",
	} {
		if got := client.req.Header.Get(name); got != want {
			t.Fatalf("%s = %q, want %q", name, got, want)
		}
	}
	// The browser's approval header is never forwarded; the BFF mints its own.
	checkWriteApproval(t, client, "files.write")
	for _, name := range []string{"Cookie", "Origin", "Referer"} {
		if v := client.req.Header.Get(name); v != "" {
			t.Fatalf("%s forwarded to the agent: %q", name, v)
		}
	}
	if got := rec.Header().Get("ETag"); got != `"file:new"` {
		t.Fatalf("etag = %q", got)
	}
	if got := rec.Header().Get("Content-Type"); got != "application/json; charset=utf-8" {
		t.Fatalf("content-type = %q", got)
	}
	if rec.Body.String() != `{"ok":true,"data":{"path":"/srv/app.txt","bytes":5}}` {
		t.Fatalf("body = %q", rec.Body.String())
	}
}

func TestAgentWriteStatusPassthrough(t *testing.T) {
	cases := []struct {
		name   string
		method string
		path   string
		status int
		body   string
		etag   string
	}{
		{
			name: "created directory", method: http.MethodPost, path: "/api/v1/files/directories",
			status: http.StatusCreated, body: `{"ok":true,"data":{"path":"/srv/new"}}`,
		},
		{
			name: "conflict", method: http.MethodPut, path: "/api/nodes/n1/v1/files/content?path=%2Fsrv%2Fapp.txt",
			status: http.StatusConflict, body: `{"ok":false,"error":{"code":"already_exists"}}`,
		},
		{
			name: "precondition required", method: http.MethodPut, path: "/api/nodes/n1/v1/files/content?path=%2Fsrv%2Fapp.txt",
			status: http.StatusPreconditionRequired, body: `{"ok":false,"error":{"code":"precondition_required"}}`,
			etag: `"file:old"`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := &proxyBFF{resp: bff.Response{
				Status: tc.status, Body: []byte(tc.body), ETag: tc.etag,
				ContentType: "application/json; charset=utf-8",
			}}
			h := newInventoryHandler(newProxyNodes(), client)
			rec := doAgentWrite(t, h, tc.method, tc.path, "{}", nil)
			if rec.Code != tc.status {
				t.Fatalf("status = %d, want %d: %s", rec.Code, tc.status, rec.Body.String())
			}
			if rec.Body.String() != tc.body {
				t.Fatalf("body = %q, want %q", rec.Body.String(), tc.body)
			}
			if got := rec.Header().Get("ETag"); got != tc.etag {
				t.Fatalf("etag = %q, want %q", got, tc.etag)
			}
		})
	}
}

func TestAgentWriteDeleteFile(t *testing.T) {
	client := &proxyBFF{resp: bff.Response{Status: http.StatusNoContent}}
	h := newInventoryHandler(newProxyNodes(), client)

	rec := doAgentWrite(t, h, http.MethodDelete,
		"/api/nodes/n1/v1/files?path=%2Fsrv%2Fapp.txt", "", nil)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204: %s", rec.Code, rec.Body.String())
	}
	if client.req.Method != http.MethodDelete || client.req.Path != "/v1/files" {
		t.Fatalf("request = %s %s", client.req.Method, client.req.Path)
	}
	if client.req.RawQuery != "path=%2Fsrv%2Fapp.txt" {
		t.Fatalf("raw query = %q", client.req.RawQuery)
	}
}

func TestAgentWriteBodyLimit(t *testing.T) {
	t.Run("exactly 4 MiB passes", func(t *testing.T) {
		client := &proxyBFF{resp: bff.Response{Status: http.StatusOK}}
		h := newInventoryHandler(newProxyNodes(), client)
		body := strings.Repeat("x", 4<<20)
		rec := doAgentWrite(t, h, http.MethodPut, "/api/v1/files/content?path=%2Fsrv%2Fbig", body, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
		}
		if got := len(readProxyBody(t, client)); got != len(body) {
			t.Fatalf("forwarded %d bytes, want %d", got, len(body))
		}
	})

	t.Run("one byte over is rejected", func(t *testing.T) {
		client := &proxyBFF{}
		h := newInventoryHandler(newProxyNodes(), client)
		rec := doAgentWrite(t, h, http.MethodPut, "/api/v1/files/content?path=%2Fsrv%2Fbig",
			strings.Repeat("x", 4<<20+1), nil)
		if rec.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("status = %d, want 413: %s", rec.Code, rec.Body.String())
		}
		if code := decodedErrorCode(t, rec); code != "payload_too_large" {
			t.Fatalf("code = %q", code)
		}
		if client.calls != 0 {
			t.Fatalf("bff calls = %d, want 0", client.calls)
		}
	})
}

func TestAgentWriteRejectsOtherPathsAndMethods(t *testing.T) {
	for _, tc := range [][2]string{
		{http.MethodPost, "/api/v1/logs/sources"},
		{http.MethodPost, "/api/v1/files/roots"},
		{http.MethodPut, "/api/v1/files/directories"},
		{http.MethodPatch, "/api/v1/files/content"},
		{http.MethodPost, "/api/v1/files"},
		{http.MethodDelete, "/api/nodes/n1/v1/files/content"},
		{http.MethodPost, "/api/nodes/n1/v1/files/trash"},
	} {
		t.Run(tc[0]+" "+tc[1], func(t *testing.T) {
			client := &proxyBFF{}
			h := newInventoryHandler(newProxyNodes(), client)
			rec := doAgentWrite(t, h, tc[0], tc[1], "{}", nil)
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

func TestAgentWriteNoHomeNode(t *testing.T) {
	nodes := proxyNodes{inventoryTestNodes: newInventoryNode()}
	client := &proxyBFF{}
	h := newInventoryHandler(nodes, client)

	rec := doAgentWrite(t, h, http.MethodPost, "/api/v1/files/directories", `{"path":"/srv/new"}`, nil)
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

func TestAgentWriteUnknownNode(t *testing.T) {
	for _, path := range []string{
		"/api/nodes/missing/v1/files/content",
		"/api/nodes/n*1/v1/files/content",
	} {
		client := &proxyBFF{}
		h := newInventoryHandler(newProxyNodes(), client)
		rec := doAgentWrite(t, h, http.MethodPut, path, "hello", nil)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("%s status = %d, want 404: %s", path, rec.Code, rec.Body.String())
		}
		if code := decodedErrorCode(t, rec); code != "node_not_found" {
			t.Fatalf("%s code = %q", path, code)
		}
		if client.calls != 0 {
			t.Fatalf("%s bff calls = %d, want 0", path, client.calls)
		}
	}
}

func TestAgentWriteFailureMapping(t *testing.T) {
	client := &proxyBFF{err: bff.ErrAgentAPIUnavailable}
	h := newInventoryHandler(newProxyNodes(), client)

	rec := doAgentWrite(t, h, http.MethodPost, "/api/nodes/n1/v1/files/directories", `{"path":"/srv/new"}`, nil)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503: %s", rec.Code, rec.Body.String())
	}
	if code := decodedErrorCode(t, rec); code != "agent_api_unavailable" {
		t.Fatalf("code = %q", code)
	}
}

// e2eAgentToken is the per-node credential the end-to-end double expects.
const e2eAgentToken = "agent-write-token"

// agentWriteSeen is what the agent double saw for one proxied mutation.
type agentWriteSeen struct {
	method, path, query, body string
	ifMatch, contentType      string
	approval, auth, cookie    string
}

func captureAgentWrite(seen *agentWriteSeen) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		*seen = agentWriteSeen{
			method: r.Method, path: r.URL.Path, query: r.URL.RawQuery, body: string(body),
			ifMatch: r.Header.Get("If-Match"), contentType: r.Header.Get("Content-Type"),
			approval: r.Header.Get("X-Approval-Token"), auth: r.Header.Get("Authorization"),
			cookie: r.Header.Get("Cookie"),
		}
		w.Header().Set("ETag", `"file:new"`)
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"ok":true,"data":{"path":"/srv/app.txt"}}`))
	})
}

// newSignedWriteClient builds the real BFF with a freshly loaded panel key, so
// the write path can be exercised end to end instead of against a fake.
func newSignedWriteClient(t *testing.T) (*bff.Client, *panelkey.Key) {
	t.Helper()
	tokenPath := filepath.Join(t.TempDir(), "api.token")
	if err := os.WriteFile(tokenPath, []byte(e2eAgentToken+"\n"), 0o600); err != nil {
		t.Fatalf("write token: %v", err)
	}
	key, err := panelkey.LoadOrCreate(t.TempDir())
	if err != nil {
		t.Fatalf("load panel key: %v", err)
	}
	client := bff.New(tokenPath, slog.New(slog.NewTextHandler(io.Discard, nil)))
	client.SetSigner(key)
	return client, key
}

// checkEndToEndApproval verifies the token the agent double received for the
// PUT below: identity, node, tool, actor and the hash of the bytes sent.
func checkEndToEndApproval(t *testing.T, key *panelkey.Key, token string) {
	t.Helper()
	if token == "" || token == "approval-jwt" {
		t.Fatalf("approval header = %q, want a freshly minted token", token)
	}
	claims, err := approvaltoken.ParseVerify(key.PublicKey(), token, time.Now())
	if err != nil {
		t.Fatalf("verify approval: %v", err)
	}
	if claims.Tool != "files.write" || claims.NodeID != "n1" || claims.Actor != "dev" ||
		claims.Risk != "write" {
		t.Fatalf("claims = %+v", claims)
	}
	want := approvaltoken.ArgsHash(http.MethodPut, "/v1/files/content?path=%2Fsrv%2Fapp.txt", []byte("hello"))
	if claims.ArgsHash != want {
		t.Fatalf("args_hash = %q, want %q", claims.ArgsHash, want)
	}
}

// TestAgentWriteEndToEnd runs the real BFF client against a loopback agent
// double: the body, the precondition and the signed approval must survive the
// panel hop, the panel's cookie must not, and the browser's own approval header
// must be replaced by the panel's.
func TestAgentWriteEndToEnd(t *testing.T) {
	var got agentWriteSeen
	srv := httptest.NewServer(captureAgentWrite(&got))
	defer srv.Close()

	client, key := newSignedWriteClient(t)
	nodes := newProxyNodes()
	nodes.addrs = map[string]string{"n1": srv.URL}
	h := newInventoryHandler(nodes, client)

	rec := doAgentWrite(t, h, http.MethodPut, "/api/v1/files/content?path=%2Fsrv%2Fapp.txt", "hello",
		map[string]string{
			"If-Match":         `"file:old"`,
			"Content-Type":     "text/plain",
			"X-Approval-Token": "approval-jwt",
			"Cookie":           "saopanel_session=secret",
		})
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201: %s", rec.Code, rec.Body.String())
	}
	if got.method != http.MethodPut || got.path != "/v1/files/content" ||
		got.query != "path=%2Fsrv%2Fapp.txt" || got.body != "hello" {
		t.Fatalf("agent saw %s %s?%s body %q", got.method, got.path, got.query, got.body)
	}
	if got.ifMatch != `"file:old"` || got.contentType != "text/plain" {
		t.Fatalf("agent headers = %+v", got)
	}
	if got.auth != "Bearer "+e2eAgentToken {
		t.Fatalf("authorization = %q", got.auth)
	}
	if got.cookie != "" {
		t.Fatalf("panel cookie leaked: %q", got.cookie)
	}
	if rec.Header().Get("ETag") != `"file:new"` {
		t.Fatalf("etag = %q", rec.Header().Get("ETag"))
	}
	checkEndToEndApproval(t, key, got.approval)
}
