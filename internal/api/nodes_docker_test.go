package api

import (
	"net/http"
	"strings"
	"testing"

	"saopanel/internal/bff"
)

// TestAgentDockerReadShapes pins both address shapes for the Docker status and
// the container surface. The agent owns the daemon, so the panel forwards the
// read rather than inspecting anything itself.
func TestAgentDockerReadShapes(t *testing.T) {
	cases := []struct{ path, wantPath, wantQuery string }{
		{"/api/v1/docker/status", "/v1/docker/status", ""},
		{"/api/nodes/n1/v1/docker/status", "/v1/docker/status", ""},
		{"/api/v1/containers?all=1&query=web&state=running&limit=25&offset=0",
			"/v1/containers", "all=1&query=web&state=running&limit=25&offset=0"},
		{"/api/nodes/n1/v1/containers", "/v1/containers", ""},
		{"/api/nodes/n1/v1/containers/web-1", "/v1/containers/web-1", ""},
		{"/api/v1/containers/web-1/logs?tail=200", "/v1/containers/web-1/logs", "tail=200"},
		{"/api/v1/containers/web-1/stats", "/v1/containers/web-1/stats", ""},
	}
	for _, tc := range cases {
		t.Run(tc.path, func(t *testing.T) {
			client := &proxyBFF{resp: bff.Response{
				Status:      http.StatusOK,
				Body:        []byte(`{"ok":true,"data":{}}`),
				ContentType: "application/json; charset=utf-8",
			}}
			h := newInventoryHandler(newProxyNodes(), client)
			rec := doProxy(t, h, http.MethodGet, tc.path, map[string]string{
				"Cookie":           "saopanel_session=secret",
				"Origin":           "https://panel.example",
				"X-Approval-Token": "browser-token",
			})
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
			}
			if client.calls != 1 || client.req.Path != tc.wantPath {
				t.Fatalf("path = %q calls = %d, want %q", client.req.Path, client.calls, tc.wantPath)
			}
			if client.req.RawQuery != tc.wantQuery {
				t.Fatalf("raw query = %q, want %q", client.req.RawQuery, tc.wantQuery)
			}
			if client.req.Approval != nil {
				t.Fatalf("read carried approval %+v", client.req.Approval)
			}
			if client.req.Header.Get("X-Approval-Token") != "" {
				t.Fatal("read forwarded the browser approval header")
			}
			for _, name := range []string{"Cookie", "Origin"} {
				if v := client.req.Header.Get(name); v != "" {
					t.Fatalf("%s forwarded to the agent: %q", name, v)
				}
			}
		})
	}
}

// TestAgentDockerContainerActions pins start/stop/restart and rename: exact
// POST routes, docker.container as a write, and the rename body forwarded byte
// for byte because the approval hash binds those bytes. A rename resolves the
// container first, because the app-store labels decide whether it may be
// renamed at all; the other three go straight through.
func TestAgentDockerContainerActions(t *testing.T) {
	cases := []struct {
		path, action, body string
	}{
		{"/api/nodes/n1/v1/containers/web-1/start", "start", ""},
		{"/api/v1/containers/web-1/stop", "stop", ""},
		{"/api/v1/containers/web-1/restart", "restart", ""},
		{"/api/v1/containers/web-1/rename", "rename", `{"name":"web-2"}`},
	}
	for _, tc := range cases {
		t.Run(tc.action, func(t *testing.T) {
			client := &ticketBFF{replies: map[string]bff.Response{
				"/v1/containers/web-1": {Status: http.StatusOK,
					Body: []byte(`{"ok":true,"data":{"name":"web-1","state":"running"}}`)},
				"/v1/containers/web-1/" + tc.action: {Status: http.StatusOK,
					Body: []byte(`{"ok":true,"data":{"id":"web-1","action":"` + tc.action + `"}}`)},
			}}
			h := newInventoryHandler(newProxyNodes(), client)
			rec := doAgentWriteAs(t, h, "alice", http.MethodPost, tc.path, tc.body)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
			}
			want := 1
			if tc.action == "rename" {
				want = 2
			}
			if len(client.requests) != want {
				t.Fatalf("bff calls = %v, want %d", client.paths(), want)
			}
			req := client.requests[len(client.requests)-1]
			if req.Method != http.MethodPost ||
				req.Path != "/v1/containers/web-1/"+tc.action {
				t.Fatalf("request = %s %s", req.Method, req.Path)
			}
			if got := string(req.BodyBytes); got != tc.body {
				t.Fatalf("body bytes = %q, want %q", got, tc.body)
			}
			ap := req.Approval
			if ap == nil || ap.Tool != "docker.container" ||
				ap.Risk != bff.ApprovalRiskWrite || ap.NodeID != "n1" || ap.Actor != "alice" {
				t.Fatalf("approval = %+v", ap)
			}
			if got := req.Header.Get("X-Approval-Token"); got != "" {
				t.Fatalf("browser approval header forwarded: %q", got)
			}
		})
	}
}

// TestAgentDockerContainerCreate pins the collection POST in both address
// shapes: the body is the agent's DockerCreateSpec forwarded byte for byte
// (the approval hash binds it), the tool is docker.container as a write, and the
// agent's 201 passes through instead of being flattened to 200.
func TestAgentDockerContainerCreate(t *testing.T) {
	body := `{"image":"nginx:alpine","name":"web-1","ports":["8080:80"],` +
		`"env":["TZ=UTC"],"binds":["appdata:/data"],"restart":"unless-stopped","cmd":["nginx"]}`
	wantBody := `{"ok":true,"data":{"id":"c_new","name":"web-1","image":"nginx:alpine","started":true}}`
	for _, path := range []string{"/api/v1/containers", "/api/nodes/n1/v1/containers"} {
		t.Run(path, func(t *testing.T) {
			client := &proxyBFF{resp: bff.Response{
				Status:      http.StatusCreated,
				Body:        []byte(wantBody),
				ContentType: "application/json; charset=utf-8",
			}}
			h := newInventoryHandler(newProxyNodes(), client)
			rec := doAgentWriteAs(t, h, "alice", http.MethodPost, path, body)
			if rec.Code != http.StatusCreated {
				t.Fatalf("status = %d, want 201: %s", rec.Code, rec.Body.String())
			}
			if client.req.Method != http.MethodPost || client.req.Path != "/v1/containers" {
				t.Fatalf("request = %s %s", client.req.Method, client.req.Path)
			}
			if got := string(client.req.BodyBytes); got != body {
				t.Fatalf("body bytes = %q, want %q", got, body)
			}
			ap := client.req.Approval
			if ap == nil || ap.Tool != "docker.container" ||
				ap.Risk != bff.ApprovalRiskWrite || ap.NodeID != "n1" || ap.Actor != "alice" {
				t.Fatalf("approval = %+v", ap)
			}
			if got := client.req.Header.Get("X-Approval-Token"); got != "" {
				t.Fatalf("browser approval header forwarded: %q", got)
			}
			if rec.Body.String() != wantBody {
				t.Fatalf("body = %q", rec.Body.String())
			}
		})
	}
}

// TestAgentDockerCreateBodyLimit keeps the create on the same 4 MiB bound as
// every other proxied write: exactly 4 MiB is forwarded, one byte over is a 413
// here rather than an approval the agent would only reject after buffering it.
func TestAgentDockerCreateBodyLimit(t *testing.T) {
	t.Run("exactly 4 MiB passes", func(t *testing.T) {
		client := &proxyBFF{resp: bff.Response{Status: http.StatusCreated}}
		h := newInventoryHandler(newProxyNodes(), client)
		body := strings.Repeat("x", agentWriteBodyMax)
		rec := doAgentWrite(t, h, http.MethodPost, "/api/v1/containers", body, nil)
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
		rec := doAgentWrite(t, h, http.MethodPost, "/api/v1/containers",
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

// TestAgentDockerContainerRemove pins the destructive route: exact DELETE,
// the confirm and force queries untouched, and an approval the agent can match
// to docker.container.remove.
func TestAgentDockerContainerRemove(t *testing.T) {
	cases := []string{
		"/api/nodes/n1/v1/containers/web-1?confirm=web-1&force=1",
		"/api/v1/containers/web-1?confirm=web-1",
	}
	for _, path := range cases {
		t.Run(path, func(t *testing.T) {
			client := &proxyBFF{resp: bff.Response{
				Status:      http.StatusOK,
				Body:        []byte(`{"ok":true,"data":{"id":"web-1","name":"web-1","removed":true}}`),
				ContentType: "application/json; charset=utf-8",
			}}
			h := newInventoryHandler(newProxyNodes(), client)
			rec := doAgentWriteAs(t, h, "alice", http.MethodDelete, path, "")
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
			}
			if client.req.Method != http.MethodDelete || client.req.Path != "/v1/containers/web-1" {
				t.Fatalf("request = %s %s", client.req.Method, client.req.Path)
			}
			wantQuery := "confirm=web-1"
			if path == cases[0] {
				wantQuery = "confirm=web-1&force=1"
			}
			if client.req.RawQuery != wantQuery {
				t.Fatalf("raw query = %q, want %q", client.req.RawQuery, wantQuery)
			}
			ap := client.req.Approval
			if ap == nil || ap.Tool != "docker.container.remove" ||
				ap.Risk != bff.ApprovalRiskDestructive || ap.NodeID != "n1" ||
				ap.Actor != "alice" {
				t.Fatalf("approval = %+v", ap)
			}
			if client.req.BodyBytes != nil {
				t.Fatalf("delete carried body %q", client.req.BodyBytes)
			}
			if got := client.req.Header.Get("X-Approval-Token"); got != "" {
				t.Fatalf("browser approval header forwarded: %q", got)
			}
			if rec.Body.String() != `{"ok":true,"data":{"id":"web-1","name":"web-1","removed":true}}` {
				t.Fatalf("body = %q", rec.Body.String())
			}
		})
	}
}

// TestAgentDockerWriteRejects is the exact-route guard: an unknown method or
// path under the container domain must never become a buffered read or an
// approval for a different action.
func TestAgentDockerWriteRejects(t *testing.T) {
	cases := []struct{ method, path string }{
		{http.MethodPost, "/api/v1/docker/status"},
		{http.MethodPut, "/api/v1/containers"},
		{http.MethodPost, "/api/v1/containers/"},
		{http.MethodDelete, "/api/v1/containers"},
		{http.MethodPost, "/api/v1/containers/web-1"},
		{http.MethodDelete, "/api/v1/containers/web-1/start"},
		{http.MethodDelete, "/api/v1/containers/web-1/rename"},
		{http.MethodPut, "/api/v1/containers/web-1/start"},
		{http.MethodPatch, "/api/v1/containers/web-1/restart"},
		{http.MethodPost, "/api/v1/containers/web-1/unknown"},
		{http.MethodPost, "/api/v1/containers/web-1/start/"},
		{http.MethodPost, "/api/v1/containers//web-1/start"},
		{http.MethodDelete, "/api/v1/containers/"},
		{http.MethodDelete, "/api/v1/containers/."},
		{http.MethodDelete, "/api/v1/containers/%2E%2E"},
		{http.MethodDelete, "/api/v1/containers/web-1/extra"},
		{http.MethodDelete, "/api/v1/containers/web%2F1"},
		{http.MethodPost, "/api/v1/containers/web%2F1/start"},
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

// TestAgentDockerContainerID covers the one-segment rule directly. A percent-
// escaped slash is not a container name, and a decoded dot segment is refused
// even when it arrived escaped.
func TestAgentDockerContainerID(t *testing.T) {
	cases := []struct {
		segment string
		escaped bool
		id      string
		ok      bool
	}{
		{"web-1", false, "web-1", true},
		{"web%2D1", true, "web-1", true},
		{"web 1", false, "web 1", true},
		{"", false, "", false},
		{".", false, "", false},
		{"..", false, "", false},
		{"%2E%2E", true, "", false},
		{"web%2F1", true, "", false},
		{"web\\1", false, "", false},
		{"a%2F..", true, "", false},
		{"%", false, "%", true},
		{"%ZZ", true, "", false},
	}
	for _, tc := range cases {
		t.Run(tc.segment, func(t *testing.T) {
			id, ok := agentDockerContainerID(tc.segment, tc.escaped)
			if ok != tc.ok || id != tc.id {
				t.Fatalf("agentDockerContainerID(%q, %v) = %q, %v; want %q, %v",
					tc.segment, tc.escaped, id, ok, tc.id, tc.ok)
			}
		})
	}
}

// TestAgentDockerNoHomeNode keeps the /api/v1 shape fail-closed: without a home
// node the panel cannot know which node's Docker is meant, so it answers 409
// before reaching the BFF.
func TestAgentDockerNoHomeNode(t *testing.T) {
	nodes := proxyNodes{inventoryTestNodes: newInventoryNode()}
	cases := []struct{ method, path, body string }{
		{http.MethodGet, "/api/v1/docker/status", ""},
		{http.MethodGet, "/api/v1/containers?all=1", ""},
		{http.MethodGet, "/api/v1/containers/web-1/logs?tail=10", ""},
		{http.MethodPost, "/api/v1/containers", `{"image":"nginx:alpine","name":"web-1"}`},
		{http.MethodPost, "/api/v1/containers/web-1/start", ""},
		{http.MethodPost, "/api/v1/containers/web-1/rename", `{"name":"web-2"}`},
		{http.MethodDelete, "/api/v1/containers/web-1?confirm=web-1", ""},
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
