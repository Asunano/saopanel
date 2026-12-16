package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"saopanel/internal/bff"
)

// TestAgentDockerHostMirror pins PUT /v1/docker/host/mirror: a settings write
// with the body forwarded byte for byte (the approval hash covers it) and the
// docker.host.mirror tool the agent's route table checks.
func TestAgentDockerHostMirror(t *testing.T) {
	body := `{"registry_mirrors":["https://mirror.example"],"insecure_registries":[]}`
	wantBody := `{"ok":true,"data":{"daemon_config":"/etc/docker/daemon.json","` +
		`"restarted":true,"verified":true}}`
	for _, path := range []string{
		"/api/v1/docker/host/mirror",
		"/api/nodes/n1/v1/docker/host/mirror",
	} {
		t.Run(path, func(t *testing.T) {
			client := &proxyBFF{resp: bff.Response{
				Status:      http.StatusOK,
				Body:        []byte(wantBody),
				ContentType: "application/json; charset=utf-8",
			}}
			h := newInventoryHandler(newProxyNodes(), client)
			rec := doAgentWriteAs(t, h, "alice", http.MethodPut, path, body)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
			}
			if client.req.Method != http.MethodPut || client.req.Path != "/v1/docker/host/mirror" {
				t.Fatalf("request = %s %s", client.req.Method, client.req.Path)
			}
			if got := string(client.req.BodyBytes); got != body {
				t.Fatalf("body = %q, want %q", got, body)
			}
			ap := client.req.Approval
			if ap == nil || ap.Tool != "docker.host.mirror" ||
				ap.Risk != bff.ApprovalRiskWrite || ap.NodeID != "n1" || ap.Actor != "alice" {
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

// TestAgentDockerHostUninstall pins POST /v1/docker/host/uninstall: the
// destructive tool, the confirm and keep_data bytes hashed by the approval, and
// the agent's 200 result passed through.
func TestAgentDockerHostUninstall(t *testing.T) {
	body := `{"confirm":"UNINSTALL DOCKER","keep_data":false}`
	wantBody := `{"ok":true,"data":{"keep_data":false,"data_removed":true,"failed":false,` +
		`"rolled_back":false,"installed":false}}`
	for _, path := range []string{
		"/api/v1/docker/host/uninstall",
		"/api/nodes/n1/v1/docker/host/uninstall",
	} {
		t.Run(path, func(t *testing.T) {
			client := &proxyBFF{resp: bff.Response{
				Status:      http.StatusOK,
				Body:        []byte(wantBody),
				ContentType: "application/json; charset=utf-8",
			}}
			h := newInventoryHandler(newProxyNodes(), client)
			rec := doAgentWriteAs(t, h, "alice", http.MethodPost, path, body)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
			}
			if client.req.Method != http.MethodPost ||
				client.req.Path != "/v1/docker/host/uninstall" {
				t.Fatalf("request = %s %s", client.req.Method, client.req.Path)
			}
			if got := string(client.req.BodyBytes); got != body {
				t.Fatalf("body = %q, want %q", got, body)
			}
			ap := client.req.Approval
			if ap == nil || ap.Tool != "docker.host.uninstall" ||
				ap.Risk != bff.ApprovalRiskDestructive || ap.NodeID != "n1" || ap.Actor != "alice" {
				t.Fatalf("approval = %+v", ap)
			}
			if rec.Body.String() != wantBody {
				t.Fatalf("body = %q, want %q", rec.Body.String(), wantBody)
			}
		})
	}
}

// Wrong methods must not mint an approval: they name no documented route.
func TestAgentDockerHostSettingsMethods(t *testing.T) {
	for _, tc := range []struct{ method, path string }{
		{http.MethodPost, "/api/v1/docker/host/mirror"},
		{http.MethodPatch, "/api/v1/docker/host/mirror"},
		{http.MethodPut, "/api/v1/docker/host/uninstall"},
		{http.MethodDelete, "/api/v1/docker/host/uninstall"},
	} {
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

func TestAgentDockerHostSettingsNoHomeNode(t *testing.T) {
	for _, tc := range []struct{ method, path, body string }{
		{http.MethodPut, "/api/v1/docker/host/mirror", `{"registry_mirrors":[]}`},
		{http.MethodPost, "/api/v1/docker/host/uninstall", `{"confirm":"UNINSTALL DOCKER"}`},
	} {
		t.Run(tc.path, func(t *testing.T) {
			client := &proxyBFF{}
			h := newInventoryHandler(proxyNodes{inventoryTestNodes: newInventoryNode()}, client)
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

// The BFF is admin-only; without an admin session it answers before any node
// lookup or approval mint.
func TestAgentDockerHostSettingsAdminGate(t *testing.T) {
	for _, tc := range []struct{ method, path string }{
		{http.MethodPut, "/api/v1/docker/host/mirror"},
		{http.MethodPost, "/api/v1/docker/host/uninstall"},
	} {
		t.Run(tc.path, func(t *testing.T) {
			var o Options
			req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(`{}`))
			rec := httptest.NewRecorder()
			o.handleAgentDockerWrite(rec, req)
			if rec.Code != http.StatusForbidden {
				t.Fatalf("status = %d, want 403: %s", rec.Code, rec.Body.String())
			}
			if code := decodedErrorCode(t, rec); code != "admin_required" {
				t.Fatalf("code = %q", code)
			}
		})
	}
}

// Container removal forwards remove_volumes in the query untouched: the agent
// compares the confirm and turns remove_volumes into the Engine's ?v=1.
func TestAgentDockerContainerRemoveVolumes(t *testing.T) {
	client := &proxyBFF{resp: bff.Response{
		Status:      http.StatusOK,
		Body:        []byte(`{"ok":true,"data":{"id":"web-1","name":"web-1","removed":true,"removed_volumes":true}}`),
		ContentType: "application/json; charset=utf-8",
	}}
	h := newInventoryHandler(newProxyNodes(), client)
	path := "/api/v1/containers/web-1?confirm=web-1&force=1&remove_volumes=1"
	rec := doAgentWriteAs(t, h, "alice", http.MethodDelete, path, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if client.req.Path != "/v1/containers/web-1" ||
		client.req.RawQuery != "confirm=web-1&force=1&remove_volumes=1" {
		t.Fatalf("request = %s?%s", client.req.Path, client.req.RawQuery)
	}
	if ap := client.req.Approval; ap == nil || ap.Tool != "docker.container.remove" ||
		ap.Risk != bff.ApprovalRiskDestructive {
		t.Fatalf("approval = %+v", ap)
	}
}
