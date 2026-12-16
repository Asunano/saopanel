package api

// P4c: the four scheduled-task mutations other than create. The cases pin the
// exact routes, the approval tool/risk each one names, the If-Match the agent's
// preconditions read, and that everything else — an unknown method, path or
// action word — is refused before the BFF is reached. The read side and create
// live in nodes_cron_test.go.

import (
	"net/http"
	"strings"
	"testing"

	"saopanel/internal/bff"
	"saopanel/internal/core/nodehub"
)

// cronConditionalCase is one route that needs If-Match: the replace body, the
// removal's empty answer, and the tool the agent checks against the route.
type cronConditionalCase struct {
	name, method, path, body, respBody string
	wantStatus                         int
}

var cronConditionalCases = []cronConditionalCase{
	{
		name: "replace", method: http.MethodPut, path: "/api/v1/cron/tasks/nightly",
		body: agentCronTaskBody, wantStatus: http.StatusOK,
		respBody: `{"ok":true,"data":{"id":"nightly","version":2}}`,
	},
	{
		name: "remove", method: http.MethodDelete, path: "/api/v1/cron/tasks/nightly",
		wantStatus: http.StatusNoContent,
	},
}

// TestAgentCronConditionalWrites pins the three routes that rewrite one task:
// the If-Match the agent's precondition reads is forwarded untouched, and the
// tool is cron.write for both the replace and the removal.
func TestAgentCronConditionalWrites(t *testing.T) {
	for _, tc := range cronConditionalCases {
		t.Run(tc.name, func(t *testing.T) { checkCronConditionalWrite(t, tc) })
	}
}

func checkCronConditionalWrite(t *testing.T, tc cronConditionalCase) {
	t.Helper()
	client := &proxyBFF{resp: bff.Response{
		Status:      tc.wantStatus,
		Body:        []byte(tc.respBody),
		ETag:        `"cron:nightly:2"`,
		ContentType: "application/json; charset=utf-8",
	}}
	h := newInventoryHandler(newProxyNodes(), client)
	rec := doCronWrite(t, h, tc.method, tc.path, tc.body, map[string]string{
		"Content-Type":     "application/json",
		"If-Match":         `"cron:nightly:1"`,
		"Idempotency-Key":  "cron-" + tc.name + "-1",
		"X-Approval-Token": "browser-token",
	})
	if rec.Code != tc.wantStatus {
		t.Fatalf("status = %d, want %d: %s", rec.Code, tc.wantStatus, rec.Body.String())
	}
	if client.calls != 1 || client.req.Method != tc.method ||
		client.req.Path != "/v1/cron/tasks/nightly" {
		t.Fatalf("request = %s %s calls = %d", client.req.Method, client.req.Path, client.calls)
	}
	if got := client.req.Header.Get("If-Match"); got != `"cron:nightly:1"` {
		t.Fatalf("If-Match forwarded = %q", got)
	}
	if got := client.req.Header.Get("Idempotency-Key"); got != "cron-"+tc.name+"-1" {
		t.Fatalf("Idempotency-Key forwarded = %q", got)
	}
	if got := string(client.req.BodyBytes); got != tc.body {
		t.Fatalf("body bytes = %q, want %q", got, tc.body)
	}
	ap := client.req.Approval
	if ap == nil || ap.Tool != "cron.write" || ap.Risk != bff.ApprovalRiskWrite ||
		ap.NodeID != "n1" || ap.Actor != "alice" {
		t.Fatalf("approval = %+v", ap)
	}
	if got := client.req.Header.Get("X-Approval-Token"); got != "" {
		t.Fatalf("browser approval header forwarded: %q", got)
	}
	if rec.Code == http.StatusNoContent && rec.Body.Len() != 0 {
		t.Fatalf("204 body = %q", rec.Body.String())
	}
}

// TestAgentCronActionWrites pins enable, disable and run: the tool each action
// names (run is not a cron.write), the If-Match enable/disable carry, and the
// 202 a queued run answers with.
func TestAgentCronActionWrites(t *testing.T) {
	cases := []struct {
		action, tool string
		status       int
		ifMatch      string
	}{
		{"enable", "cron.write", http.StatusOK, `"cron:nightly:1"`},
		{"disable", "cron.write", http.StatusOK, `"cron:nightly:1"`},
		{"run", "cron.run", http.StatusAccepted, ""},
	}
	for _, tc := range cases {
		t.Run(tc.action, func(t *testing.T) {
			resp := bff.Response{
				Status:      tc.status,
				Body:        []byte(`{"ok":true,"data":{"id":"nightly"}}`),
				ETag:        `"cron:nightly:2"`,
				ContentType: "application/json; charset=utf-8",
			}
			if tc.action == "run" {
				resp.Body = []byte(`{"ok":true,"data":{"job_id":"job_9"}}`)
				resp.ETag = ""
			}
			client := &proxyBFF{resp: resp}
			h := newInventoryHandler(newProxyNodes(), client)
			hdr := map[string]string{"X-Approval-Token": "browser-token"}
			if tc.ifMatch != "" {
				hdr["If-Match"] = tc.ifMatch
			}
			rec := doCronWrite(t, h, http.MethodPost,
				"/api/v1/cron/tasks/nightly/"+tc.action, "", hdr)
			if rec.Code != tc.status {
				t.Fatalf("status = %d, want %d: %s", rec.Code, tc.status, rec.Body.String())
			}
			if client.calls != 1 || client.req.Method != http.MethodPost ||
				client.req.Path != "/v1/cron/tasks/nightly/"+tc.action {
				t.Fatalf("request = %s %s calls = %d",
					client.req.Method, client.req.Path, client.calls)
			}
			if got := client.req.Header.Get("If-Match"); got != tc.ifMatch {
				t.Fatalf("If-Match forwarded = %q, want %q", got, tc.ifMatch)
			}
			if len(client.req.BodyBytes) != 0 {
				t.Fatalf("body bytes = %q, want none", client.req.BodyBytes)
			}
			ap := client.req.Approval
			if ap == nil || ap.Tool != tc.tool || ap.Risk != bff.ApprovalRiskWrite ||
				ap.NodeID != "n1" || ap.Actor != "alice" {
				t.Fatalf("approval = %+v, want tool %q write n1/alice", ap, tc.tool)
			}
			if got := client.req.Header.Get("X-Approval-Token"); got != "" {
				t.Fatalf("browser approval header forwarded: %q", got)
			}
		})
	}
}

// TestAgentCronWriteNodeShape: a write addressed to an explicit node must reach
// that node's agent even when the session has a different home.
func TestAgentCronWriteNodeShape(t *testing.T) {
	nodes := newProxyNodes()
	nodes.views["n2"] = nodehub.NodeView{ID: "n2", Name: "web-2", Lifecycle: "active"}
	nodes.addrs["n2"] = "http://127.0.0.1:7444"
	client := &proxyBFF{resp: bff.Response{Status: http.StatusAccepted}}
	h := newInventoryHandler(nodes, client)

	rec := doCronWrite(t, h, http.MethodPost, "/api/nodes/n2/v1/cron/tasks/nightly/run", "", nil)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("status = %d, want 202: %s", rec.Code, rec.Body.String())
	}
	if client.addr != "http://127.0.0.1:7444" {
		t.Fatalf("addr = %q, want the explicit node", client.addr)
	}
	if client.req.Path != "/v1/cron/tasks/nightly/run" {
		t.Fatalf("agent path = %q", client.req.Path)
	}
	if ap := client.req.Approval; ap == nil || ap.NodeID != "n2" || ap.Tool != "cron.run" {
		t.Fatalf("approval = %+v", ap)
	}
}

// TestAgentCronWriteRejects is the exact-route guard: an unknown method, path
// or action word under the cron domain must never become a buffered read or an
// approval for a different action.
func TestAgentCronWriteRejects(t *testing.T) {
	cases := []struct{ method, path string }{
		{http.MethodPost, "/api/v1/cron"},
		{http.MethodPost, "/api/v1/cron/runs"},
		{http.MethodDelete, "/api/v1/cron/runs"},
		{http.MethodPost, "/api/v1/cron/tasks/"},
		{http.MethodPut, "/api/v1/cron/tasks"},
		{http.MethodDelete, "/api/v1/cron/tasks"},
		{http.MethodPost, "/api/v1/cron/tasks/nightly"},
		{http.MethodPatch, "/api/v1/cron/tasks/nightly"},
		{http.MethodPost, "/api/v1/cron/tasks/nightly/retry"},
		{http.MethodPut, "/api/v1/cron/tasks/nightly/run"},
		{http.MethodDelete, "/api/v1/cron/tasks/nightly/enable"},
		{http.MethodPost, "/api/v1/cron/tasks//enable"},
		{http.MethodPost, "/api/v1/cron/tasks/./enable"},
		{http.MethodPost, "/api/v1/cron/tasks/../enable"},
		{http.MethodPost, "/api/v1/cron/tasks/nightly/run/extra"},
		{http.MethodPost, "/api/v1/cron/tasks/nightly%2Fother/run"},
		{http.MethodPost, "/api/v1/cron/tasks/%2E%2E/run"},
		{http.MethodPut, "/api/v1/cron/tasks/nightly%2Fother"},
	}
	for _, tc := range cases {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			client := &proxyBFF{}
			h := newInventoryHandler(newProxyNodes(), client)
			rec := doCronWrite(t, h, tc.method, tc.path, "", nil)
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

// TestAgentCronNoHomeNode keeps the /api/v1 shape fail-closed for reads and
// writes: without a home node the panel cannot know which node's task store is
// meant, so it answers 409 before reaching the BFF.
func TestAgentCronNoHomeNode(t *testing.T) {
	nodes := proxyNodes{inventoryTestNodes: newInventoryNode()}
	cases := []struct{ method, path string }{
		{http.MethodGet, "/api/v1/cron/tasks"},
		{http.MethodGet, "/api/v1/cron/tasks/nightly"},
		{http.MethodGet, "/api/v1/cron/runs"},
		{http.MethodPost, "/api/v1/cron/tasks"},
		{http.MethodPut, "/api/v1/cron/tasks/nightly"},
		{http.MethodDelete, "/api/v1/cron/tasks/nightly"},
		{http.MethodPost, "/api/v1/cron/tasks/nightly/enable"},
		{http.MethodPost, "/api/v1/cron/tasks/nightly/run"},
	}
	for _, tc := range cases {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			client := &proxyBFF{}
			h := newInventoryHandler(nodes, client)
			rec := doCronWrite(t, h, tc.method, tc.path, "", nil)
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

// TestAgentCronAgentUnauthorized: the agent's 401 is the panel's missing node
// credential, not an expired browser session, so it must surface as 503.
func TestAgentCronAgentUnauthorized(t *testing.T) {
	cases := []struct{ method, path string }{
		{http.MethodGet, "/api/v1/cron/tasks"},
		{http.MethodPost, "/api/v1/cron/tasks"},
		{http.MethodPost, "/api/v1/cron/tasks/nightly/run"},
	}
	for _, tc := range cases {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			client := &proxyBFF{resp: bff.Response{Status: http.StatusUnauthorized}}
			h := newInventoryHandler(newProxyNodes(), client)
			rec := doCronWrite(t, h, tc.method, tc.path, "", nil)
			if rec.Code != http.StatusServiceUnavailable {
				t.Fatalf("status = %d, want 503: %s", rec.Code, rec.Body.String())
			}
			if code := decodedErrorCode(t, rec); code != "agent_api_unavailable" {
				t.Fatalf("code = %q", code)
			}
		})
	}
}

// TestAgentCronBodyLimit keeps the create route on the same 4 MiB bound as
// every other proxied write, so an oversize task is a 413 here rather than an
// approval the agent would have to reject.
func TestAgentCronBodyLimit(t *testing.T) {
	t.Run("exactly 4 MiB passes", func(t *testing.T) {
		client := &proxyBFF{resp: bff.Response{Status: http.StatusCreated}}
		h := newInventoryHandler(newProxyNodes(), client)
		body := strings.Repeat("x", agentWriteBodyMax)
		rec := doCronWrite(t, h, http.MethodPost, "/api/v1/cron/tasks", body, nil)
		if rec.Code != http.StatusCreated {
			t.Fatalf("status = %d, want 201: %s", rec.Code, rec.Body.String())
		}
		if got := len(client.req.BodyBytes); got != len(body) {
			t.Fatalf("forwarded %d bytes, want %d", got, len(body))
		}
	})
	t.Run("one byte over is rejected", func(t *testing.T) {
		client := &proxyBFF{}
		h := newInventoryHandler(newProxyNodes(), client)
		rec := doCronWrite(t, h, http.MethodPost, "/api/v1/cron/tasks",
			strings.Repeat("x", agentWriteBodyMax+1), nil)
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
