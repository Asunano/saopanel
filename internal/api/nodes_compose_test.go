package api

import (
	"net/http"
	"testing"

	"saopanel/internal/bff"
)

// TestAgentComposeReadShapes pins both address shapes for the compose
// collection, one project's file and its logs. The agent owns the projects, so
// the panel forwards the read rather than inspecting anything itself.
func TestAgentComposeReadShapes(t *testing.T) {
	cases := []struct{ path, wantPath, wantQuery string }{
		{"/api/v1/compose", "/v1/compose", ""},
		{"/api/nodes/n1/v1/compose", "/v1/compose", ""},
		{"/api/v1/compose/shop/file", "/v1/compose/shop/file", ""},
		{"/api/nodes/n1/v1/compose/shop/file", "/v1/compose/shop/file", ""},
		{"/api/v1/compose/storage", "/v1/compose/storage", ""},
		{"/api/nodes/n1/v1/compose/storage", "/v1/compose/storage", ""},
		{"/api/v1/compose/shop/logs?tail=200", "/v1/compose/shop/logs", "tail=200"},
		{"/api/nodes/n1/v1/compose/shop/logs?tail=50", "/v1/compose/shop/logs", "tail=50"},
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

// TestAgentComposeSave pins PUT /v1/compose/{project}: docker.compose as a
// write, the path project, and the yaml body forwarded byte for byte because
// the approval hash binds those bytes.
func TestAgentComposeSave(t *testing.T) {
	const body = `{"yaml":"services:\n  web:\n    image: nginx:alpine\n"}`
	cases := []string{
		"/api/v1/compose/shop",
		"/api/nodes/n1/v1/compose/shop",
	}
	for _, path := range cases {
		t.Run(path, func(t *testing.T) {
			client := &proxyBFF{resp: bff.Response{
				Status:      http.StatusOK,
				Body:        []byte(`{"ok":true,"data":{"project":"shop","path":"/x/compose.yaml"}}`),
				ContentType: "application/json; charset=utf-8",
			}}
			h := newInventoryHandler(newProxyNodes(), client)
			rec := doAgentWriteAs(t, h, "alice", http.MethodPut, path, body)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
			}
			if client.req.Method != http.MethodPut || client.req.Path != "/v1/compose/shop" {
				t.Fatalf("request = %s %s", client.req.Method, client.req.Path)
			}
			if got := readProxyBody(t, client); got != body {
				t.Fatalf("body = %q, want %q", got, body)
			}
			ap := client.req.Approval
			if ap == nil || ap.Tool != "docker.compose" ||
				ap.Risk != bff.ApprovalRiskWrite || ap.NodeID != "n1" || ap.Actor != "alice" {
				t.Fatalf("approval = %+v", ap)
			}
			if got := client.req.Header.Get("X-Approval-Token"); got != "" {
				t.Fatalf("browser approval header forwarded: %q", got)
			}
		})
	}
}

// TestAgentComposeApply pins POST /v1/compose/{project}/apply: docker.compose,
// an empty body and the project path.
func TestAgentComposeApply(t *testing.T) {
	for _, path := range []string{
		"/api/v1/compose/shop/apply",
		"/api/nodes/n1/v1/compose/shop/apply",
	} {
		t.Run(path, func(t *testing.T) {
			client := &proxyBFF{resp: bff.Response{
				Status:      http.StatusOK,
				Body:        []byte(`{"ok":true,"data":{"project":"shop"}}`),
				ContentType: "application/json; charset=utf-8",
			}}
			h := newInventoryHandler(newProxyNodes(), client)
			rec := doAgentWriteAs(t, h, "alice", http.MethodPost, path, "")
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
			}
			if client.req.Method != http.MethodPost ||
				client.req.Path != "/v1/compose/shop/apply" {
				t.Fatalf("request = %s %s", client.req.Method, client.req.Path)
			}
			if len(client.req.BodyBytes) != 0 {
				t.Fatalf("body = %q, want empty", client.req.BodyBytes)
			}
			ap := client.req.Approval
			if ap == nil || ap.Tool != "docker.compose" ||
				ap.Risk != bff.ApprovalRiskWrite || ap.NodeID != "n1" || ap.Actor != "alice" {
				t.Fatalf("approval = %+v", ap)
			}
		})
	}
}

// TestAgentComposeUp pins POST /v1/compose/{project}/up?confirm=: docker.compose
// as a write, the project in the path, and the typed confirmation forwarded in
// the query the approval hash covers.
func TestAgentComposeUp(t *testing.T) {
	for _, path := range []string{
		"/api/v1/compose/shop/up?confirm=shop",
		"/api/nodes/n1/v1/compose/shop/up?confirm=shop",
	} {
		t.Run(path, func(t *testing.T) {
			client := &proxyBFF{resp: bff.Response{
				Status:      http.StatusOK,
				Body:        []byte(`{"ok":true,"data":{"project":"shop","action":"compose.up"}}`),
				ContentType: "application/json; charset=utf-8",
			}}
			h := newInventoryHandler(newProxyNodes(), client)
			rec := doAgentWriteAs(t, h, "alice", http.MethodPost, path, "")
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
			}
			if client.req.Method != http.MethodPost ||
				client.req.Path != "/v1/compose/shop/up" {
				t.Fatalf("request = %s %s", client.req.Method, client.req.Path)
			}
			if client.req.RawQuery != "confirm=shop" {
				t.Fatalf("raw query = %q, want confirm=shop", client.req.RawQuery)
			}
			if len(client.req.BodyBytes) != 0 {
				t.Fatalf("body = %q, want empty", client.req.BodyBytes)
			}
			ap := client.req.Approval
			if ap == nil || ap.Tool != "docker.compose" ||
				ap.Risk != bff.ApprovalRiskWrite || ap.NodeID != "n1" || ap.Actor != "alice" {
				t.Fatalf("approval = %+v", ap)
			}
			if got := client.req.Header.Get("X-Approval-Token"); got != "" {
				t.Fatalf("browser approval header forwarded: %q", got)
			}
		})
	}
}

// TestAgentComposeDown pins POST /v1/compose/{project}/down?confirm=:
// destructive, with the project still in the query the approval hash covers and
// no body to carry a removal switch.
func TestAgentComposeDown(t *testing.T) {
	for _, path := range []string{
		"/api/v1/compose/shop/down?confirm=shop",
		"/api/nodes/n1/v1/compose/shop/down?confirm=shop",
	} {
		t.Run(path, func(t *testing.T) {
			client := &proxyBFF{resp: bff.Response{
				Status:      http.StatusOK,
				Body:        []byte(`{"ok":true,"data":{"project":"shop","action":"compose.down"}}`),
				ContentType: "application/json; charset=utf-8",
			}}
			h := newInventoryHandler(newProxyNodes(), client)
			rec := doAgentWriteAs(t, h, "alice", http.MethodPost, path, "")
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
			}
			if client.req.Method != http.MethodPost ||
				client.req.Path != "/v1/compose/shop/down" {
				t.Fatalf("request = %s %s", client.req.Method, client.req.Path)
			}
			if client.req.RawQuery != "confirm=shop" {
				t.Fatalf("raw query = %q, want confirm=shop", client.req.RawQuery)
			}
			if len(client.req.BodyBytes) != 0 {
				t.Fatalf("body = %q, want empty", client.req.BodyBytes)
			}
			ap := client.req.Approval
			if ap == nil || ap.Tool != "docker.compose.down" ||
				ap.Risk != bff.ApprovalRiskDestructive || ap.NodeID != "n1" ||
				ap.Actor != "alice" {
				t.Fatalf("approval = %+v", ap)
			}
			if got := client.req.Header.Get("X-Approval-Token"); got != "" {
				t.Fatalf("browser approval header forwarded: %q", got)
			}
		})
	}
}

// TestAgentComposeRemove pins DELETE /v1/compose/{project}?confirm=&remove_volumes=:
// docker.compose.remove as destructive, no body, and the query forwarded byte
// for byte because the approval hash covers it.
func TestAgentComposeRemove(t *testing.T) {
	for _, path := range []string{
		"/api/v1/compose/shop?confirm=shop&remove_volumes=1",
		"/api/nodes/n1/v1/compose/shop?confirm=shop&remove_volumes=1",
	} {
		t.Run(path, func(t *testing.T) {
			client := &proxyBFF{resp: bff.Response{
				Status:      http.StatusOK,
				Body:        []byte(`{"ok":true,"data":{"project":"shop","removed":true}}`),
				ContentType: "application/json; charset=utf-8",
			}}
			h := newInventoryHandler(newProxyNodes(), client)
			rec := doAgentWriteAs(t, h, "alice", http.MethodDelete, path, "")
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
			}
			if client.req.Method != http.MethodDelete || client.req.Path != "/v1/compose/shop" {
				t.Fatalf("request = %s %s", client.req.Method, client.req.Path)
			}
			if client.req.RawQuery != "confirm=shop&remove_volumes=1" {
				t.Fatalf("raw query = %q", client.req.RawQuery)
			}
			if len(client.req.BodyBytes) != 0 {
				t.Fatalf("body = %q, want empty", client.req.BodyBytes)
			}
			ap := client.req.Approval
			if ap == nil || ap.Tool != "docker.compose.remove" ||
				ap.Risk != bff.ApprovalRiskDestructive || ap.NodeID != "n1" ||
				ap.Actor != "alice" {
				t.Fatalf("approval = %+v", ap)
			}
			if got := client.req.Header.Get("X-Approval-Token"); got != "" {
				t.Fatalf("browser approval header forwarded: %q", got)
			}
		})
	}
}

// TestAgentComposeWriteHeaders keeps the write path on the same whitelist as
// the reads: the panel's cookie, origin and the browser's own approval token
// never cross to the agent, while the YAML's Content-Type does.
func TestAgentComposeWriteHeaders(t *testing.T) {
	client := &proxyBFF{resp: bff.Response{
		Status:      http.StatusOK,
		Body:        []byte(`{"ok":true,"data":{}}`),
		ContentType: "application/json; charset=utf-8",
	}}
	h := newInventoryHandler(newProxyNodes(), client)
	rec := doAgentWrite(t, h, http.MethodPut, "/api/v1/compose/shop", `{"yaml":"services: {}"}`,
		map[string]string{
			"Content-Type":     "application/json",
			"Cookie":           "saopanel_session=secret",
			"Origin":           "https://panel.example",
			"X-Approval-Token": "browser-token",
		})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if got := client.req.Header.Get("Content-Type"); got != "application/json" {
		t.Fatalf("content-type = %q", got)
	}
	for _, name := range []string{"Cookie", "Origin", "X-Approval-Token"} {
		if v := client.req.Header.Get(name); v != "" {
			t.Fatalf("%s forwarded to the agent: %q", name, v)
		}
	}
	if ap := client.req.Approval; ap == nil || ap.Tool != "docker.compose" ||
		ap.NodeID != "n1" || ap.Actor == "" {
		t.Fatalf("approval = %+v", ap)
	}
}

// TestAgentComposeWriteRejects is the exact-route guard: an unknown method or
// path under the compose domain must never become a buffered read or an
// approval for a different action.
func TestAgentComposeWriteRejects(t *testing.T) {
	cases := []struct{ method, path string }{
		{http.MethodPost, "/api/v1/compose"},               // collection has no write
		{http.MethodPatch, "/api/v1/compose/shop"},         // the project takes PUT (save) or DELETE (remove)
		{http.MethodPost, "/api/v1/compose/shop"},          // project alone has no POST
		{http.MethodDelete, "/api/v1/compose/shop/remove"}, // remove is the project itself, not a verb
		{http.MethodPut, "/api/v1/compose/shop/apply"},     // apply is POST
		{http.MethodPut, "/api/v1/compose/shop/file"},      // file is a read
		{http.MethodPut, "/api/v1/compose/shop/up"},        // up is POST
		{http.MethodPut, "/api/v1/compose/shop/down"},      // down is POST
		{http.MethodPost, "/api/v1/compose/shop/up/0"},     // no extra segment
		{http.MethodPost, "/api/v1/compose/shop/down/0"},   // no extra segment
		{http.MethodPost, "/api/v1/compose/shop/down/"},    // no trailing slash
		{http.MethodDelete, "/api/v1/compose/shop/down"},   // down is POST
		{http.MethodPost, "/api/v1/compose//shop/down"},    // empty segment
		{http.MethodPost, "/api/v1/compose/%2E%2E/down"},   // dot segment
		{http.MethodPost, "/api/v1/compose/%2E/down"},      // dot segment
		{http.MethodPut, "/api/v1/compose/%2E%2E"},         // escaped dot project
		{http.MethodPost, "/api/v1/compose/shop%2F1/down"}, // escaped slash project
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

// TestAgentComposeProject covers the one-segment rule directly: a percent-
// escaped slash is not a project, and a dot segment is refused even when it
// arrived escaped.
func TestAgentComposeProject(t *testing.T) {
	cases := []struct {
		segment string
		escaped bool
		want    string
		ok      bool
	}{
		{"shop", false, "shop", true},
		{"shop%2D1", true, "shop-1", true},
		{"Shop_1.2", false, "Shop_1.2", true},
		{"a b", false, "a b", true}, // the agent's docker_compose_invalid decides
		{"", false, "", false},
		{".", false, "", false},
		{"..", false, "", false},
		{"%2E%2E", true, "", false},
		{"shop%2F1", true, "", false},
		{"shop\\1", false, "", false},
		{"shop?v=1", false, "", false},
		{"%", false, "%", true},
		{"%ZZ", true, "", false},
	}
	for _, tc := range cases {
		t.Run(tc.segment, func(t *testing.T) {
			got, ok := agentComposeProject(tc.segment, tc.escaped)
			if ok != tc.ok || got != tc.want {
				t.Fatalf("agentComposeProject(%q, %v) = %q, %v; want %q, %v",
					tc.segment, tc.escaped, got, ok, tc.want, tc.ok)
			}
		})
	}
}

// TestAgentComposeNoHomeNode keeps the /api/v1 shape fail-closed: without a
// home node the panel cannot know which node's Compose is meant, so it answers
// 409 before reaching the BFF.
func TestAgentComposeNoHomeNode(t *testing.T) {
	nodes := proxyNodes{inventoryTestNodes: newInventoryNode()}
	cases := []struct{ method, path, body string }{
		{http.MethodGet, "/api/v1/compose", ""},
		{http.MethodGet, "/api/v1/compose/shop/file", ""},
		{http.MethodGet, "/api/v1/compose/shop/logs?tail=10", ""},
		{http.MethodPut, "/api/v1/compose/shop", `{"yaml":"services: {}"}`},
		{http.MethodPost, "/api/v1/compose/shop/apply", ""},
		{http.MethodPost, "/api/v1/compose/shop/up?confirm=shop", ""},
		{http.MethodPost, "/api/v1/compose/shop/down?confirm=shop", ""},
		{http.MethodDelete, "/api/v1/compose/shop?confirm=shop", ""},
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
