package api

import (
	"net/http"
	"testing"

	"saopanel/internal/bff"
)

func TestAgentSystemReadProxiesServices(t *testing.T) {
	client := &proxyBFF{resp: bff.Response{
		Status:      http.StatusOK,
		Body:        []byte(`{"ok":true,"data":{"services":[],"systemd":true}}`),
		ETag:        `"services:n1:3"`,
		ContentType: "application/json; charset=utf-8",
		RetryAfter:  "2",
	}}
	h := newInventoryHandler(newProxyNodes(), client)

	rec := doProxy(t, h, http.MethodGet,
		"/api/nodes/n1/v1/services?state=active&limit=2",
		map[string]string{
			"If-None-Match":    `"services:n1:2"`,
			"Cookie":           "saopanel_session=secret",
			"Origin":           "https://panel.example",
			"X-Approval-Token": "browser-token",
		})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if client.calls != 1 || client.addr != "http://127.0.0.1:7443" {
		t.Fatalf("bff calls = %d addr = %q", client.calls, client.addr)
	}
	if client.req.Method != http.MethodGet || client.req.Path != "/v1/services" {
		t.Fatalf("request = %s %s", client.req.Method, client.req.Path)
	}
	if client.req.RawQuery != "state=active&limit=2" {
		t.Fatalf("raw query = %q", client.req.RawQuery)
	}
	if got := client.req.Header.Get("If-None-Match"); got != `"services:n1:2"` {
		t.Fatalf("if-none-match = %q", got)
	}
	for _, name := range []string{"Cookie", "Origin", "X-Approval-Token"} {
		if v := client.req.Header.Get(name); v != "" {
			t.Fatalf("%s forwarded to the agent: %q", name, v)
		}
	}
	if got := rec.Header().Get("ETag"); got != `"services:n1:3"` {
		t.Fatalf("etag = %q", got)
	}
	if got := rec.Header().Get("Retry-After"); got != "2" {
		t.Fatalf("retry-after = %q", got)
	}
	if rec.Body.String() != `{"ok":true,"data":{"services":[],"systemd":true}}` {
		t.Fatalf("body = %q", rec.Body.String())
	}
}

// TestAgentSystemReadShapes pins both address shapes and the service detail
// read: the path after /v1 is the agent's, never the panel's.
func TestAgentSystemReadShapes(t *testing.T) {
	cases := []struct{ path, wantPath, wantQuery string }{
		{"/api/v1/services", "/v1/services", ""},
		{"/api/v1/services/nginx.service", "/v1/services/nginx.service", ""},
		{"/api/nodes/n1/v1/services?state=failed", "/v1/services", "state=failed"},
		{"/api/v1/processes?sort=cpu&limit=1", "/v1/processes", "sort=cpu&limit=1"},
		{"/api/nodes/n1/v1/processes", "/v1/processes", ""},
	}
	for _, tc := range cases {
		t.Run(tc.path, func(t *testing.T) {
			client := &proxyBFF{resp: bff.Response{Status: http.StatusOK}}
			h := newInventoryHandler(newProxyNodes(), client)
			rec := doProxy(t, h, http.MethodGet, tc.path, nil)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
			}
			if client.calls != 1 || client.req.Path != tc.wantPath {
				t.Fatalf("path = %q calls = %d", client.req.Path, client.calls)
			}
			if client.req.RawQuery != tc.wantQuery {
				t.Fatalf("raw query = %q, want %q", client.req.RawQuery, tc.wantQuery)
			}
		})
	}
}

func TestAgentSystemReadNotModified(t *testing.T) {
	for _, path := range []string{"/api/v1/services", "/api/nodes/n1/v1/processes"} {
		client := &proxyBFF{resp: bff.Response{
			Status: http.StatusNotModified, ETag: `"system:n1:4"`,
		}}
		h := newInventoryHandler(newProxyNodes(), client)
		rec := doProxy(t, h, http.MethodGet, path,
			map[string]string{"If-None-Match": `"system:n1:4"`})
		if rec.Code != http.StatusNotModified {
			t.Fatalf("%s status = %d, want 304", path, rec.Code)
		}
		if rec.Body.Len() != 0 {
			t.Fatalf("%s 304 body = %q", path, rec.Body.String())
		}
		if got := rec.Header().Get("ETag"); got != `"system:n1:4"` {
			t.Fatalf("%s etag = %q", path, got)
		}
	}
}

func TestAgentServiceActionWrite(t *testing.T) {
	client := &proxyBFF{resp: bff.Response{
		Status:      http.StatusOK,
		Body:        []byte(`{"ok":true,"data":{"unit":"nginx.service","action":"restart","ok":true}}`),
		ContentType: "application/json; charset=utf-8",
	}}
	h := newInventoryHandler(newProxyNodes(), client)

	rec := doAgentWrite(t, h, http.MethodPost,
		"/api/nodes/n1/v1/services/nginx.service/restart",
		`{"confirm":"nginx.service"}`,
		map[string]string{
			"Content-Type":     "application/json",
			"Cookie":           "saopanel_session=secret",
			"Origin":           "https://panel.example",
			"X-Approval-Token": "browser-token",
		})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if client.req.Method != http.MethodPost || client.req.Path != "/v1/services/nginx.service/restart" {
		t.Fatalf("request = %s %s", client.req.Method, client.req.Path)
	}
	if string(client.req.BodyBytes) != `{"confirm":"nginx.service"}` {
		t.Fatalf("body bytes = %q", client.req.BodyBytes)
	}
	ap := client.req.Approval
	if ap == nil || ap.Tool != "system.service" || ap.Risk != bff.ApprovalRiskWrite ||
		ap.NodeID != "n1" || ap.Actor != "dev" {
		t.Fatalf("approval = %+v", ap)
	}
	if got := client.req.Header.Get("Content-Type"); got != "application/json" {
		t.Fatalf("content-type = %q", got)
	}
	for _, name := range []string{"Cookie", "Origin", "X-Approval-Token"} {
		if v := client.req.Header.Get(name); v != "" {
			t.Fatalf("%s forwarded to the agent: %q", name, v)
		}
	}
	if rec.Body.String() != `{"ok":true,"data":{"unit":"nginx.service","action":"restart","ok":true}}` {
		t.Fatalf("body = %q", rec.Body.String())
	}
}

// TestAgentSystemWriteHomeNode pins the /api/v1 shape of both mutations: the
// home node is resolved, the agent path carries no node id, and the confirm
// query is forwarded untouched.
func TestAgentSystemWriteHomeNode(t *testing.T) {
	cases := []struct {
		method, path, body, wantPath, wantQuery, tool, risk string
	}{
		{
			http.MethodPost, "/api/v1/services/nginx.service/start", "",
			"/v1/services/nginx.service/start", "", "system.service", bff.ApprovalRiskWrite,
		},
		{
			http.MethodDelete, "/api/v1/processes/42?confirm=42", "",
			"/v1/processes/42", "confirm=42", "system.process.kill", bff.ApprovalRiskDestructive,
		},
	}
	for _, tc := range cases {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			client := &proxyBFF{resp: bff.Response{Status: http.StatusOK}}
			h := newInventoryHandler(newProxyNodes(), client)
			rec := doAgentWriteAs(t, h, "alice", tc.method, tc.path, tc.body)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
			}
			if client.req.Path != tc.wantPath || client.req.RawQuery != tc.wantQuery {
				t.Fatalf("agent request = %s?%s", client.req.Path, client.req.RawQuery)
			}
			ap := client.req.Approval
			if ap == nil || ap.Tool != tc.tool || ap.Risk != tc.risk || ap.NodeID != "n1" {
				t.Fatalf("approval = %+v", ap)
			}
			if len(client.req.BodyBytes) != 0 {
				t.Fatalf("body bytes = %q, want none", client.req.BodyBytes)
			}
		})
	}
}

func TestAgentProcessKillWrite(t *testing.T) {
	client := &proxyBFF{resp: bff.Response{
		Status:      http.StatusOK,
		Body:        []byte(`{"ok":true,"data":{"pid":4242,"signal":"SIGTERM","terminated":true}}`),
		ContentType: "application/json; charset=utf-8",
	}}
	h := newInventoryHandler(newProxyNodes(), client)

	rec := doAgentWriteAs(t, h, "alice", http.MethodDelete,
		"/api/nodes/n1/v1/processes/4242?confirm=4242", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if client.req.Method != http.MethodDelete || client.req.Path != "/v1/processes/4242" {
		t.Fatalf("request = %s %s", client.req.Method, client.req.Path)
	}
	if client.req.RawQuery != "confirm=4242" {
		t.Fatalf("raw query = %q", client.req.RawQuery)
	}
	ap := client.req.Approval
	if ap == nil || ap.Tool != "system.process.kill" ||
		ap.Risk != bff.ApprovalRiskDestructive || ap.Actor != "alice" {
		t.Fatalf("approval = %+v", ap)
	}
	if len(client.req.BodyBytes) != 0 {
		t.Fatalf("kill carried body %q", client.req.BodyBytes)
	}
	for _, name := range []string{"Cookie", "Origin", "X-Approval-Token"} {
		if v := client.req.Header.Get(name); v != "" {
			t.Fatalf("%s forwarded to the agent: %q", name, v)
		}
	}
	if rec.Body.String() != `{"ok":true,"data":{"pid":4242,"signal":"SIGTERM","terminated":true}}` {
		t.Fatalf("body = %q", rec.Body.String())
	}
}

func TestAgentServiceActionRejects(t *testing.T) {
	cases := []struct{ method, path string }{
		{http.MethodPost, "/api/v1/services"},
		{http.MethodPost, "/api/v1/services/"},
		{http.MethodPost, "/api/v1/services/nginx.service"},
		{http.MethodPost, "/api/v1/services/nginx.service/bogus"},
		{http.MethodPost, "/api/v1/services/nginx.service/start/extra"},
		{http.MethodPost, "/api/v1/services/../start"},
		{http.MethodPost, "/api/v1/services/nginx.service/.."},
		{http.MethodPut, "/api/v1/services/nginx.service/start"},
		{http.MethodDelete, "/api/v1/services/nginx.service/start"},
		{http.MethodPost, "/api/v1/processes/42"},
	}
	for _, tc := range cases {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			client := &proxyBFF{}
			h := newInventoryHandler(newProxyNodes(), client)
			rec := doAgentWrite(t, h, tc.method, tc.path, "", nil)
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

func TestAgentProcessKillRejects(t *testing.T) {
	cases := []struct{ method, path string }{
		{http.MethodDelete, "/api/v1/processes"},
		{http.MethodDelete, "/api/v1/processes/"},
		{http.MethodDelete, "/api/v1/processes/42/extra"},
		{http.MethodDelete, "/api/v1/processes/.."},
		{http.MethodPost, "/api/v1/processes/42"},
		{http.MethodPatch, "/api/v1/processes/42"},
		{http.MethodDelete, "/api/v1/services/nginx.service"},
	}
	for _, tc := range cases {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			client := &proxyBFF{}
			h := newInventoryHandler(newProxyNodes(), client)
			rec := doAgentWrite(t, h, tc.method, tc.path, "", nil)
			if rec.Code != http.StatusMethodNotAllowed {
				t.Fatalf("status = %d, want 405: %s", rec.Code, rec.Body.String())
			}
			if client.calls != 0 {
				t.Fatalf("bff calls = %d, want 0", client.calls)
			}
		})
	}
}

func TestAgentSystemNoHomeNode(t *testing.T) {
	nodes := proxyNodes{inventoryTestNodes: newInventoryNode()}
	cases := []struct{ method, path, body string }{
		{http.MethodGet, "/api/v1/services", ""},
		{http.MethodGet, "/api/v1/processes", ""},
		{http.MethodPost, "/api/v1/services/nginx.service/start", `{"confirm":"nginx.service"}`},
		{http.MethodDelete, "/api/v1/processes/42?confirm=42", ""},
	}
	for _, tc := range cases {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			client := &proxyBFF{}
			h := newInventoryHandler(nodes, client)
			rec := doAgentWrite(t, h, tc.method, tc.path, tc.body, nil)
			if rec.Code != http.StatusConflict {
				t.Fatalf("status = %d, want 409: %s", rec.Code, rec.Body.String())
			}
			if code := decodedErrorCode(t, rec); code != "node_required" {
				t.Fatalf("code = %q", code)
			}
			if client.calls != 0 {
				t.Fatalf("bff calls = %d, want 0", client.calls)
			}
		})
	}
}
