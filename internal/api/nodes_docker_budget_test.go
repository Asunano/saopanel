package api

// Per-route BFF budgets (audit D2/D3) and the bulk-cleanup routes (P4a-7e).
// The budget tests compare the forwarded ProxyRequest.Timeout, which is the only
// place the 5s default can be replaced; the slow test proves a 5.3s answer is
// still forwarded instead of becoming upstream_timeout.

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"saopanel/internal/bff"
	"saopanel/internal/dockerctl"
	"saopanel/pkg/protocol"
)

func TestAgentComposeWriteTimeouts(t *testing.T) {
	cases := []struct {
		name, method, path, body string
	}{
		{"save", http.MethodPut, "/api/v1/compose/shop", `{"yaml":"services:\n  web:\n    image: nginx:alpine\n"}`},
		{"apply", http.MethodPost, "/api/v1/compose/shop/apply", ""},
		{"up", http.MethodPost, "/api/v1/compose/shop/up?confirm=shop", ""},
		{"down", http.MethodPost, "/api/v1/compose/shop/down?confirm=shop", ""},
		{"remove", http.MethodDelete, "/api/v1/compose/shop?confirm=shop", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := &proxyBFF{resp: bff.Response{Status: http.StatusOK}}
			h := newInventoryHandler(newProxyNodes(), client)
			rec := doAgentWriteAs(t, h, "alice", tc.method, tc.path, tc.body)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
			}
			if client.req.Timeout != agentComposeWriteTimeout {
				t.Fatalf("timeout = %s, want %s", client.req.Timeout, agentComposeWriteTimeout)
			}
			if client.req.Timeout <= bff.DefaultTimeout {
				t.Fatalf("timeout = %s must outlast the %s default",
					client.req.Timeout, bff.DefaultTimeout)
			}
		})
	}
}

// TestAgentComposeSavePullTimeout covers the save body that asks for a pull:
// the agent runs `compose pull` before `up -d` and bounds that pair with
// compose.pull's six minutes, so the panel budget follows the body. The bytes
// are still forwarded untouched, because the approval hash binds them.
func TestAgentComposeSavePullTimeout(t *testing.T) {
	yaml := `{"yaml":"services:\n  web:\n    image: nginx:alpine\n"`
	pull := dockerctl.Timeout(protocol.DockerActionComposePull) + dockerAgentWriteMargin
	cases := []struct {
		name, body string
		want       time.Duration
	}{
		{"pull", yaml + `,"pull":true}`, pull},
		{"no pull", yaml + `}`, agentComposeWriteTimeout},
		{"pull false", yaml + `,"pull":false}`, agentComposeWriteTimeout},
		{"save only", yaml + `,"pull":true,"up":false}`, pull},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := &proxyBFF{resp: bff.Response{Status: http.StatusOK}}
			h := newInventoryHandler(newProxyNodes(), client)
			rec := doAgentWriteAs(t, h, "alice", http.MethodPut, "/api/v1/compose/shop", tc.body)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
			}
			if client.req.Timeout != tc.want {
				t.Fatalf("timeout = %s, want %s", client.req.Timeout, tc.want)
			}
			if string(client.req.BodyBytes) != tc.body {
				t.Fatalf("body bytes = %q, want %q", client.req.BodyBytes, tc.body)
			}
		})
	}
	if pull != 6*time.Minute+5*time.Second {
		t.Fatalf("save+pull budget = %s, want 6m5s", pull)
	}
}

func TestAgentDockerImageWriteTimeouts(t *testing.T) {
	cases := []struct {
		name, method, path, body string
		want                     time.Duration
	}{
		{"save", http.MethodPost, "/api/v1/images/save",
			`{"reference":"nginx:1.27"}`, agentDockerImageSaveTimeout},
		{"remove", http.MethodDelete, "/api/v1/images/sha256:abc?confirm=sha256:abc", "",
			agentDockerImageRemoveTimeout},
		{"prune", http.MethodPost, "/api/v1/images/prune?confirm=prune", "",
			agentDockerImagePruneTimeout},
		{"tag", http.MethodPost, "/api/v1/images/tag",
			`{"source":"nginx:1.27","target":"local/app:1"}`, agentDockerImageTagTimeout},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := &proxyBFF{resp: bff.Response{Status: http.StatusOK}}
			h := newInventoryHandler(newProxyNodes(), client)
			rec := doAgentWriteAs(t, h, "alice", tc.method, tc.path, tc.body)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
			}
			if client.req.Timeout != tc.want {
				t.Fatalf("timeout = %s, want %s", client.req.Timeout, tc.want)
			}
			if tc.want <= bff.DefaultTimeout {
				t.Fatalf("timeout = %s must outlast the default", tc.want)
			}
		})
	}
}

// TestAgentDockerReadTimeouts pins the read budgets: a log snapshot and a stats
// sample outlast the agent's 30s, every other Docker read outlasts the agent's
// 20s action context, and a read outside Docker keeps the 5s default.
func TestAgentDockerReadTimeouts(t *testing.T) {
	cases := []struct {
		path string
		want time.Duration
	}{
		{"/api/v1/containers/web/logs?tail=200", 35 * time.Second},
		{"/api/v1/containers/web/stats", 35 * time.Second},
		{"/api/v1/compose/shop/logs?tail=200", 35 * time.Second},
		{"/api/v1/containers", dockerReadTimeout},
		{"/api/v1/containers/web", dockerReadTimeout},
		{"/api/v1/images", dockerReadTimeout},
		{"/api/v1/networks", dockerReadTimeout},
		{"/api/v1/volumes", dockerReadTimeout},
		{"/api/v1/compose", dockerReadTimeout},
		{"/api/v1/docker/host", dockerReadTimeout},
		{"/api/v1/docker/stats?ids=abc", 12 * time.Second},
		{"/api/v1/files/roots", 0},
	}
	for _, tc := range cases {
		client := &proxyBFF{resp: bff.Response{Status: http.StatusOK,
			Body: []byte(`{"ok":true,"data":{}}`)}}
		h := newInventoryHandler(newProxyNodes(), client)
		rec := doProxy(t, h, http.MethodGet, tc.path, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s = %d (%s)", tc.path, rec.Code, rec.Body)
		}
		if client.req.Timeout != tc.want {
			t.Fatalf("%s timeout = %s, want %s", tc.path, client.req.Timeout, tc.want)
		}
	}
	if dockerReadTimeout <= 20*time.Second {
		t.Fatalf("docker read budget = %s, must outlast the agent's 20s action context",
			dockerReadTimeout)
	}
}

// TestAgentComposeSaveOutlivesDefaultBudget reproduces audit D2: the agent needs
// longer than 5s (a real first `up -d` took 6.84s) and the panel must forward its
// answer instead of a 504.
func TestAgentComposeSaveOutlivesDefaultBudget(t *testing.T) {
	if testing.Short() {
		t.Skip("waits out the 5s BFF default budget")
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(bff.DefaultTimeout + 300*time.Millisecond)
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_, _ = w.Write([]byte(`{"ok":true,"data":{"project":"shop","started":true}}`))
	}))
	defer srv.Close()
	client, _ := newSignedWriteClient(t)
	nodes := newProxyNodes()
	nodes.addrs = map[string]string{"n1": srv.URL}
	h := New(Options{
		Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
		Nodes:   nodes,
		BFF:     client,
		Docker:  &DockerPolicy{Enabled: true, AllowAll: true},
		DevMode: true,
	})
	start := time.Now()
	body := `{"yaml":"services:\n  web:\n    image: nginx:alpine\n"}`
	rec := doAgentWriteAs(t, h, "alice", http.MethodPut, "/api/v1/compose/shop", body)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d (%s); a 504 means the panel budget did not outlast the agent",
			rec.Code, rec.Body.String())
	}
	if elapsed := time.Since(start); elapsed <= bff.DefaultTimeout {
		t.Fatalf("elapsed = %s, the delayed agent did not run past the default budget", elapsed)
	}
}

// TestDockerPruneRoutesForwarding pins the four v1 cleanup routes. The allowlist
// does not apply to volumes/networks/build cache, and a restrictive container
// allowlist refuses the container prune.
func TestDockerPruneRoutesForwarding(t *testing.T) {
	cases := []struct {
		name, path, agentPath, tool, query string
	}{
		{"containers", "/api/v1/containers/prune?confirm=prune",
			"/v1/containers/prune", "docker.container.prune", "confirm=prune"},
		{"volumes", "/api/v1/volumes/prune?confirm=prune&all=1",
			"/v1/volumes/prune", "docker.volume.prune", "confirm=prune&all=1"},
		{"networks", "/api/v1/networks/prune?confirm=prune",
			"/v1/networks/prune", "docker.network.prune", "confirm=prune"},
		{"build-cache", "/api/v1/build-cache/prune?confirm=prune",
			"/v1/build-cache/prune", "docker.build.prune", "confirm=prune"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := &proxyBFF{resp: bff.Response{Status: http.StatusOK,
				Body: []byte(`{"ok":true,"data":{"deleted":[],"space_reclaimed":0}}`)}}
			h := newDockerPolicyHandler(&DockerPolicy{Enabled: true, AllowAll: true}, client)
			rec := doDockerRole(t, h, "admin", http.MethodPost, tc.path, "")
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
			}
			if client.req.Method != http.MethodPost || client.req.Path != tc.agentPath ||
				client.req.RawQuery != tc.query {
				t.Fatalf("request = %s %s?%s", client.req.Method, client.req.Path, client.req.RawQuery)
			}
			if client.req.Timeout != agentDockerPruneTimeout ||
				client.req.Timeout <= bff.DefaultTimeout {
				t.Fatalf("timeout = %s, want %s", client.req.Timeout, agentDockerPruneTimeout)
			}
			ap := client.req.Approval
			if ap == nil || ap.Tool != tc.tool || ap.Risk != bff.ApprovalRiskDestructive {
				t.Fatalf("approval = %+v", ap)
			}
			if len(client.req.BodyBytes) != 0 {
				t.Fatalf("prune carried body %q", client.req.BodyBytes)
			}
		})
	}
}

// TestDockerContainerPruneNeedsAllowAll keeps the container prune from deleting
// containers outside docker.allowed_containers.
func TestDockerContainerPruneNeedsAllowAll(t *testing.T) {
	client := &proxyBFF{resp: bff.Response{Status: http.StatusOK}}
	h := newDockerPolicyHandler(&DockerPolicy{Enabled: true,
		AllowedContainers: []string{"web"}}, client)
	rec := doDockerRole(t, h, "admin", http.MethodPost,
		"/api/v1/containers/prune?confirm=prune", "")
	if rec.Code != http.StatusForbidden || client.calls != 0 {
		t.Fatalf("status=%d calls=%d (%s)", rec.Code, client.calls, rec.Body)
	}
	if code := dockerErrorCode(t, rec); code != "permission_denied" {
		t.Fatalf("code = %q", code)
	}
	// The other three cleanups are not container-scoped and stay available.
	for _, path := range []string{
		"/api/v1/volumes/prune?confirm=prune",
		"/api/v1/networks/prune?confirm=prune",
		"/api/v1/build-cache/prune?confirm=prune",
	} {
		client := &proxyBFF{resp: bff.Response{Status: http.StatusOK}}
		h := newDockerPolicyHandler(&DockerPolicy{Enabled: true,
			AllowedContainers: []string{"web"}}, client)
		if rec := doDockerRole(t, h, "admin", http.MethodPost, path, ""); rec.Code != http.StatusOK {
			t.Fatalf("%s = %d (%s)", path, rec.Code, rec.Body)
		}
	}
}

func TestDockerPruneRoutesRejectNonPost(t *testing.T) {
	for _, path := range []string{
		"/api/v1/containers/prune", "/api/v1/volumes/prune",
		"/api/v1/networks/prune", "/api/v1/build-cache/prune",
	} {
		client := &proxyBFF{resp: bff.Response{Status: http.StatusOK}}
		h := newDockerPolicyHandler(&DockerPolicy{Enabled: true, AllowAll: true}, client)
		rec := doDockerRole(t, h, "admin", http.MethodGet, path, "")
		if rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("%s GET = %d, want 405", path, rec.Code)
		}
	}
}
