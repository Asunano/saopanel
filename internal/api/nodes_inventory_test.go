package api

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"saopanel/internal/bff"
	"saopanel/internal/core/nodehub"
)

// inventoryTestNodes is the two-method hub surface the proxy needs, plus the
// NodeLister methods Options.Nodes already requires.
type inventoryTestNodes struct {
	views map[string]nodehub.NodeView
	addrs map[string]string
}

func (f inventoryTestNodes) List() []nodehub.NodeView {
	if len(f.views) == 0 {
		return nil
	}
	out := make([]nodehub.NodeView, 0, len(f.views))
	for _, v := range f.views {
		out = append(out, v)
	}
	return out
}

func (f inventoryTestNodes) OfflineAfter() time.Duration { return 30 * time.Second }

func (f inventoryTestNodes) View(id string) (nodehub.NodeView, bool) {
	v, ok := f.views[id]
	return v, ok
}

func (f inventoryTestNodes) AgentAPIAddr(id string) (string, bool) {
	addr, ok := f.addrs[id]
	return addr, ok
}

type fakeInventoryBFF struct {
	resp bff.Response
	err  error

	calls       int
	addr        string
	rawQuery    string
	ifNoneMatch string
}

func (f *fakeInventoryBFF) Inventory(_ context.Context, _ string, addr, rawQuery, ifNoneMatch string) (bff.Response, error) {
	f.calls++
	f.addr = addr
	f.rawQuery = rawQuery
	f.ifNoneMatch = ifNoneMatch
	return f.resp, f.err
}

// Do exists so the fake satisfies the shared BFF surface. The inventory tests
// never reach it; nodes_proxy_test.go has the recording double.
func (f *fakeInventoryBFF) Do(context.Context, string, bff.ProxyRequest) (bff.Response, error) {
	return bff.Response{}, errNotImplemented
}

func newInventoryNode() inventoryTestNodes {
	return inventoryTestNodes{
		views: map[string]nodehub.NodeView{
			"n1": {ID: "n1", Name: "web-1", Status: "online", Presence: "online", Lifecycle: "active"},
		},
		addrs: map[string]string{"n1": "http://127.0.0.1:7443"},
	}
}

func newInventoryHandler(nodes NodeLister, client InventoryBFF) http.Handler {
	return New(Options{
		Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
		DevMode: true,
		Nodes:   nodes,
		BFF:     client,
		// The fixture is a DevMode administrator; Docker policy tests build
		// their own Options with an explicit policy.
		Docker: &DockerPolicy{Enabled: true, AllowAll: true},
	})
}

func getInventory(t *testing.T, h http.Handler, path string, hdr map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func decodedErrorCode(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	var env errorEnvelope
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode error envelope: %v (body %q)", err, rec.Body.String())
	}
	return env.Error.Code
}

func TestNodeInventoryProxies(t *testing.T) {
	nodes := newInventoryNode()
	client := &fakeInventoryBFF{resp: bff.Response{
		Status:      http.StatusOK,
		Body:        []byte(`{"ok":true,"data":{"node_id":"n1","counts":{"sites":2}}}`),
		ETag:        `"inv:n1:3"`,
		ContentType: "application/json; charset=utf-8",
		RetryAfter:  "7",
	}}
	h := newInventoryHandler(nodes, client)

	rec := getInventory(t, h, "/api/nodes/n1/inventory?include=sites&fresh=1",
		map[string]string{"If-None-Match": `"inv:n1:2"`})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if client.calls != 1 {
		t.Fatalf("bff calls = %d, want 1", client.calls)
	}
	if client.addr != "http://127.0.0.1:7443" {
		t.Fatalf("addr = %q", client.addr)
	}
	if client.rawQuery != "include=sites&fresh=1" {
		t.Fatalf("raw query = %q", client.rawQuery)
	}
	if client.ifNoneMatch != `"inv:n1:2"` {
		t.Fatalf("if-none-match = %q", client.ifNoneMatch)
	}
	if got := rec.Header().Get("ETag"); got != `"inv:n1:3"` {
		t.Fatalf("etag = %q", got)
	}
	if got := rec.Header().Get("Retry-After"); got != "7" {
		t.Fatalf("retry-after = %q", got)
	}
	if got := rec.Header().Get("Content-Type"); got != "application/json" {
		t.Fatalf("content-type = %q", got)
	}
	if rec.Body.String() != `{"ok":true,"data":{"node_id":"n1","counts":{"sites":2}}}` {
		t.Fatalf("body = %q", rec.Body.String())
	}
}

func TestNodeInventoryNotModified(t *testing.T) {
	client := &fakeInventoryBFF{resp: bff.Response{
		Status: http.StatusNotModified,
		ETag:   `"inv:n1:3"`,
	}}
	h := newInventoryHandler(newInventoryNode(), client)

	rec := getInventory(t, h, "/api/nodes/n1/inventory", map[string]string{"If-None-Match": `"inv:n1:3"`})
	if rec.Code != http.StatusNotModified {
		t.Fatalf("status = %d, want 304: %s", rec.Code, rec.Body.String())
	}
	if rec.Body.Len() != 0 {
		t.Fatalf("304 body = %q", rec.Body.String())
	}
	if got := rec.Header().Get("ETag"); got != `"inv:n1:3"` {
		t.Fatalf("etag = %q", got)
	}
	if got := rec.Header().Get("Content-Type"); got != "" {
		t.Fatalf("304 content-type = %q, want none", got)
	}
}

func TestNodeInventoryFailureMapping(t *testing.T) {
	cases := []struct {
		name       string
		resp       bff.Response
		err        error
		wantStatus int
		wantCode   string
	}{
		{
			name:       "agent unavailable",
			err:        bff.ErrAgentAPIUnavailable,
			wantStatus: http.StatusServiceUnavailable,
			wantCode:   "agent_api_unavailable",
		},
		{
			name:       "read-only client",
			err:        bff.ErrReadOnly,
			wantStatus: http.StatusForbidden,
			wantCode:   "scope_denied",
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
			name:       "unknown transport error",
			err:        io.ErrUnexpectedEOF,
			wantStatus: http.StatusBadGateway,
			wantCode:   "proxy_failed",
		},
		{
			name:       "agent rejected panel credential",
			resp:       bff.Response{Status: http.StatusUnauthorized, Body: []byte(`{"ok":false}`)},
			wantStatus: http.StatusServiceUnavailable,
			wantCode:   "agent_api_unavailable",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newInventoryHandler(newInventoryNode(), &fakeInventoryBFF{resp: tc.resp, err: tc.err})
			rec := getInventory(t, h, "/api/nodes/n1/inventory", nil)
			if rec.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d: %s", rec.Code, tc.wantStatus, rec.Body.String())
			}
			if code := decodedErrorCode(t, rec); code != tc.wantCode {
				t.Fatalf("code = %q, want %q", code, tc.wantCode)
			}
		})
	}
}

func TestNodeInventoryUnknownNode(t *testing.T) {
	client := &fakeInventoryBFF{}
	h := newInventoryHandler(newInventoryNode(), client)
	rec := getInventory(t, h, "/api/nodes/missing/inventory", nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
	if code := decodedErrorCode(t, rec); code != "node_not_found" {
		t.Fatalf("code = %q", code)
	}
	if client.calls != 0 {
		t.Fatalf("bff calls = %d, want 0", client.calls)
	}
}

func TestNodeInventoryRejectsTerminalLifecycle(t *testing.T) {
	for _, lifecycle := range []string{"retired", "revoked"} {
		t.Run(lifecycle, func(t *testing.T) {
			nodes := inventoryTestNodes{
				views: map[string]nodehub.NodeView{
					"n1": {ID: "n1", Lifecycle: lifecycle},
				},
				addrs: map[string]string{"n1": "http://127.0.0.1:7443"},
			}
			client := &fakeInventoryBFF{}
			h := newInventoryHandler(nodes, client)
			rec := getInventory(t, h, "/api/nodes/n1/inventory", nil)
			if rec.Code != http.StatusNotFound {
				t.Fatalf("status = %d, want 404: %s", rec.Code, rec.Body.String())
			}
			if code := decodedErrorCode(t, rec); code != "node_not_found" {
				t.Fatalf("code = %q", code)
			}
			if client.calls != 0 {
				t.Fatalf("bff calls = %d, want 0", client.calls)
			}
		})
	}
}

func TestNodeInventoryRejectsInvalidNodeID(t *testing.T) {
	client := &fakeInventoryBFF{}
	h := newInventoryHandler(newInventoryNode(), client)
	// A path segment cannot carry '/', but it can carry a character the
	// protocol rejects; the hub is never consulted for it.
	rec := getInventory(t, h, "/api/nodes/n*1/inventory", nil)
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

func TestNodeInventoryMissingAgentAddress(t *testing.T) {
	nodes := inventoryTestNodes{
		views: map[string]nodehub.NodeView{
			"n1": {ID: "n1", Lifecycle: "active"},
		},
	}
	client := &fakeInventoryBFF{}
	h := newInventoryHandler(nodes, client)
	rec := getInventory(t, h, "/api/nodes/n1/inventory", nil)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", rec.Code)
	}
	if code := decodedErrorCode(t, rec); code != "agent_api_unavailable" {
		t.Fatalf("code = %q", code)
	}
	if client.calls != 0 {
		t.Fatalf("bff calls = %d, want 0", client.calls)
	}
}

func TestNodeInventoryBFFNotWired(t *testing.T) {
	h := newInventoryHandler(newInventoryNode(), nil)
	rec := getInventory(t, h, "/api/nodes/n1/inventory", nil)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", rec.Code)
	}
	if code := decodedErrorCode(t, rec); code != "agent_api_unavailable" {
		t.Fatalf("code = %q", code)
	}
}

func TestNodeInventorySourceWithoutAddressSurface(t *testing.T) {
	// fakeNodes only implements NodeLister; the proxy must answer 503 rather
	// than panic or pretend the node is missing.
	h := newInventoryHandler(fakeNodes{list: []nodehub.NodeView{{ID: "n1"}}}, &fakeInventoryBFF{})
	rec := getInventory(t, h, "/api/nodes/n1/inventory", nil)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", rec.Code)
	}
	if code := decodedErrorCode(t, rec); code != "agent_api_unavailable" {
		t.Fatalf("code = %q", code)
	}
}

// TestNodeInventoryEndToEndStripsPanelHeaders wires the real BFF client to a
// loopback agent double: the panel's cookie, CSRF token and forwarding headers
// must not cross the boundary, and the bearer must be the agent token.
func TestNodeInventoryEndToEndStripsPanelHeaders(t *testing.T) {
	const token = "agent-token-end-to-end"
	var got http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Clone()
		w.Header().Set("ETag", `"inv:n1:9"`)
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_, _ = w.Write([]byte(`{"ok":true,"data":{"node_id":"n1"}}`))
	}))
	defer srv.Close()

	tokenPath := filepath.Join(t.TempDir(), "api.token")
	if err := os.WriteFile(tokenPath, []byte(token+"\n"), 0o600); err != nil {
		t.Fatalf("write token: %v", err)
	}
	if err := os.Chmod(tokenPath, 0o600); err != nil {
		t.Fatalf("chmod token: %v", err)
	}
	nodes := inventoryTestNodes{
		views: map[string]nodehub.NodeView{"n1": {ID: "n1", Lifecycle: "active", Status: "online"}},
		addrs: map[string]string{"n1": srv.URL},
	}
	h := newInventoryHandler(nodes, bff.New(tokenPath, slog.New(slog.NewTextHandler(io.Discard, nil))))

	rec := getInventory(t, h, "/api/nodes/n1/inventory?include=sites&fresh=1", map[string]string{
		"Cookie":          "saopanel_session=secret",
		"X-CSRF-Token":    "csrf-secret",
		"Origin":          "https://panel.example",
		"Referer":         "https://panel.example/dashboard",
		"X-Forwarded-For": "203.0.113.5",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if got.Get("Authorization") != "Bearer "+token {
		t.Fatalf("authorization = %q", got.Get("Authorization"))
	}
	for _, name := range []string{"Cookie", "X-Csrf-Token", "Origin", "Referer", "X-Forwarded-For"} {
		if v := got.Get(name); v != "" {
			t.Fatalf("%s leaked to the agent: %q", name, v)
		}
	}
	if got.Get("If-None-Match") != "" {
		t.Fatalf("unexpected if-none-match %q", got.Get("If-None-Match"))
	}
	if rec.Header().Get("ETag") != `"inv:n1:9"` {
		t.Fatalf("etag = %q", rec.Header().Get("ETag"))
	}
	if rec.Body.String() != `{"ok":true,"data":{"node_id":"n1"}}` {
		t.Fatalf("body = %q", rec.Body.String())
	}
}
