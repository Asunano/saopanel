package api

import (
	"net/http"
	"testing"

	"saopanel/internal/bff"
)

// TestAgentDockerHostInstall pins the one Docker write that is not about
// containers: POST /v1/docker/host/install. It lives under the docker kind's
// catch-all, so the docker read handler must hand its POST to the write proxy
// instead of answering 405, and the agent's 202 and DockerHostStatus envelope
// must pass through unchanged. The approval names the destructive
// docker.host.install tool the agent's route table checks.
func TestAgentDockerHostInstall(t *testing.T) {
	body := `{"confirm":"install"}`
	wantBody := `{"ok":true,"data":{"installed":false,"daemon_running":false,` +
		`"socket_present":false,"install":{"running":true,"failed":false}}}`
	for _, path := range []string{
		"/api/v1/docker/host/install",
		"/api/nodes/n1/v1/docker/host/install",
	} {
		t.Run(path, func(t *testing.T) {
			client := &proxyBFF{resp: bff.Response{
				Status:      http.StatusAccepted,
				Body:        []byte(wantBody),
				ContentType: "application/json; charset=utf-8",
			}}
			h := newInventoryHandler(newProxyNodes(), client)
			rec := doAgentWriteAs(t, h, "alice", http.MethodPost, path, body)
			if rec.Code != http.StatusAccepted {
				t.Fatalf("status = %d, want 202: %s", rec.Code, rec.Body.String())
			}
			if client.req.Method != http.MethodPost || client.req.Path != "/v1/docker/host/install" {
				t.Fatalf("request = %s %s", client.req.Method, client.req.Path)
			}
			if got := string(client.req.BodyBytes); got != body {
				t.Fatalf("body bytes = %q, want %q", got, body)
			}
			ap := client.req.Approval
			if ap == nil || ap.Tool != "docker.host.install" ||
				ap.Risk != bff.ApprovalRiskDestructive || ap.NodeID != "n1" || ap.Actor != "alice" {
				t.Fatalf("approval = %+v", ap)
			}
			if got := client.req.Header.Get("X-Approval-Token"); got != "" {
				t.Fatalf("browser approval header forwarded: %q", got)
			}
			if rec.Body.String() != wantBody {
				t.Fatalf("body = %q, want %q", rec.Body.String(), wantBody)
			}
		})
	}
}

// TestAgentDockerHostInstallMethod keeps the installer on POST only: any other
// verb names no write route, so it is a 405 here rather than an approval minted
// for a method the agent would reject.
func TestAgentDockerHostInstallMethod(t *testing.T) {
	for _, method := range []string{http.MethodPut, http.MethodPatch, http.MethodDelete} {
		t.Run(method, func(t *testing.T) {
			client := &proxyBFF{}
			h := newInventoryHandler(newProxyNodes(), client)
			rec := doAgentWrite(t, h, method, "/api/v1/docker/host/install", `{"confirm":"install"}`, nil)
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

// TestAgentDockerHostInstallNoHomeNode keeps the /api/v1 host-install shape
// fail-closed like the container writes: no home node is a 409 before the BFF.
func TestAgentDockerHostInstallNoHomeNode(t *testing.T) {
	client := &proxyBFF{}
	h := newInventoryHandler(proxyNodes{inventoryTestNodes: newInventoryNode()}, client)
	rec := doAgentWrite(t, h, http.MethodPost, "/api/v1/docker/host/install", `{"confirm":"install"}`, nil)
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
