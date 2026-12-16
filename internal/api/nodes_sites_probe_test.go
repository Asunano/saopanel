package api

// P3d-3: POST /v1/sites/{id}/probe is a site route with read semantics, so the
// panel forwards it without minting an approval. These tests live in their own
// file because nodes_sites_test.go already sits at the 400-line budget
// (lint-arch rule 8).

import (
	"net/http"
	"testing"

	"saopanel/internal/bff"
)

// TestAgentSitesProbeRoutes pins both address shapes: the agent path, the
// method, the untouched body and query, and — the point of the route — no
// approval token.
func TestAgentSitesProbeRoutes(t *testing.T) {
	for _, tc := range []struct{ name, path string }{
		{"home node", "/api/v1/sites/blog/probe"},
		{"explicit node", "/api/nodes/n1/v1/sites/blog/probe"},
	} {
		t.Run(tc.name, func(t *testing.T) { assertProbeForward(t, tc.path) })
	}
}

// assertProbeForward sends one probe and checks what crossed to the agent. The
// browser's own approval header and every write-only header stay behind.
func assertProbeForward(t *testing.T, path string) {
	t.Helper()
	const body = `{"noop":true}`
	agentBody := []byte(`{"ok":true,"data":{"status":200,"ok":true,"took_ms":1}}`)
	client := &proxyBFF{resp: bff.Response{
		Status:      http.StatusOK,
		Body:        agentBody,
		ContentType: "application/json; charset=utf-8",
	}}
	h := newInventoryHandler(newProxyNodes(), client)
	rec := doAgentSiteWrite(t, h, "alice", http.MethodPost, path+"?fresh=1", body,
		map[string]string{
			"X-Approval-Token": "browser-jwt",
			"Content-Type":     "application/json",
			"If-Match":         `"site:blog:2"`,
			"Idempotency-Key":  "idem-probe",
			"Cookie":           "saopanel_session=secret",
			"Origin":           "https://panel.example",
		})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	if client.calls != 1 || client.addr != "http://127.0.0.1:7443" {
		t.Fatalf("bff calls = %d addr = %q", client.calls, client.addr)
	}
	if client.req.Method != http.MethodPost || client.req.Path != "/v1/sites/blog/probe" {
		t.Fatalf("agent request = %s %s", client.req.Method, client.req.Path)
	}
	if client.req.RawQuery != "fresh=1" {
		t.Fatalf("raw query = %q, want fresh=1", client.req.RawQuery)
	}
	if string(client.req.BodyBytes) != body || client.req.Body != nil {
		t.Fatalf("body = %q, want the request bytes through BodyBytes", client.req.BodyBytes)
	}
	// The probe is not a sites.write route: an approval here would be a signed
	// statement that the site changed.
	if client.req.Approval != nil {
		t.Fatalf("probe minted an approval: %+v", client.req.Approval)
	}
	if got := client.req.Header.Get("Content-Type"); got != "application/json" {
		t.Fatalf("content-type = %q", got)
	}
	for _, name := range []string{
		"X-Approval-Token", "If-Match", "Idempotency-Key", "Cookie", "Origin",
	} {
		if v := client.req.Header.Get(name); v != "" {
			t.Fatalf("%s forwarded to the agent: %q", name, v)
		}
	}
	if rec.Body.String() != string(agentBody) {
		t.Fatalf("body = %q, want %q", rec.Body.String(), agentBody)
	}
	if got := rec.Header().Get("Content-Type"); got != "application/json; charset=utf-8" {
		t.Fatalf("response content-type = %q", got)
	}
}

// TestAgentSitesProbeAgentUnauthorized keeps the probe's failure mapping the
// read one: the agent's 401 is the panel's 503, never a browser logout.
func TestAgentSitesProbeAgentUnauthorized(t *testing.T) {
	client := &proxyBFF{resp: bff.Response{Status: http.StatusUnauthorized}}
	h := newInventoryHandler(newProxyNodes(), client)
	rec := doAgentSiteWrite(t, h, "alice", http.MethodPost,
		"/api/v1/sites/blog/probe", `{}`, nil)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503: %s", rec.Code, rec.Body.String())
	}
	if code := decodedErrorCode(t, rec); code != "agent_api_unavailable" {
		t.Fatalf("code = %q", code)
	}
	if client.calls != 1 {
		t.Fatalf("bff calls = %d, want 1", client.calls)
	}
}

// TestAgentSitesProbeRejectsOtherPaths keeps the probe parser exact: a POST
// that is not /v1/sites/{id}/probe must not reach the node, and the answer is
// the same 405 the write table gives an undocumented mutation.
func TestAgentSitesProbeRejectsOtherPaths(t *testing.T) {
	for _, tc := range []struct {
		name, method, path string
	}{
		{"trailing slash", http.MethodPost, "/api/v1/sites/blog/probe/"},
		{"extra segment", http.MethodPost, "/api/v1/sites/blog/probe/extra"},
		{"trash as site id", http.MethodPost, "/api/v1/sites/trash/probe"},
		{"collection", http.MethodPost, "/api/v1/sites/probe"},
		{"empty id", http.MethodPost, "/api/v1/sites//probe"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := &proxyBFF{}
			h := newInventoryHandler(newProxyNodes(), client)
			rec := doAgentSiteWrite(t, h, "alice", tc.method, tc.path, `{}`, nil)
			if rec.Code != http.StatusMethodNotAllowed {
				t.Fatalf("status = %d, want 405: %s", rec.Code, rec.Body.String())
			}
			if client.calls != 0 {
				t.Fatalf("bff calls = %d, want 0", client.calls)
			}
		})
	}
}
