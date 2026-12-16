package api

// P4a tag BFF tests: POST /api/v1/images/tag proxies POST /v1/images/tag with
// docker.image (write), forwards the JSON body byte for byte, and answers 405
// for every shape the agent does not route. The 4 MiB bound and the admin/home
// gates run before the BFF call, so a rejected request mints no approval.

import (
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"saopanel/internal/bff"
)

func TestAgentDockerImageTag(t *testing.T) {
	body := `{"source":"nginx:1.25","target":"app:1.0"}`
	for _, path := range []string{
		"/api/v1/images/tag",
		"/api/nodes/n1/v1/images/tag",
	} {
		t.Run(path, func(t *testing.T) {
			client := &proxyBFF{resp: bff.Response{
				Status:      http.StatusOK,
				Body:        []byte(`{"ok":true,"data":{"source":"nginx:1.25","target":"app:1.0"}}`),
				ContentType: "application/json; charset=utf-8",
			}}
			h := newInventoryHandler(newProxyNodes(), client)
			rec := doAgentWriteAs(t, h, "alice", http.MethodPost, path, body)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
			}
			if client.req.Method != http.MethodPost || client.req.Path != "/v1/images/tag" {
				t.Fatalf("request = %s %s", client.req.Method, client.req.Path)
			}
			if got := string(client.req.BodyBytes); got != body {
				t.Fatalf("body bytes = %q, want %q", got, body)
			}
			ap := client.req.Approval
			if ap == nil || ap.Tool != "docker.image" ||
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

func TestAgentDockerImageTagRejects(t *testing.T) {
	cases := []struct{ method, path string }{
		{http.MethodPut, "/api/v1/images/tag"},
		{http.MethodDelete, "/api/v1/images/tag"},
		{http.MethodPost, "/api/v1/images/tag/extra"},
		{http.MethodPost, "/api/v1/images/tag/"},
		{http.MethodPost, "/api/v1/images/tag%2Fextra"},
		{http.MethodPut, "/api/nodes/n1/v1/images/tag"},
	}
	for _, tc := range cases {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			client := &proxyBFF{}
			h := newInventoryHandler(newProxyNodes(), client)
			rec := doAgentWrite(t, h, tc.method, tc.path, `{}`, nil)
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

func TestAgentDockerImageTagGates(t *testing.T) {
	body := `{"source":"nginx:1.25","target":"app:1.0"}`

	// No home node: /api/v1 cannot guess which Docker daemon is meant.
	client := &proxyBFF{}
	nodes := proxyNodes{inventoryTestNodes: newInventoryNode()}
	h := newInventoryHandler(nodes, client)
	rec := doAgentWriteAs(t, h, "alice", http.MethodPost, "/api/v1/images/tag", body)
	if rec.Code != http.StatusConflict || decodedErrorCode(t, rec) != "node_required" {
		t.Fatalf("no home: status = %d code = %q", rec.Code, decodedErrorCode(t, rec))
	}
	if client.calls != 0 {
		t.Fatalf("bff calls = %d, want 0", client.calls)
	}

	// Admin only, like every Docker write. The handler is called directly with
	// no principal because the router's dev mode attaches an admin for every
	// request; the v1 gate must still refuse a request without one.
	client = &proxyBFF{}
	o := Options{Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Nodes: newProxyNodes(), BFF: client}
	rec = doAgentWrite(t, http.HandlerFunc(o.handleAgentImagesWrite),
		http.MethodPost, "/api/v1/images/tag", body, nil)
	if rec.Code != http.StatusForbidden || decodedErrorCode(t, rec) != "admin_required" {
		t.Fatalf("non-admin: status = %d code = %q", rec.Code, decodedErrorCode(t, rec))
	}
	if client.calls != 0 {
		t.Fatalf("bff calls = %d, want 0", client.calls)
	}

	// The body reader stops one byte over 4 MiB before any approval is minted.
	client = &proxyBFF{}
	h = newInventoryHandler(newProxyNodes(), client)
	huge := `{"source":"` + strings.Repeat("a", agentWriteBodyMax) + `","target":"app:1.0"}`
	rec = doAgentWriteAs(t, h, "alice", http.MethodPost, "/api/v1/images/tag", huge)
	if rec.Code != http.StatusRequestEntityTooLarge ||
		decodedErrorCode(t, rec) != "payload_too_large" {
		t.Fatalf("oversize: status = %d code = %q", rec.Code, decodedErrorCode(t, rec))
	}
	if client.calls != 0 {
		t.Fatalf("bff calls = %d, want 0", client.calls)
	}
}
