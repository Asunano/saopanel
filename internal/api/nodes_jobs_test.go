package api

// P4a-4: the /api/v1/jobs read + cancel proxy. The read cases pin that list and
// logs use the same generic node read path as files/sites, with the validator
// forwarded and the agent's ETag/304 returned. The write cases pin that cancel
// is the only accepted POST, carries no approval, and that every other write is
// refused before the BFF is reached.

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"saopanel/internal/bff"
	"saopanel/internal/core/nodehub"
)

func TestAgentJobsReadListAndLogs(t *testing.T) {
	cases := []struct {
		name, path, wantPath, wantQuery string
	}{
		{
			name: "list through the home node", path: "/api/v1/jobs?status=running&limit=5",
			wantPath: "/v1/jobs", wantQuery: "status=running&limit=5",
		},
		{
			name: "logs through the explicit node", path: "/api/nodes/n1/v1/jobs/j1/logs?after_seq=7&limit=2",
			wantPath: "/v1/jobs/j1/logs", wantQuery: "after_seq=7&limit=2",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := &proxyBFF{resp: bff.Response{
				Status:      http.StatusOK,
				Body:        []byte(`{"ok":true,"data":{"items":[]}}`),
				ETag:        `"jobs:n1:4"`,
				ContentType: "application/json; charset=utf-8",
			}}
			h := newInventoryHandler(newProxyNodes(), client)
			rec := doProxy(t, h, http.MethodGet, tc.path,
				map[string]string{"If-None-Match": `"jobs:n1:3"`})
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
			}
			if client.calls != 1 || client.addr != "http://127.0.0.1:7443" {
				t.Fatalf("bff calls = %d addr = %q", client.calls, client.addr)
			}
			if client.req.Path != tc.wantPath || client.req.RawQuery != tc.wantQuery {
				t.Fatalf("request = %s %q", client.req.Path, client.req.RawQuery)
			}
			if got := client.req.Header.Get("If-None-Match"); got != `"jobs:n1:3"` {
				t.Fatalf("if-none-match = %q", got)
			}
			if got := rec.Header().Get("ETag"); got != `"jobs:n1:4"` {
				t.Fatalf("etag = %q", got)
			}
			if rec.Body.String() != `{"ok":true,"data":{"items":[]}}` {
				t.Fatalf("body = %q", rec.Body.String())
			}
		})
	}
}

func TestAgentJobsReadNotModified(t *testing.T) {
	client := &proxyBFF{resp: bff.Response{
		Status: http.StatusNotModified, ETag: `"jobs:n1:4"`,
	}}
	h := newInventoryHandler(newProxyNodes(), client)
	rec := doProxy(t, h, http.MethodGet, "/api/v1/jobs",
		map[string]string{"If-None-Match": `"jobs:n1:4"`})
	if rec.Code != http.StatusNotModified {
		t.Fatalf("status = %d, want 304: %s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("ETag"); got != `"jobs:n1:4"` {
		t.Fatalf("etag = %q", got)
	}
	if rec.Body.Len() != 0 {
		t.Fatalf("304 body = %q", rec.Body.String())
	}
}

// TestAgentJobsCancelProxies pins the approval-free write: the agent sees POST
// /v1/jobs/{id}/cancel with an empty body, no approval token is minted or
// forwarded, and the node-scoped browser headers stay behind.
func TestAgentJobsCancelProxies(t *testing.T) {
	for _, path := range []string{
		"/api/v1/jobs/j1/cancel",
		"/api/nodes/n1/v1/jobs/j1/cancel",
	} {
		t.Run(path, func(t *testing.T) {
			client := &proxyBFF{resp: bff.Response{
				Status:      http.StatusAccepted,
				Body:        []byte(`{"ok":true,"data":{"id":"j1","cancel_requested":true}}`),
				ETag:        `"job:j1:2"`,
				ContentType: "application/json; charset=utf-8",
			}}
			h := newInventoryHandler(newProxyNodes(), client)
			rec := doAgentWrite(t, h, http.MethodPost, path, "",
				map[string]string{
					"Content-Type":     "application/json",
					"X-Approval-Token": "browser-supplied",
					"Cookie":           "saopanel_session=secret",
					"Origin":           "https://panel.example",
					"X-Forwarded-For":  "203.0.113.5",
				})
			if rec.Code != http.StatusAccepted {
				t.Fatalf("status = %d, want 202: %s", rec.Code, rec.Body.String())
			}
			if client.calls != 1 {
				t.Fatalf("bff calls = %d, want 1", client.calls)
			}
			if client.req.Method != http.MethodPost || client.req.Path != "/v1/jobs/j1/cancel" {
				t.Fatalf("request = %s %s", client.req.Method, client.req.Path)
			}
			if client.req.Approval != nil {
				t.Fatalf("cancel minted an approval: %+v", client.req.Approval)
			}
			if len(client.req.BodyBytes) != 0 {
				t.Fatalf("cancel body = %q, want empty", client.req.BodyBytes)
			}
			if got := client.req.Header.Get("X-Approval-Token"); got != "" {
				t.Fatalf("browser approval header forwarded: %q", got)
			}
			if got := client.req.Header.Get("Content-Type"); got != "application/json" {
				t.Fatalf("content-type = %q", got)
			}
			for _, name := range []string{"Cookie", "Origin", "X-Forwarded-For"} {
				if v := client.req.Header.Get(name); v != "" {
					t.Fatalf("%s forwarded to the agent: %q", name, v)
				}
			}
			if got := rec.Header().Get("ETag"); got != `"job:j1:2"` {
				t.Fatalf("etag = %q", got)
			}
		})
	}
}

// TestAgentJobsCancelConflictPassthrough keeps the agent's terminal-job 409 and
// its error body intact: the panel must not turn "already finished" into 202.
func TestAgentJobsCancelConflictPassthrough(t *testing.T) {
	body := `{"ok":false,"error":{"code":"job_conflict","message":"job j1 is already succeeded"}}`
	client := &proxyBFF{resp: bff.Response{
		Status: http.StatusConflict, Body: []byte(body),
		ContentType: "application/json; charset=utf-8",
	}}
	h := newInventoryHandler(newProxyNodes(), client)
	rec := doAgentWrite(t, h, http.MethodPost, "/api/nodes/n1/v1/jobs/j1/cancel", "", nil)
	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409: %s", rec.Code, rec.Body.String())
	}
	if rec.Body.String() != body {
		t.Fatalf("body = %q, want the agent's error", rec.Body.String())
	}
	if client.req.Approval != nil {
		t.Fatalf("cancel minted an approval: %+v", client.req.Approval)
	}
}

func TestAgentJobsCancelAgentUnauthorized(t *testing.T) {
	client := &proxyBFF{resp: bff.Response{Status: http.StatusUnauthorized}}
	h := newInventoryHandler(newProxyNodes(), client)
	rec := doAgentWrite(t, h, http.MethodPost, "/api/v1/jobs/j1/cancel", "", nil)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503: %s", rec.Code, rec.Body.String())
	}
	if code := decodedErrorCode(t, rec); code != "agent_api_unavailable" {
		t.Fatalf("code = %q", code)
	}
}

// TestAgentJobsWriteRejectsOtherRoutes proves cancel is the whole write surface:
// collection POST, retry, item POST, other methods, trailing slash and a deeper
// path all answer 405 without reaching the node.
func TestAgentJobsWriteRejectsOtherRoutes(t *testing.T) {
	cases := [][2]string{
		{http.MethodPost, "/api/v1/jobs"},
		{http.MethodPost, "/api/v1/jobs/j1"},
		{http.MethodPost, "/api/v1/jobs/j1/retry"},
		{http.MethodPost, "/api/v1/jobs/j1/cancel/"},
		{http.MethodPost, "/api/v1/jobs/j1/cancel/extra"},
		{http.MethodPut, "/api/v1/jobs/j1/cancel"},
		{http.MethodPatch, "/api/v1/jobs/j1/cancel"},
		{http.MethodDelete, "/api/v1/jobs/j1/cancel"},
		{http.MethodPost, "/api/nodes/n1/v1/jobs/j1/retry"},
	}
	for _, tc := range cases {
		t.Run(tc[0]+" "+tc[1], func(t *testing.T) {
			client := &proxyBFF{}
			h := newInventoryHandler(newProxyNodes(), client)
			rec := doAgentWrite(t, h, tc[0], tc[1], "", nil)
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

// TestAgentJobCancelPathSegments covers the parser directly, where a router may
// already have cleaned a double slash or a dot segment.
func TestAgentJobCancelPathSegments(t *testing.T) {
	cases := []struct {
		name   string
		method string
		rest   string
		want   string
		ok     bool
	}{
		{name: "home shape", method: http.MethodPost, rest: "j1/cancel", want: "/v1/jobs/j1/cancel", ok: true},
		{name: "ulid id", method: http.MethodPost, rest: "01J8Z3K4Q9/cancel", want: "/v1/jobs/01J8Z3K4Q9/cancel", ok: true},
		{name: "wrong method", method: http.MethodPut, rest: "j1/cancel"},
		{name: "empty rest", method: http.MethodPost, rest: ""},
		{name: "missing action", method: http.MethodPost, rest: "j1"},
		{name: "wrong action", method: http.MethodPost, rest: "j1/retry"},
		{name: "empty id", method: http.MethodPost, rest: "/cancel"},
		{name: "trailing slash", method: http.MethodPost, rest: "j1/cancel/"},
		{name: "deeper path", method: http.MethodPost, rest: "j1/cancel/extra"},
		{name: "dot id", method: http.MethodPost, rest: "./cancel"},
		{name: "dotdot id", method: http.MethodPost, rest: "../cancel"},
		{name: "dot in action", method: http.MethodPost, rest: "j1/./cancel"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := agentJobCancelPath(requestWithRest(t, tc.method, tc.rest))
			if ok != tc.ok || got != tc.want {
				t.Fatalf("path = %q ok = %v, want %q %v", got, ok, tc.want, tc.ok)
			}
		})
	}
}

// requestWithRest builds a request whose chi wildcard is rest, so the parser is
// tested without the router normalizing the path first.
func requestWithRest(t *testing.T, method, rest string) *http.Request {
	t.Helper()
	req := httptest.NewRequest(method, "/api/v1/jobs", nil)
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("*", rest)
	return req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, rctx))
}

// TestAgentJobsCancelBodyLimit keeps cancel on the same 4 MiB bound as every
// proxied POST, even though a conforming client sends no body.
func TestAgentJobsCancelBodyLimit(t *testing.T) {
	t.Run("exactly 4 MiB passes", func(t *testing.T) {
		client := &proxyBFF{resp: bff.Response{Status: http.StatusAccepted}}
		h := newInventoryHandler(newProxyNodes(), client)
		body := strings.Repeat("x", 4<<20)
		rec := doAgentWrite(t, h, http.MethodPost, "/api/v1/jobs/j1/cancel", body, nil)
		if rec.Code != http.StatusAccepted {
			t.Fatalf("status = %d, want 202: %s", rec.Code, rec.Body.String())
		}
		if got := len(client.req.BodyBytes); got != len(body) {
			t.Fatalf("forwarded %d bytes, want %d", got, len(body))
		}
		if client.req.Approval != nil {
			t.Fatalf("cancel minted an approval: %+v", client.req.Approval)
		}
	})
	t.Run("one byte over is rejected", func(t *testing.T) {
		client := &proxyBFF{}
		h := newInventoryHandler(newProxyNodes(), client)
		rec := doAgentWrite(t, h, http.MethodPost, "/api/v1/jobs/j1/cancel",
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

// TestAgentJobsCancelNodeResolution pins the shared inventory mapping on the
// write route too: unknown node 404, no live agent address 503, and neither
// reaches the BFF.
func TestAgentJobsCancelNodeResolution(t *testing.T) {
	t.Run("unknown node", func(t *testing.T) {
		client := &proxyBFF{}
		h := newInventoryHandler(newProxyNodes(), client)
		rec := doAgentWrite(t, h, http.MethodPost, "/api/nodes/missing/v1/jobs/j1/cancel", "", nil)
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
	t.Run("no agent address", func(t *testing.T) {
		nodes := proxyNodes{
			inventoryTestNodes: inventoryTestNodes{
				views: map[string]nodehub.NodeView{"n1": {ID: "n1", Lifecycle: "active"}},
			},
			home: "n1", hasHome: true,
		}
		client := &proxyBFF{}
		h := newInventoryHandler(nodes, client)
		rec := doAgentWrite(t, h, http.MethodPost, "/api/v1/jobs/j1/cancel", "", nil)
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("status = %d, want 503: %s", rec.Code, rec.Body.String())
		}
		if code := decodedErrorCode(t, rec); code != "agent_api_unavailable" {
			t.Fatalf("code = %q", code)
		}
		if client.calls != 0 {
			t.Fatalf("bff calls = %d, want 0", client.calls)
		}
	})
}

// TestAgentJobsNoHomeNode pins the same 409 as the other proxied reads, for
// both halves of the job surface.
func TestAgentJobsNoHomeNode(t *testing.T) {
	cases := []struct {
		method, path string
	}{
		{http.MethodGet, "/api/v1/jobs"},
		{http.MethodPost, "/api/v1/jobs/j1/cancel"},
	}
	for _, tc := range cases {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			nodes := proxyNodes{inventoryTestNodes: newInventoryNode()}
			client := &proxyBFF{}
			h := newInventoryHandler(nodes, client)
			rec := doAgentWrite(t, h, tc.method, tc.path, "", nil)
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
