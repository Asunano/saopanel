package api

import (
	"io"
	"log/slog"
	"net/http"
	"testing"

	"saopanel/internal/bff"
)

// TestAgentDockerHostService pins POST /v1/docker/host/service: a destructive
// host write that still works while docker.enabled is false, because a stopped
// daemon is exactly when the operator needs it back.
func TestAgentDockerHostService(t *testing.T) {
	body := `{"service_action":"start","confirm":"START DOCKER"}`
	wantBody := `{"ok":true,"data":{"action":"start","service":"docker","previous_running":false,` +
		`"running":true,"verified":true}}`
	for _, path := range []string{
		"/api/v1/docker/host/service",
		"/api/nodes/n1/v1/docker/host/service",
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
			if client.req.Method != http.MethodPost || client.req.Path != "/v1/docker/host/service" {
				t.Fatalf("request = %s %s", client.req.Method, client.req.Path)
			}
			if got := string(client.req.BodyBytes); got != body {
				t.Fatalf("body = %q, want %q", got, body)
			}
			ap := client.req.Approval
			if ap == nil || ap.Tool != "docker.host.service" ||
				ap.Risk != bff.ApprovalRiskDestructive || ap.NodeID != "n1" || ap.Actor != "alice" {
				t.Fatalf("approval = %+v", ap)
			}
			if got := client.req.Header.Get("X-Approval-Token"); got != "" {
				t.Fatalf("browser approval header forwarded: %q", got)
			}
		})
	}
}

// TestAgentDockerHostServiceDisabledModule keeps the install-path exemption:
// starting Docker must not require Docker to be enabled first.
func TestAgentDockerHostServiceDisabledModule(t *testing.T) {
	client := &proxyBFF{resp: bff.Response{
		Status: http.StatusOK, Body: []byte(`{"ok":true,"data":{}}`),
		ContentType: "application/json",
	}}
	h := New(Options{
		Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
		DevMode: true,
		Nodes:   newProxyNodes(),
		BFF:     client,
		Docker:  &DockerPolicy{Enabled: false},
	})
	rec := doAgentWriteAs(t, h, "alice", http.MethodPost,
		"/api/v1/docker/host/service", `{"service_action":"start","confirm":"START DOCKER"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if client.req.Approval == nil || client.req.Approval.Tool != "docker.host.service" {
		t.Fatalf("approval = %+v", client.req.Approval)
	}
}

func TestAgentDockerHostServiceMethod(t *testing.T) {
	for _, method := range []string{http.MethodPut, http.MethodPatch, http.MethodDelete} {
		t.Run(method, func(t *testing.T) {
			client := &proxyBFF{}
			h := newInventoryHandler(newProxyNodes(), client)
			rec := doAgentWrite(t, h, method, "/api/v1/docker/host/service", `{}`, nil)
			if rec.Code != http.StatusMethodNotAllowed {
				t.Fatalf("status = %d, want 405: %s", rec.Code, rec.Body.String())
			}
			if client.calls != 0 {
				t.Fatalf("bff calls = %d", client.calls)
			}
		})
	}
}
