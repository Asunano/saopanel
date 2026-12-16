package api

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"saopanel/internal/bff"
	"saopanel/pkg/approvaltoken"
)

// TestAgentDockerImageReadShapes pins both address shapes for the image,
// network and volume reads. The agent owns the daemon, so the panel forwards
// the read rather than inspecting anything itself.
func TestAgentDockerImageReadShapes(t *testing.T) {
	cases := []struct{ path, wantPath, wantQuery string }{
		{"/api/v1/images", "/v1/images", ""},
		{"/api/nodes/n1/v1/images?query=nginx", "/v1/images", "query=nginx"},
		{"/api/v1/networks", "/v1/networks", ""},
		{"/api/nodes/n1/v1/networks?query=bridge", "/v1/networks", "query=bridge"},
		{"/api/v1/volumes", "/v1/volumes", ""},
		{"/api/nodes/n1/v1/volumes?query=data", "/v1/volumes", "query=data"},
	}
	for _, tc := range cases {
		t.Run(tc.path, func(t *testing.T) {
			client := &proxyBFF{resp: bff.Response{
				Status:      http.StatusOK,
				Body:        []byte(`{"ok":true,"data":{"count":0}}`),
				ContentType: "application/json; charset=utf-8",
			}}
			h := newInventoryHandler(newProxyNodes(), client)
			rec := doAgentWrite(t, h, http.MethodGet, tc.path, "", map[string]string{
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
			for _, name := range []string{"Cookie", "Origin", "X-Approval-Token"} {
				if v := client.req.Header.Get(name); v != "" {
					t.Fatalf("%s forwarded to the agent: %q", name, v)
				}
			}
		})
	}
}

// TestAgentDockerImagePull pins the one write-class image mutation: exact POST,
// docker.image.pull as a write, and the JSON body forwarded byte for byte
// because the approval hash binds those bytes.
func TestAgentDockerImagePull(t *testing.T) {
	client := &proxyBFF{resp: bff.Response{
		Status:      http.StatusOK,
		Body:        []byte(`{"ok":true,"data":{"reference":"nginx:1.27"}}`),
		ContentType: "application/json; charset=utf-8",
	}}
	h := newInventoryHandler(newProxyNodes(), client)
	body := `{"reference":"nginx:1.27"}`
	rec := doAgentWriteAs(t, h, "alice", http.MethodPost, "/api/v1/images/pull", body)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if client.req.Method != http.MethodPost || client.req.Path != "/v1/images/pull" {
		t.Fatalf("request = %s %s", client.req.Method, client.req.Path)
	}
	if got := string(client.req.BodyBytes); got != body {
		t.Fatalf("body bytes = %q, want %q", got, body)
	}
	ap := client.req.Approval
	if ap == nil || ap.Tool != "docker.image.pull" || ap.Risk != bff.ApprovalRiskWrite ||
		ap.NodeID != "n1" || ap.Actor != "alice" {
		t.Fatalf("approval = %+v", ap)
	}
	if got := client.req.Header.Get("X-Approval-Token"); got != "" {
		t.Fatalf("browser approval header forwarded: %q", got)
	}
	// The agent runs the pull inline and downloads layers, so this write names
	// a longer budget than the 5s read default.
	if client.req.Timeout != agentDockerImagePullTimeout {
		t.Fatalf("timeout = %s, want %s", client.req.Timeout, agentDockerImagePullTimeout)
	}
	if agentDockerImagePullTimeout != 2*time.Minute {
		t.Fatalf("pull budget = %s, want 2m", agentDockerImagePullTimeout)
	}

	// The node-shaped address resolves the same route.
	rec = doAgentWriteAs(t, h, "alice", http.MethodPost,
		"/api/nodes/n1/v1/images/pull", body)
	if rec.Code != http.StatusOK || client.req.Path != "/v1/images/pull" {
		t.Fatalf("node shape = %d %q", rec.Code, client.req.Path)
	}
}

// TestAgentDockerImageRemove pins the destructive item route, including a
// reference that arrived as one escaped segment: the panel decodes it once and
// hands the agent the repository name it can resolve, while confirm and force
// stay byte for byte in the query.
func TestAgentDockerImageRemove(t *testing.T) {
	cases := []struct{ path, wantPath, wantQuery string }{
		{"/api/v1/images/sha256:abc?confirm=sha256:abc",
			"/v1/images/sha256:abc", "confirm=sha256:abc"},
		{"/api/v1/images/nginx%2Fapp%3A1.27?confirm=nginx%2Fapp%3A1.27&force=1",
			"/v1/images/nginx/app:1.27", "confirm=nginx%2Fapp%3A1.27&force=1"},
		{"/api/nodes/n1/v1/images/nginx/app:1.27?confirm=nginx/app:1.27",
			"/v1/images/nginx/app:1.27", "confirm=nginx/app:1.27"},
	}
	for _, tc := range cases {
		t.Run(tc.path, func(t *testing.T) {
			client := &proxyBFF{resp: bff.Response{
				Status:      http.StatusOK,
				Body:        []byte(`{"ok":true,"data":{"reference":"nginx:1.27","deleted":[]}}`),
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
			if ap == nil || ap.Tool != "docker.image.remove" ||
				ap.Risk != bff.ApprovalRiskDestructive || ap.NodeID != "n1" ||
				ap.Actor != "alice" {
				t.Fatalf("approval = %+v", ap)
			}
			if client.req.BodyBytes != nil && len(client.req.BodyBytes) != 0 {
				t.Fatalf("delete carried body %q", client.req.BodyBytes)
			}
		})
	}
}

// TestAgentDockerImagePrune pins the fixed-literal destructive route: POST with
// no body, docker.image.prune, and confirm/all forwarded for the agent to check
// (all=1 is the agent's docker_unsupported, not a panel policy).
func TestAgentDockerImagePrune(t *testing.T) {
	cases := []struct{ path, wantQuery string }{
		{"/api/v1/images/prune?confirm=prune&all=", "confirm=prune&all="},
		{"/api/nodes/n1/v1/images/prune?confirm=prune&all=1", "confirm=prune&all=1"},
	}
	for _, tc := range cases {
		t.Run(tc.path, func(t *testing.T) {
			client := &proxyBFF{resp: bff.Response{
				Status:      http.StatusOK,
				Body:        []byte(`{"ok":true,"data":{"deleted":[],"space_reclaimed":0}}`),
				ContentType: "application/json; charset=utf-8",
			}}
			h := newInventoryHandler(newProxyNodes(), client)
			rec := doAgentWriteAs(t, h, "alice", http.MethodPost, tc.path, "")
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
			}
			if client.req.Method != http.MethodPost || client.req.Path != "/v1/images/prune" {
				t.Fatalf("request = %s %s", client.req.Method, client.req.Path)
			}
			if client.req.RawQuery != tc.wantQuery {
				t.Fatalf("raw query = %q, want %q", client.req.RawQuery, tc.wantQuery)
			}
			ap := client.req.Approval
			if ap == nil || ap.Tool != "docker.image.prune" ||
				ap.Risk != bff.ApprovalRiskDestructive || ap.Actor != "alice" {
				t.Fatalf("approval = %+v", ap)
			}
			if len(client.req.BodyBytes) != 0 {
				t.Fatalf("prune carried body %q", client.req.BodyBytes)
			}
			// Prune is a daemon call with a 90s agent budget; the panel must
			// outlast it instead of answering 504 at the 5s default.
			if client.req.Timeout != agentDockerImagePruneTimeout {
				t.Fatalf("prune timeout = %s, want %s",
					client.req.Timeout, agentDockerImagePruneTimeout)
			}
		})
	}
}

// TestAgentDockerImageWriteRejects is the exact-route guard: an unknown method
// or path under the image domain must never become a buffered read or an
// approval for a different action. "pull" and "prune" are the agent's action
// words, so they are never removed as references; network and volume writes are
// owned by nodes_docker_objects.go and only their exact shapes pass there.
func TestAgentDockerImageWriteRejects(t *testing.T) {
	cases := []struct{ method, path string }{
		{http.MethodPost, "/api/v1/images"},
		{http.MethodPut, "/api/v1/images/pull"},
		{http.MethodDelete, "/api/v1/images/pull"},
		{http.MethodDelete, "/api/v1/images/prune"},
		{http.MethodPut, "/api/v1/images/prune"},
		{http.MethodPost, "/api/v1/images/nginx:1.27"},
		{http.MethodPatch, "/api/v1/images/nginx:1.27"},
		{http.MethodPost, "/api/v1/images/pull/extra"},
		{http.MethodDelete, "/api/v1/images/"},
		{http.MethodDelete, "/api/v1/images/."},
		{http.MethodDelete, "/api/v1/images/%2E%2E"},
		{http.MethodDelete, "/api/v1/images/nginx//app"},
		{http.MethodDelete, "/api/v1/images/nginx%2F%2E%2E%2Fapp"},
		{http.MethodDelete, "/api/v1/images/nginx%5Capp"},
		{http.MethodPost, "/api/v1/networks/extra"},
		{http.MethodDelete, "/api/v1/volumes/a/b"},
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

// TestAgentDockerImageRef covers the one-segment rule directly. A percent-
// escaped slash stays inside the reference (a registry repository name may
// contain one), while a dot segment or a backslash is refused even when it
// arrived escaped.
func TestAgentDockerImageRef(t *testing.T) {
	cases := []struct {
		segment string
		escaped bool
		ref     string
		ok      bool
	}{
		{"nginx:1.27", false, "nginx:1.27", true},
		{"nginx%2Fapp%3A1.27", true, "nginx/app:1.27", true},
		{"nginx/app:1.27", false, "nginx/app:1.27", true},
		{"sha256:abc", false, "sha256:abc", true},
		{"", false, "", false},
		{" ", false, "", false},
		{".", false, "", false},
		{"..", false, "", false},
		{"%2E%2E", true, "", false},
		{"nginx//app", false, "", false},
		{"nginx/./app", false, "", false},
		{"nginx/../app", false, "", false},
		{"nginx%2F..%2Fapp", true, "", false},
		{"nginx\\app", false, "", false},
		{"nginx%5Capp", true, "", false},
		{"%ZZ", true, "", false},
	}
	for _, tc := range cases {
		t.Run(tc.segment, func(t *testing.T) {
			ref, ok := agentDockerImageRef(tc.segment, tc.escaped)
			if ok != tc.ok || ref != tc.ref {
				t.Fatalf("agentDockerImageRef(%q, %v) = %q, %v; want %q, %v",
					tc.segment, tc.escaped, ref, ok, tc.ref, tc.ok)
			}
		})
	}
}

// TestAgentDockerImageNoHomeNode keeps the /api/v1 shape fail-closed: without a
// home node the panel cannot know which node's Docker is meant, so it answers
// 409 before reaching the BFF.
func TestAgentDockerImageNoHomeNode(t *testing.T) {
	nodes := proxyNodes{inventoryTestNodes: newInventoryNode()}
	cases := []struct{ method, path, body string }{
		{http.MethodGet, "/api/v1/images", ""},
		{http.MethodGet, "/api/v1/networks?query=bridge", ""},
		{http.MethodGet, "/api/v1/volumes", ""},
		{http.MethodPost, "/api/v1/images/pull", `{"reference":"nginx:1.27"}`},
		{http.MethodDelete, "/api/v1/images/nginx%2Fapp?confirm=nginx%2Fapp", ""},
		{http.MethodPost, "/api/v1/images/prune?confirm=prune", ""},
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

// TestAgentDockerImageRemoveEndToEnd runs the real BFF client against a loopback
// agent double: a reference the browser sent as one %2F segment reaches the
// agent decoded into the repository path it can resolve, confirm/force stay in
// the query, and the signed approval binds that exact target. This is the
// cross-hop case the front end's encodeURIComponent produces for every
// registry-qualified reference.
func TestAgentDockerImageRemoveEndToEnd(t *testing.T) {
	var got agentWriteSeen
	srv := httptest.NewServer(captureAgentWrite(&got))
	defer srv.Close()

	client, key := newSignedWriteClient(t)
	nodes := newProxyNodes()
	nodes.addrs = map[string]string{"n1": srv.URL}
	h := newInventoryHandler(nodes, client)

	rec := doAgentWriteAs(t, h, "alice", http.MethodDelete,
		"/api/v1/images/nginx%2Fapp%3A1.27?confirm=nginx%2Fapp%3A1.27&force=1", "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if got.method != http.MethodDelete || got.path != "/v1/images/nginx/app:1.27" ||
		got.query != "confirm=nginx%2Fapp%3A1.27&force=1" || got.body != "" {
		t.Fatalf("agent saw %s %s?%s body %q", got.method, got.path, got.query, got.body)
	}
	if got.cookie != "" {
		t.Fatalf("panel cookie leaked: %q", got.cookie)
	}
	claims, err := approvaltoken.ParseVerify(key.PublicKey(), got.approval, time.Now())
	if err != nil {
		t.Fatalf("verify approval: %v", err)
	}
	want := approvaltoken.ArgsHash(http.MethodDelete,
		"/v1/images/nginx/app:1.27?confirm=nginx%2Fapp%3A1.27&force=1", []byte{})
	if claims.Tool != "docker.image.remove" || claims.Risk != bff.ApprovalRiskDestructive ||
		claims.NodeID != "n1" || claims.Actor != "alice" || claims.ArgsHash != want {
		t.Fatalf("claims = %+v, want hash %q", claims, want)
	}
}
