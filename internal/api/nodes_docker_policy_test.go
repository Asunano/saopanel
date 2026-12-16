package api

// The v1 Docker policy gates (audit D1 and D7). The module owns the policy but
// the UI talks to /api/v1, so these tests pin the panel half: disabled, admin,
// allowlist on reads and writes, and the merged status.

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"saopanel/internal/auth"
	"saopanel/internal/bff"
	"saopanel/pkg/protocol"
)

func newDockerPolicyHandler(policy *DockerPolicy, client InventoryBFF) http.Handler {
	return New(Options{
		Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
		DevMode: true,
		Nodes:   newProxyNodes(),
		BFF:     client,
		Docker:  policy,
	})
}

func doDockerRole(t *testing.T, h http.Handler, role, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if role != "" {
		req = req.WithContext(context.WithValue(req.Context(), userKey{},
			auth.User{Username: "u", Role: role}))
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func dockerErrorCode(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	var env errorEnvelope
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode error: %v (%s)", err, rec.Body)
	}
	return env.Error.Code
}

// TestDockerV1DisabledGatesEverything is audit D1: docker.enabled=false must
// stop reads, writes and the status page on the path the UI uses.
func TestDockerV1DisabledGatesEverything(t *testing.T) {
	client := &proxyBFF{resp: bff.Response{Status: http.StatusOK,
		Body: []byte(`{"ok":true,"data":{}}`)}}
	h := newDockerPolicyHandler(&DockerPolicy{Enabled: false}, client)
	for _, tc := range []struct{ method, path, body string }{
		{http.MethodGet, "/api/v1/containers", ""},
		{http.MethodGet, "/api/v1/containers/web", ""},
		{http.MethodGet, "/api/v1/containers/web/logs?tail=10", ""},
		{http.MethodGet, "/api/v1/images", ""},
		{http.MethodGet, "/api/v1/networks", ""},
		{http.MethodGet, "/api/v1/volumes", ""},
		{http.MethodGet, "/api/v1/compose", ""},
		{http.MethodPost, "/api/v1/containers", `{"image":"nginx:alpine"}`},
		{http.MethodPost, "/api/v1/containers/web/stop", ""},
		{http.MethodPost, "/api/v1/compose/shop/apply", ""},
		{http.MethodPost, "/api/v1/images/prune?confirm=prune", ""},
		{http.MethodPost, "/api/v1/images/pull/start", `{"reference":"alpine:3.20"}`},
		{http.MethodPost, "/api/v1/images/pull/cancel", ""},
		{http.MethodGet, "/api/v1/images/pull/status", ""},
		{http.MethodPost, "/api/v1/images/push", `{"reference":"registry.example.com/team/app:1.0"}`},
		{http.MethodPost, "/api/v1/images/push/cancel", ""},
		{http.MethodGet, "/api/v1/images/push/status", ""},
	} {
		rec := doDockerRole(t, h, "admin", tc.method, tc.path, tc.body)
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("%s %s = %d, want 503 (%s)", tc.method, tc.path, rec.Code, rec.Body)
		}
		if code := dockerErrorCode(t, rec); code != protocol.CodeDockerDisabled {
			t.Fatalf("%s %s code = %q", tc.method, tc.path, code)
		}
	}
	if client.calls != 0 {
		t.Fatalf("disabled Docker reached the agent %d time(s)", client.calls)
	}
	// Host provisioning is the documented exception: a machine without Docker
	// must still be able to read its install status and install it.
	rec := doDockerRole(t, h, "admin", http.MethodGet, "/api/v1/docker/host", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("host read while disabled = %d (%s)", rec.Code, rec.Body)
	}
}

// TestDockerV1ReadsAreAdminOnly is audit D7: viewer and operator sessions get
// 403 for list/inspect/logs/images/compose/host, exactly like the module page.
func TestDockerV1ReadsAreAdminOnly(t *testing.T) {
	policy := &DockerPolicy{Enabled: true, AllowAll: true}
	for _, role := range []string{"viewer", "operator"} {
		for _, path := range []string{
			"/api/v1/containers", "/api/v1/containers/web", "/api/v1/containers/web/logs",
			"/api/v1/images", "/api/v1/networks", "/api/v1/volumes",
			"/api/v1/compose", "/api/v1/docker/host",
			"/api/v1/images/pull/status", "/api/v1/images/push/status",
		} {
			client := &proxyBFF{resp: bff.Response{Status: http.StatusOK,
				Body: []byte(`{"ok":true,"data":{}}`)}}
			h := newDockerPolicyHandler(policy, client)
			rec := doDockerRole(t, h, role, http.MethodGet, path, "")
			if rec.Code != http.StatusForbidden {
				t.Fatalf("%s GET %s = %d, want 403", role, path, rec.Code)
			}
			if client.calls != 0 {
				t.Fatalf("%s GET %s reached the agent", role, path)
			}
		}
	}
}

// TestDockerV1StatusReflectsPolicy is audit D1's status half: the page must see
// enabled=false, not a hard-coded true.
func TestDockerV1StatusReflectsPolicy(t *testing.T) {
	client := &proxyBFF{resp: bff.Response{Status: http.StatusOK,
		Body: []byte(`{"ok":true,"data":{"version":"29.0.0","api_version":"1.45",
			"containers_total":3,"containers_running":2,"images":4,"compose_projects":1,
			"socket":"/var/run/docker.sock"}}`)}}
	h := newDockerPolicyHandler(&DockerPolicy{Enabled: true}, client)
	rec := doDockerRole(t, h, "admin", http.MethodGet, "/api/v1/docker/status", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
	}
	var out struct {
		OK   bool                  `json:"ok"`
		Data protocol.DockerStatus `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if !out.OK || !out.Data.Enabled || !out.Data.Available || out.Data.Version != "29.0.0" ||
		out.Data.ContainersRunning != 2 || out.Data.Socket != "/var/run/docker.sock" {
		t.Fatalf("status payload = %+v", out.Data)
	}
	// The agent bounds its status action at 20s; the panel must outlast it.
	if client.req.Timeout != dockerReadTimeout {
		t.Fatalf("status timeout = %s, want %s", client.req.Timeout, dockerReadTimeout)
	}

	disabled := newDockerPolicyHandler(&DockerPolicy{Enabled: false}, client)
	rec = doDockerRole(t, disabled, "admin", http.MethodGet, "/api/v1/docker/status", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("disabled status = %d", rec.Code)
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Data.Enabled || out.Data.ReasonCode != protocol.CodeDockerDisabled {
		t.Fatalf("disabled payload = %+v", out.Data)
	}
	if client.calls != 1 {
		t.Fatalf("disabled status called the agent %d time(s)", client.calls)
	}
}

// TestDockerV1StatusUnreachableAgent keeps the page explainable: an offline
// agent is data (available=false), not a failed request.
func TestDockerV1StatusUnreachableAgent(t *testing.T) {
	client := &proxyBFF{err: bff.ErrAgentAPIUnavailable}
	h := newDockerPolicyHandler(&DockerPolicy{Enabled: true}, client)
	rec := doDockerRole(t, h, "admin", http.MethodGet, "/api/v1/docker/status", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
	}
	var out struct {
		Data protocol.DockerStatus `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if !out.Data.Enabled || out.Data.Available ||
		out.Data.ReasonCode != protocol.CodeDockerUnavailable {
		t.Fatalf("payload = %+v", out.Data)
	}
}

// TestDockerV1StatusUpstreamTimeoutIsNotUnreachable keeps a slow daemon
// explainable: a timeout is a timeout, not "check the socket".
func TestDockerV1StatusUpstreamTimeoutIsNotUnreachable(t *testing.T) {
	client := &proxyBFF{err: bff.ErrUpstreamTimeout}
	h := newDockerPolicyHandler(&DockerPolicy{Enabled: true}, client)
	rec := doDockerRole(t, h, "admin", http.MethodGet, "/api/v1/docker/status", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
	}
	var out struct {
		Data protocol.DockerStatus `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if !out.Data.Enabled || out.Data.Available ||
		out.Data.ReasonCode != protocol.CodeDockerTimeout {
		t.Fatalf("payload = %+v", out.Data)
	}
}
