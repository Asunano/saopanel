package api

// P4a-9 push BFF tests: POST /api/v1/images/push and its node-shaped twin
// proxy the agent's start route with docker.image.push (write) and pass the 202
// through; the status route is a read with no approval; cancel uses
// docker.image.push.cancel (write). Every malformed push shape answers 405
// before a node is resolved or a token minted. The 4 MiB bound, the no-home 409
// and the agent 401 -> 503 mapping are exercised here too.

import (
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"saopanel/internal/bff"
	"saopanel/pkg/protocol"
)

func TestAgentDockerPushStart(t *testing.T) {
	body := `{"reference":"registry.example.com/team/app:1.0","username":"alice","password":"s3cr3t"}`
	for _, path := range []string{
		"/api/v1/images/push",
		"/api/nodes/n1/v1/images/push",
	} {
		t.Run(path, func(t *testing.T) {
			client := &proxyBFF{resp: bff.Response{
				Status: http.StatusAccepted,
				Body: []byte(`{"ok":true,"data":{"reference":"registry.example.com/team/app:1.0",` +
					`"running":true,"phase":"pushing","percent":0}}`),
				ContentType: "application/json; charset=utf-8",
			}}
			h := newInventoryHandler(newProxyNodes(), client)
			rec := doAgentWriteAs(t, h, "alice", http.MethodPost, path, body)
			if rec.Code != http.StatusAccepted {
				t.Fatalf("status = %d, want 202: %s", rec.Code, rec.Body.String())
			}
			if client.req.Method != http.MethodPost || client.req.Path != "/v1/images/push" {
				t.Fatalf("request = %s %s", client.req.Method, client.req.Path)
			}
			if got := string(client.req.BodyBytes); got != body {
				t.Fatalf("body bytes = %q, want %q", got, body)
			}
			ap := client.req.Approval
			if ap == nil || ap.Tool != agentDockerPushTool ||
				ap.Risk != bff.ApprovalRiskWrite || ap.NodeID != "n1" ||
				ap.Actor != "alice" {
				t.Fatalf("approval = %+v", ap)
			}
			if got := client.req.Header.Get("X-Approval-Token"); got != "" {
				t.Fatalf("browser approval header forwarded: %q", got)
			}
		})
	}
}

func TestAgentDockerPushStatus(t *testing.T) {
	for _, path := range []string{
		"/api/v1/images/push/status?wait=1",
		"/api/nodes/n1/v1/images/push/status?wait=1",
	} {
		t.Run(path, func(t *testing.T) {
			client := &proxyBFF{resp: bff.Response{
				Status:      http.StatusOK,
				Body:        []byte(`{"ok":true,"data":{"reference":"registry.example.com/team/app:1.0","running":true}}`),
				ContentType: "application/json; charset=utf-8",
			}}
			h := newInventoryHandler(newProxyNodes(), client)
			rec := doAgentWrite(t, h, http.MethodGet, path, "", map[string]string{
				"Cookie":           "saopanel_session=secret",
				"X-Approval-Token": "browser-token",
			})
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
			}
			if client.req.Method != http.MethodGet ||
				client.req.Path != "/v1/images/push/status" {
				t.Fatalf("request = %s %s", client.req.Method, client.req.Path)
			}
			if client.req.RawQuery != "wait=1" {
				t.Fatalf("raw query = %q", client.req.RawQuery)
			}
			if client.req.Approval != nil {
				t.Fatalf("status carried approval %+v", client.req.Approval)
			}
			for _, name := range []string{"Cookie", "X-Approval-Token"} {
				if v := client.req.Header.Get(name); v != "" {
					t.Fatalf("%s forwarded to the agent: %q", name, v)
				}
			}
		})
	}
}

func TestAgentDockerPushCancel(t *testing.T) {
	for _, path := range []string{
		"/api/v1/images/push/cancel",
		"/api/nodes/n1/v1/images/push/cancel",
	} {
		t.Run(path, func(t *testing.T) {
			client := &proxyBFF{resp: bff.Response{
				Status:      http.StatusOK,
				Body:        []byte(`{"ok":true,"data":{"reference":"registry.example.com/team/app:1.0","canceled":true}}`),
				ContentType: "application/json; charset=utf-8",
			}}
			h := newInventoryHandler(newProxyNodes(), client)
			rec := doAgentWriteAs(t, h, "alice", http.MethodPost, path, "")
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
			}
			if client.req.Method != http.MethodPost ||
				client.req.Path != "/v1/images/push/cancel" {
				t.Fatalf("request = %s %s", client.req.Method, client.req.Path)
			}
			ap := client.req.Approval
			if ap == nil || ap.Tool != agentDockerPushCancelTool ||
				ap.Risk != bff.ApprovalRiskWrite || ap.NodeID != "n1" ||
				ap.Actor != "alice" {
				t.Fatalf("approval = %+v", ap)
			}
			if len(client.req.BodyBytes) != 0 {
				t.Fatalf("cancel carried body %q", client.req.BodyBytes)
			}
		})
	}
}

func TestAgentDockerPushRejects(t *testing.T) {
	cases := []struct{ method, path string }{
		{http.MethodGet, "/api/v1/images/push"},
		{http.MethodPut, "/api/v1/images/push"},
		{http.MethodPost, "/api/v1/images/push/status"},
		{http.MethodPut, "/api/v1/images/push/status"},
		{http.MethodGet, "/api/v1/images/push/cancel"},
		{http.MethodDelete, "/api/v1/images/push/cancel"},
		{http.MethodPost, "/api/v1/images/push/"},
		{http.MethodPost, "/api/v1/images/push/extra"},
		{http.MethodGet, "/api/v1/images/push/extra"},
		{http.MethodPost, "/api/v1/images/push/status/extra"},
		{http.MethodGet, "/api/nodes/n1/v1/images/push/extra"},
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

func TestAgentDockerPushGates(t *testing.T) {
	body := `{"reference":"registry.example.com/team/app:1.0"}`

	// No home node: /api/v1 cannot guess which Docker daemon is meant.
	for _, tc := range []struct{ method, path, body string }{
		{http.MethodPost, "/api/v1/images/push", body},
		{http.MethodGet, "/api/v1/images/push/status", ""},
		{http.MethodPost, "/api/v1/images/push/cancel", ""},
	} {
		client := &proxyBFF{}
		nodes := proxyNodes{inventoryTestNodes: newInventoryNode()}
		h := newInventoryHandler(nodes, client)
		rec := doAgentWriteAs(t, h, "alice", tc.method, tc.path, tc.body)
		if rec.Code != http.StatusConflict || decodedErrorCode(t, rec) != "node_required" {
			t.Fatalf("%s %s: status = %d code = %q", tc.method, tc.path,
				rec.Code, decodedErrorCode(t, rec))
		}
		if client.calls != 0 {
			t.Fatalf("bff calls = %d, want 0", client.calls)
		}
	}

	// Start and cancel are administrator writes.
	o := Options{Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Nodes: newProxyNodes(), BFF: &proxyBFF{}}
	for _, tc := range []struct {
		handler http.HandlerFunc
		body    string
	}{
		{o.handleAgentDockerPushStart, body},
		{o.handleAgentDockerPushCancel, ""},
	} {
		rec := doAgentWrite(t, tc.handler, http.MethodPost, "/api/v1/images/push", tc.body, nil)
		if rec.Code != http.StatusForbidden || decodedErrorCode(t, rec) != "admin_required" {
			t.Fatalf("non-admin start/cancel: status = %d code = %q",
				rec.Code, decodedErrorCode(t, rec))
		}
	}

	// The body reader stops one byte over 4 MiB before any approval is minted.
	client := &proxyBFF{}
	h := newInventoryHandler(newProxyNodes(), client)
	huge := `{"reference":"` + strings.Repeat("a", agentWriteBodyMax) + `"}`
	rec := doAgentWriteAs(t, h, "alice", http.MethodPost, "/api/v1/images/push", huge)
	if rec.Code != http.StatusRequestEntityTooLarge ||
		decodedErrorCode(t, rec) != "payload_too_large" {
		t.Fatalf("oversize: status = %d code = %q", rec.Code, decodedErrorCode(t, rec))
	}
	if client.calls != 0 {
		t.Fatalf("bff calls = %d, want 0", client.calls)
	}
}

// TestAgentDockerPushStatusNeedsAdmin keeps the status read inside the Docker
// read policy: a viewer or an operator learns nothing about a node's image
// transfers.
func TestAgentDockerPushStatusNeedsAdmin(t *testing.T) {
	for _, role := range []string{"viewer", "operator"} {
		client := &proxyBFF{}
		h := newDockerPolicyHandler(&DockerPolicy{Enabled: true, AllowAll: true}, client)
		rec := doDockerRole(t, h, role, http.MethodGet, "/api/v1/images/push/status", "")
		if rec.Code != http.StatusForbidden || decodedErrorCode(t, rec) != "admin_required" ||
			client.calls != 0 {
			t.Fatalf("%s status: code = %d error = %q calls = %d", role, rec.Code,
				decodedErrorCode(t, rec), client.calls)
		}
	}
}

// TestAgentDockerPushNeedsDockerEnabled keeps a disabled panel off the node for
// all three routes: start, status and cancel.
func TestAgentDockerPushNeedsDockerEnabled(t *testing.T) {
	for _, tc := range []struct{ method, path, body string }{
		{http.MethodPost, "/api/v1/images/push", `{"reference":"registry.example.com/team/app:1.0"}`},
		{http.MethodGet, "/api/v1/images/push/status", ""},
		{http.MethodPost, "/api/v1/images/push/cancel", ""},
	} {
		client := &proxyBFF{}
		h := newDockerPolicyHandler(&DockerPolicy{Enabled: false}, client)
		rec := doAgentWriteAs(t, h, "alice", tc.method, tc.path, tc.body)
		if rec.Code != http.StatusServiceUnavailable ||
			decodedErrorCode(t, rec) != protocol.CodeDockerDisabled || client.calls != 0 {
			t.Fatalf("disabled %s %s: status = %d code = %q calls = %d", tc.method, tc.path,
				rec.Code, decodedErrorCode(t, rec), client.calls)
		}
	}
}

func TestAgentDockerPushAgentUnauthorized(t *testing.T) {
	client := &proxyBFF{resp: bff.Response{
		Status: http.StatusUnauthorized,
		Body:   []byte(`{"ok":false}`),
	}}
	h := newInventoryHandler(newProxyNodes(), client)
	rec := doAgentWriteAs(t, h, "alice", http.MethodPost, "/api/v1/images/push",
		`{"reference":"registry.example.com/team/app:1.0"}`)
	if rec.Code != http.StatusServiceUnavailable ||
		decodedErrorCode(t, rec) != "agent_api_unavailable" {
		t.Fatalf("status = %d code = %q", rec.Code, decodedErrorCode(t, rec))
	}

	// The same mapping applies to the status read.
	client = &proxyBFF{resp: bff.Response{Status: http.StatusUnauthorized}}
	h = newInventoryHandler(newProxyNodes(), client)
	rec = doAgentWrite(t, h, http.MethodGet, "/api/v1/images/push/status", "", nil)
	if rec.Code != http.StatusServiceUnavailable ||
		decodedErrorCode(t, rec) != "agent_api_unavailable" {
		t.Fatalf("status read: status = %d code = %q", rec.Code, decodedErrorCode(t, rec))
	}
}
