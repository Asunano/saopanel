package api

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"saopanel/internal/auth"
	"saopanel/internal/bff"
	"saopanel/internal/core/nodehub"
)

// errNotImplemented stands in for a fake whose unused half must still satisfy
// the shared BFF interface.
var errNotImplemented = errors.New("not implemented in this fake")

// proxyNodes is the hub surface a proxied read needs: the inventory two-method
// view plus the persisted home node. Embedding keeps List/OfflineAfter/View/
// AgentAPIAddr in one place instead of a fourth near-copy.
type proxyNodes struct {
	inventoryTestNodes
	home    string
	hasHome bool
}

func (f proxyNodes) HomeNodeID() (string, bool) { return f.home, f.hasHome }

func newProxyNodes() proxyNodes {
	return proxyNodes{inventoryTestNodes: newInventoryNode(), home: "n1", hasHome: true}
}

// proxyBFF records the whole ProxyRequest: the panel's contract is what it puts
// on the agent wire, not just the answer it returns.
type proxyBFF struct {
	resp bff.Response
	err  error

	calls int
	addr  string
	req   bff.ProxyRequest
}

func (f *proxyBFF) Inventory(context.Context, string, string, string, string) (bff.Response, error) {
	return bff.Response{}, errNotImplemented
}

func (f *proxyBFF) Do(_ context.Context, addr string, pr bff.ProxyRequest) (bff.Response, error) {
	f.calls++
	f.addr = addr
	f.req = pr
	return f.resp, f.err
}

func doProxy(t *testing.T, h http.Handler, method, path string, hdr map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, nil)
	// A proxied read is an administrator session in production.
	req = req.WithContext(context.WithValue(req.Context(), userKey{}, auth.User{Username: "alice", Role: "admin"}))
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestAgentReadProxiesNodeFiles(t *testing.T) {
	client := &proxyBFF{resp: bff.Response{
		Status:      http.StatusOK,
		Body:        []byte(`{"ok":true,"data":{"roots":[]}}`),
		ETag:        `"files:n1:3"`,
		ContentType: "application/json; charset=utf-8",
		RetryAfter:  "5",
	}}
	h := newInventoryHandler(newProxyNodes(), client)

	rec := doProxy(t, h, http.MethodGet,
		"/api/nodes/n1/v1/files/roots?path=/srv/app&max_bytes=4096",
		map[string]string{
			"If-None-Match":   `"files:n1:2"`,
			"Accept":          "application/json",
			"Cookie":          "saopanel_session=secret",
			"Origin":          "https://panel.example",
			"X-Forwarded-For": "203.0.113.5",
		})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if client.calls != 1 {
		t.Fatalf("bff calls = %d, want 1", client.calls)
	}
	if client.addr != "http://127.0.0.1:7443" || client.req.NodeID != "n1" {
		t.Fatalf("addr = %q, node id = %q", client.addr, client.req.NodeID)
	}
	if client.req.Method != http.MethodGet {
		t.Fatalf("method = %q", client.req.Method)
	}
	if client.req.Path != "/v1/files/roots" {
		t.Fatalf("path = %q", client.req.Path)
	}
	if client.req.RawQuery != "path=/srv/app&max_bytes=4096" {
		t.Fatalf("raw query = %q", client.req.RawQuery)
	}
	if got := client.req.Header.Get("If-None-Match"); got != `"files:n1:2"` {
		t.Fatalf("if-none-match = %q", got)
	}
	for _, name := range []string{"Cookie", "Origin", "X-Forwarded-For"} {
		if v := client.req.Header.Get(name); v != "" {
			t.Fatalf("%s forwarded to the agent: %q", name, v)
		}
	}
	if got := rec.Header().Get("ETag"); got != `"files:n1:3"` {
		t.Fatalf("etag = %q", got)
	}
	if got := rec.Header().Get("Retry-After"); got != "5" {
		t.Fatalf("retry-after = %q", got)
	}
	if got := rec.Header().Get("Content-Type"); got != "application/json; charset=utf-8" {
		t.Fatalf("content-type = %q", got)
	}
	if rec.Body.String() != `{"ok":true,"data":{"roots":[]}}` {
		t.Fatalf("body = %q", rec.Body.String())
	}
}

func TestAgentReadHomeNode(t *testing.T) {
	client := &proxyBFF{resp: bff.Response{
		Status:      http.StatusOK,
		Body:        []byte(`{"ok":true,"data":{"roots":[]}}`),
		ContentType: "application/json",
	}}
	h := newInventoryHandler(newProxyNodes(), client)

	rec := doProxy(t, h, http.MethodGet, "/api/v1/files/roots", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if client.calls != 1 {
		t.Fatalf("bff calls = %d, want 1", client.calls)
	}
	if client.req.Path != "/v1/files/roots" {
		t.Fatalf("path = %q", client.req.Path)
	}
	if client.addr != "http://127.0.0.1:7443" {
		t.Fatalf("addr = %q", client.addr)
	}
}

func TestAgentReadHeadHasNoBody(t *testing.T) {
	client := &proxyBFF{resp: bff.Response{Status: http.StatusOK, Body: []byte(`{"ok":true}`)}}
	h := newInventoryHandler(newProxyNodes(), client)

	rec := doProxy(t, h, http.MethodHead, "/api/nodes/n1/v1/files/roots", nil)
	if rec.Code != http.StatusOK || client.req.Method != http.MethodHead {
		t.Fatalf("status = %d, method = %q", rec.Code, client.req.Method)
	}
	if rec.Body.Len() != 0 {
		t.Fatalf("head body = %q", rec.Body.String())
	}
}

func TestAgentReadNoHomeNode(t *testing.T) {
	nodes := proxyNodes{inventoryTestNodes: newInventoryNode()}
	client := &proxyBFF{}
	h := newInventoryHandler(nodes, client)

	rec := doProxy(t, h, http.MethodGet, "/api/v1/files/roots", nil)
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

func TestAgentReadUnknownNode(t *testing.T) {
	for _, path := range []string{
		"/api/nodes/missing/v1/files/roots",
		"/api/nodes/n*1/v1/files/roots",
	} {
		client := &proxyBFF{}
		h := newInventoryHandler(newProxyNodes(), client)
		rec := doProxy(t, h, http.MethodGet, path, nil)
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

func TestAgentReadMissingAddress(t *testing.T) {
	nodes := proxyNodes{
		inventoryTestNodes: inventoryTestNodes{
			views: map[string]nodehub.NodeView{"n1": {ID: "n1", Lifecycle: "active"}},
		},
		home: "n1", hasHome: true,
	}
	client := &proxyBFF{}
	h := newInventoryHandler(nodes, client)

	rec := doProxy(t, h, http.MethodGet, "/api/v1/files/roots", nil)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503: %s", rec.Code, rec.Body.String())
	}
	if code := decodedErrorCode(t, rec); code != "agent_api_unavailable" {
		t.Fatalf("code = %q", code)
	}
	if client.calls != 0 {
		t.Fatalf("bff calls = %d, want 0", client.calls)
	}
}

func TestAgentReadBFFNotWired(t *testing.T) {
	h := newInventoryHandler(newProxyNodes(), nil)
	rec := doProxy(t, h, http.MethodGet, "/api/nodes/n1/v1/files/roots", nil)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", rec.Code)
	}
	if code := decodedErrorCode(t, rec); code != "agent_api_unavailable" {
		t.Fatalf("code = %q", code)
	}
}

func TestAgentReadFailureMapping(t *testing.T) {
	cases := []struct {
		name       string
		resp       bff.Response
		err        error
		wantStatus int
		wantCode   string
	}{
		{
			name: "agent rejected panel credential", resp: bff.Response{Status: http.StatusUnauthorized},
			wantStatus: http.StatusServiceUnavailable, wantCode: "agent_api_unavailable",
		},
		{
			name:       "unavailable",
			err:        bff.ErrAgentAPIUnavailable,
			wantStatus: http.StatusServiceUnavailable,
			wantCode:   "agent_api_unavailable",
		},
		{
			name:       "timeout",
			err:        bff.ErrUpstreamTimeout,
			wantStatus: http.StatusGatewayTimeout,
			wantCode:   "upstream_timeout",
		},
		{
			name:       "response too large",
			err:        bff.ErrResponseTooLarge,
			wantStatus: http.StatusBadGateway,
			wantCode:   "proxy_failed",
		},
		{
			name:       "refused request",
			err:        bff.ErrRequestInvalid,
			wantStatus: http.StatusBadGateway,
			wantCode:   "proxy_failed",
		},
		{
			name:       "agent policy denied is passed through",
			resp:       bff.Response{Status: http.StatusForbidden, Body: []byte(`{"ok":false}`)},
			wantStatus: http.StatusForbidden,
			wantCode:   "",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newInventoryHandler(newProxyNodes(), &proxyBFF{resp: tc.resp, err: tc.err})
			rec := doProxy(t, h, http.MethodGet, "/api/nodes/n1/v1/files/roots", nil)
			if rec.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d: %s", rec.Code, tc.wantStatus, rec.Body.String())
			}
			if tc.wantCode == "" {
				return
			}
			if code := decodedErrorCode(t, rec); code != tc.wantCode {
				t.Fatalf("code = %q, want %q", code, tc.wantCode)
			}
		})
	}
}

// TestAgentReadPathIsPerRequest pins that the handler derives the agent path
// from the request alone; a closure that accumulated the wildcard would proxy
// the wrong endpoint on the second call.
func TestAgentReadPathIsPerRequest(t *testing.T) {
	client := &proxyBFF{resp: bff.Response{Status: http.StatusOK}}
	h := newInventoryHandler(newProxyNodes(), client)
	for _, tc := range [][2]string{
		{"/api/nodes/n1/v1/files/roots", "/v1/files/roots"},
		{"/api/nodes/n1/v1/files/stat", "/v1/files/stat"},
		{"/api/v1/files", "/v1/files"},
		{"/api/v1/logs", "/v1/logs"},
	} {
		doProxy(t, h, http.MethodGet, tc[0], nil)
		if client.req.Path != tc[1] {
			t.Fatalf("%s -> agent path %q, want %q", tc[0], client.req.Path, tc[1])
		}
	}
}

func TestAgentReadNotModified(t *testing.T) {
	client := &proxyBFF{resp: bff.Response{Status: http.StatusNotModified, ETag: `"files:n1:3"`}}
	h := newInventoryHandler(newProxyNodes(), client)

	rec := doProxy(t, h, http.MethodGet, "/api/nodes/n1/v1/files/roots",
		map[string]string{"If-None-Match": `"files:n1:3"`})
	if rec.Code != http.StatusNotModified {
		t.Fatalf("status = %d, want 304: %s", rec.Code, rec.Body.String())
	}
	if rec.Body.Len() != 0 {
		t.Fatalf("304 body = %q", rec.Body.String())
	}
	if got := rec.Header().Get("ETag"); got != `"files:n1:3"` {
		t.Fatalf("etag = %q", got)
	}
	if got := rec.Header().Get("Content-Type"); got != "" {
		t.Fatalf("304 content-type = %q, want none", got)
	}
}

func TestAgentReadRejectsWriteMethods(t *testing.T) {
	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodDelete, http.MethodPatch} {
		t.Run(method, func(t *testing.T) {
			client := &proxyBFF{}
			h := newInventoryHandler(newProxyNodes(), client)
			rec := doProxy(t, h, method, "/api/nodes/n1/v1/files/roots", nil)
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

// TestAgentReadEndToEnd checks the real BFF client against a loopback agent
// double: the panel's cookie and forwarding headers must not cross, the bearer
// must be the agent token, and the agent's status and body must survive intact.
func TestAgentReadEndToEnd(t *testing.T) {
	const token = "agent-read-token"
	var gotPath, gotQuery, gotAuth string
	var gotCookie, gotReferer string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotQuery, gotAuth = r.URL.Path, r.URL.RawQuery, r.Header.Get("Authorization")
		gotCookie, gotReferer = r.Header.Get("Cookie"), r.Header.Get("Referer")
		w.Header().Set("ETag", `"files:n1:9"`)
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_, _ = w.Write([]byte(`{"ok":true,"data":{"roots":[]}}`))
	}))
	defer srv.Close()

	tokenPath := filepath.Join(t.TempDir(), "api.token")
	if err := os.WriteFile(tokenPath, []byte(token+"\n"), 0o600); err != nil {
		t.Fatalf("write token: %v", err)
	}
	nodes := newProxyNodes()
	nodes.addrs = map[string]string{"n1": srv.URL}
	h := newInventoryHandler(nodes, bff.New(tokenPath, slog.New(slog.NewTextHandler(io.Discard, nil))))

	rec := doProxy(t, h, http.MethodGet, "/api/v1/files/roots?fresh=1",
		map[string]string{"Cookie": "saopanel_session=secret", "Referer": "https://panel.example/"})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if gotPath != "/v1/files/roots" || gotQuery != "fresh=1" {
		t.Fatalf("agent saw %s?%s", gotPath, gotQuery)
	}
	if gotAuth != "Bearer "+token {
		t.Fatalf("authorization = %q", gotAuth)
	}
	if gotCookie != "" || gotReferer != "" {
		t.Fatalf("panel headers leaked: cookie=%q referer=%q", gotCookie, gotReferer)
	}
	if rec.Body.String() != `{"ok":true,"data":{"roots":[]}}` {
		t.Fatalf("body = %q", rec.Body.String())
	}
	if rec.Header().Get("ETag") != `"files:n1:9"` {
		t.Fatalf("etag = %q", rec.Header().Get("ETag"))
	}
}
