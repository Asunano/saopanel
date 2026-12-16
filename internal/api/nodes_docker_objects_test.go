package api

// P4a-7d BFF tests: the panel must forward exactly the documented create and
// remove shapes, mint the matching approval tool/risk, and never turn another
// method or a deeper path into a write.

import (
	"net/http"
	"testing"

	"saopanel/internal/bff"
	"saopanel/internal/dockerctl"
	"saopanel/pkg/protocol"
)

// TestAgentDockerObjectsCreate pins POST /v1/networks and POST /v1/volumes:
// docker.network / docker.volume as writes, and the JSON body byte for byte
// because the approval hash binds those bytes.
func TestAgentDockerObjectsCreate(t *testing.T) {
	cases := []struct{ kind, path, wantPath, body, tool string }{
		{"networks", "/api/v1/networks", "/v1/networks",
			`{"name":"edge","driver":"bridge"}`, "docker.network"},
		{"networks", "/api/nodes/n1/v1/networks", "/v1/networks",
			`{"name":"edge","driver":"bridge"}`, "docker.network"},
		{"volumes", "/api/v1/volumes", "/v1/volumes", `{"name":"data"}`, "docker.volume"},
	}
	for _, tc := range cases {
		t.Run(tc.path, func(t *testing.T) {
			client := &proxyBFF{resp: bff.Response{
				Status:      http.StatusOK,
				Body:        []byte(`{"ok":true,"data":{"name":"x"}}`),
				ContentType: "application/json; charset=utf-8",
			}}
			h := newInventoryHandler(newProxyNodes(), client)
			rec := doAgentWriteAs(t, h, "alice", http.MethodPost, tc.path, tc.body)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
			}
			if client.req.Method != http.MethodPost || client.req.Path != tc.wantPath {
				t.Fatalf("request = %s %s, want POST %s",
					client.req.Method, client.req.Path, tc.wantPath)
			}
			if got := string(client.req.BodyBytes); got != tc.body {
				t.Fatalf("body bytes = %q, want %q", got, tc.body)
			}
			ap := client.req.Approval
			if ap == nil || ap.Tool != tc.tool || ap.Risk != bff.ApprovalRiskWrite ||
				ap.NodeID != "n1" || ap.Actor != "alice" {
				t.Fatalf("approval = %+v", ap)
			}
			if got := client.req.Header.Get("X-Approval-Token"); got != "" {
				t.Fatalf("browser approval header forwarded: %q", got)
			}
			if got := client.req.Header.Get("Cookie"); got != "" {
				t.Fatalf("Cookie forwarded to the agent: %q", got)
			}
		})
	}
}

// TestAgentDockerObjectsRemove pins the two destructive removals: the target in
// the path, confirm/force in the query untouched, and the matching delete tool.
func TestAgentDockerObjectsRemove(t *testing.T) {
	cases := []struct{ path, wantPath, wantQuery, tool string }{
		{"/api/v1/networks/n1?confirm=bridge",
			"/v1/networks/n1", "confirm=bridge", "docker.network.delete"},
		{"/api/nodes/n1/v1/networks/n1?confirm=bridge",
			"/v1/networks/n1", "confirm=bridge", "docker.network.delete"},
		{"/api/v1/volumes/data?confirm=data&force=1",
			"/v1/volumes/data", "confirm=data&force=1", "docker.volume.delete"},
		{"/api/nodes/n1/v1/volumes/data?confirm=data",
			"/v1/volumes/data", "confirm=data", "docker.volume.delete"},
	}
	for _, tc := range cases {
		t.Run(tc.path, func(t *testing.T) {
			client := &proxyBFF{resp: bff.Response{
				Status:      http.StatusOK,
				Body:        []byte(`{"ok":true,"data":{"removed":true}}`),
				ContentType: "application/json; charset=utf-8",
			}}
			h := newInventoryHandler(newProxyNodes(), client)
			rec := doAgentWriteAs(t, h, "alice", http.MethodDelete, tc.path, "")
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
			}
			if client.req.Method != http.MethodDelete || client.req.Path != tc.wantPath {
				t.Fatalf("request = %s %s, want DELETE %s",
					client.req.Method, client.req.Path, tc.wantPath)
			}
			if client.req.RawQuery != tc.wantQuery {
				t.Fatalf("raw query = %q, want %q", client.req.RawQuery, tc.wantQuery)
			}
			ap := client.req.Approval
			if ap == nil || ap.Tool != tc.tool ||
				ap.Risk != bff.ApprovalRiskDestructive || ap.NodeID != "n1" ||
				ap.Actor != "alice" {
				t.Fatalf("approval = %+v", ap)
			}
			if client.req.BodyBytes != nil && len(client.req.BodyBytes) != 0 {
				t.Fatalf("delete carried body %q", client.req.BodyBytes)
			}
			if got := client.req.Header.Get("X-Approval-Token"); got != "" {
				t.Fatalf("browser approval header forwarded: %q", got)
			}
		})
	}
}

// TestAgentDockerObjectsWriteRejects keeps every other method or path shape a
// 405 with no BFF call.
func TestAgentDockerObjectsWriteRejects(t *testing.T) {
	cases := []struct{ method, path string }{
		{http.MethodPut, "/api/v1/networks"},
		{http.MethodDelete, "/api/v1/networks"},
		{http.MethodPost, "/api/v1/networks/edge"},
		{http.MethodPut, "/api/v1/volumes/data"},
		{http.MethodDelete, "/api/v1/volumes"},
		{http.MethodPost, "/api/v1/volumes/data"},
		{http.MethodDelete, "/api/v1/volumes/a/b"},
		{http.MethodDelete, "/api/v1/networks/%2E%2E"},
		{http.MethodDelete, "/api/v1/volumes/"},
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

// TestAgentDockerObjectsNoHomeNode keeps the /api/v1 shape fail-closed: without
// a home node the panel cannot know which node's Docker is meant, so it answers
// 409 before reaching the BFF.
func TestAgentDockerObjectsNoHomeNode(t *testing.T) {
	nodes := proxyNodes{inventoryTestNodes: newInventoryNode()}
	cases := []struct{ method, path, body string }{
		{http.MethodPost, "/api/v1/networks", `{"name":"edge"}`},
		{http.MethodDelete, "/api/v1/networks/n1?confirm=bridge", ""},
		{http.MethodPost, "/api/v1/volumes", `{"name":"data"}`},
		{http.MethodDelete, "/api/v1/volumes/data?confirm=data", ""},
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

// TestAgentDockerObjectsWriteTimeouts pins the panel budget of the four object
// writes: the agent's own daemon budget for the action plus the shared margin,
// so a slow volume removal is not cut off at the BFF's 5s default.
func TestAgentDockerObjectsWriteTimeouts(t *testing.T) {
	cases := []struct{ method, path, body, action string }{
		{http.MethodPost, "/api/v1/networks", `{"name":"edge"}`, protocol.DockerActionNetworkCreate},
		{http.MethodDelete, "/api/v1/networks/n1?confirm=bridge", "", protocol.DockerActionNetworkRemove},
		{http.MethodPost, "/api/v1/volumes", `{"name":"data"}`, protocol.DockerActionVolumeCreate},
		{http.MethodDelete, "/api/v1/volumes/data?confirm=data", "", protocol.DockerActionVolumeRemove},
	}
	for _, tc := range cases {
		client := &proxyBFF{resp: bff.Response{Status: http.StatusOK}}
		h := newInventoryHandler(newProxyNodes(), client)
		rec := doAgentWriteAs(t, h, "alice", tc.method, tc.path, tc.body)
		want := dockerctl.Timeout(tc.action) + dockerAgentWriteMargin
		if rec.Code != http.StatusOK || client.req.Timeout != want || want <= bff.DefaultTimeout {
			t.Fatalf("%s %s: status=%d timeout=%s want=%s (%s)", tc.method, tc.path,
				rec.Code, client.req.Timeout, want, rec.Body)
		}
	}
}
