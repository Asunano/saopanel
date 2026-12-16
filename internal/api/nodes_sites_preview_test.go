package api

// P3d-4 BFF tests for POST /v1/sites/preview. The route is read semantics under
// POST: the panel forwards the body and the agent's answer, and mints no
// Approval for a call that changes nothing.

import (
	"net/http"
	"testing"

	"saopanel/internal/bff"
)

// TestAgentSitePreviewRoutes pins both address shapes and the absence of an
// approval. A missing content type or a forwarded browser token would either
// break the agent's decoder or make it think a write was approved.
func TestAgentSitePreviewRoutes(t *testing.T) {
	const body = `{"id":"blog","domains":["blog.example.com"],"runtime":"static"}`
	for _, path := range []string{
		"/api/v1/sites/preview",
		"/api/nodes/n1/v1/sites/preview",
	} {
		t.Run(path, func(t *testing.T) {
			resp := bff.Response{
				Status:      http.StatusOK,
				Body:        []byte(`{"ok":true,"data":{"conf":"server {\n}"}}`),
				ContentType: "application/json; charset=utf-8",
			}
			client := &proxyBFF{resp: resp}
			h := newInventoryHandler(newProxyNodes(), client)
			rec := doAgentSiteWrite(t, h, "alice", http.MethodPost, path, body,
				map[string]string{
					"Content-Type":     "application/json",
					"X-Approval-Token": "browser-jwt",
					"Cookie":           "saopanel_session=secret",
					"Origin":           "https://panel.example",
				})
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
			}
			if rec.Body.String() != string(resp.Body) {
				t.Fatalf("body = %q, want %q", rec.Body.String(), resp.Body)
			}
			if client.calls != 1 || client.addr != "http://127.0.0.1:7443" {
				t.Fatalf("bff calls = %d addr = %q", client.calls, client.addr)
			}
			if client.req.Method != http.MethodPost || client.req.Path != "/v1/sites/preview" {
				t.Fatalf("agent request = %s %s", client.req.Method, client.req.Path)
			}
			if string(client.req.BodyBytes) != body {
				t.Fatalf("body bytes = %q, want %q", client.req.BodyBytes, body)
			}
			if client.req.Body != nil {
				t.Fatal("preview used Body; the route forwards bytes")
			}
			if client.req.Approval != nil {
				t.Fatalf("preview carried approval %+v", client.req.Approval)
			}
			if got := client.req.Header.Get("Content-Type"); got != "application/json" {
				t.Fatalf("Content-Type = %q", got)
			}
			for _, name := range []string{"X-Approval-Token", "Cookie", "Origin"} {
				if v := client.req.Header.Get(name); v != "" {
					t.Fatalf("%s forwarded to the agent: %q", name, v)
				}
			}
		})
	}
}

// TestAgentSitePreviewStatusPassthrough: the agent's 422/503 is the browser's
// answer, with its body unchanged. The panel does not translate a model error
// into a write error or retry it.
func TestAgentSitePreviewStatusPassthrough(t *testing.T) {
	for _, status := range []int{http.StatusUnprocessableEntity, http.StatusServiceUnavailable} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			resp := bff.Response{
				Status:      status,
				Body:        []byte(`{"ok":false,"error":{"code":"from_agent"}}`),
				ContentType: "application/json; charset=utf-8",
			}
			client := &proxyBFF{resp: resp}
			h := newInventoryHandler(newProxyNodes(), client)
			rec := doAgentSiteWrite(t, h, "alice", http.MethodPost, "/api/v1/sites/preview",
				`{"id":"blog"}`, map[string]string{"Content-Type": "application/json"})
			if rec.Code != status {
				t.Fatalf("status = %d, want %d: %s", rec.Code, status, rec.Body.String())
			}
			if rec.Body.String() != string(resp.Body) {
				t.Fatalf("body = %q, want %q", rec.Body.String(), resp.Body)
			}
			if client.req.Approval != nil {
				t.Fatalf("preview carried approval %+v", client.req.Approval)
			}
		})
	}
}
