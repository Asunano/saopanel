package api

// P4a-9 BFF tests: the security surface forwards the agent's own routes. A read
// is the generic proxy, a plan/undo/dry-run carries no approval, and the two
// host writes name the tool and risk class the agent's route table expects.

import (
	"net/http"
	"testing"

	"saopanel/internal/bff"
)

// TestAgentSecurityReadShapes pins both address shapes for the firewall read.
// The agent owns ufw, so the panel forwards the inspect rather than running it.
func TestAgentSecurityReadShapes(t *testing.T) {
	cases := []struct{ path, wantPath, wantQuery string }{
		{"/api/v1/security/firewall", "/v1/security/firewall", ""},
		{"/api/nodes/n1/v1/security/firewall", "/v1/security/firewall", ""},
		{"/api/v1/security/firewall?fresh=1", "/v1/security/firewall", "fresh=1"},
		{"/api/v1/security/firewall/changes/fedcba9876543210",
			"/v1/security/firewall/changes/fedcba9876543210", ""},
	}
	for _, tc := range cases {
		t.Run(tc.path, func(t *testing.T) {
			client := &proxyBFF{resp: bff.Response{
				Status:      http.StatusOK,
				Body:        []byte(`{"ok":true,"data":{"available":true}}`),
				ContentType: "application/json; charset=utf-8",
			}}
			h := newInventoryHandler(newProxyNodes(), client)
			rec := doProxy(t, h, http.MethodGet, tc.path, map[string]string{
				"Cookie":           "saopanel_session=secret",
				"Origin":           "https://panel.example",
				"X-Approval-Token": "browser-token",
				"If-None-Match":    `"fw:n1:2"`,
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
			if got := client.req.Header.Get("If-None-Match"); got != `"fw:n1:2"` {
				t.Fatalf("if-none-match = %q", got)
			}
		})
	}
}

// TestAgentSecurityFirewallPlan pins the dry-run: exact POST, body bytes intact
// and no approval, because a plan writes no state and a token spent on it would
// be consumed for nothing.
func TestAgentSecurityFirewallPlan(t *testing.T) {
	body := `{"rule":{"id":"0123456789abcdef","action":"allow","proto":"tcp","port":443,"source":"any"},"guard_ports":[22]}`
	for _, path := range []string{
		"/api/v1/security/firewall/plan",
		"/api/nodes/n1/v1/security/firewall/plan",
	} {
		t.Run(path, func(t *testing.T) {
			client := &proxyBFF{resp: bff.Response{
				Status:      http.StatusOK,
				Body:        []byte(`{"ok":true,"data":{"plan":{"hostname":"host"}}}`),
				ContentType: "application/json; charset=utf-8",
			}}
			h := newInventoryHandler(newProxyNodes(), client)
			rec := doAgentWriteAs(t, h, "alice", http.MethodPost, path, body)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
			}
			if client.req.Method != http.MethodPost ||
				client.req.Path != "/v1/security/firewall/plan" {
				t.Fatalf("request = %s %s", client.req.Method, client.req.Path)
			}
			if got := readProxyBody(t, client); got != body {
				t.Fatalf("body bytes = %q, want %q", got, body)
			}
			if client.req.Approval != nil {
				t.Fatalf("plan carried approval %+v", client.req.Approval)
			}
			if got := client.req.Header.Get("X-Approval-Token"); got != "" {
				t.Fatalf("browser approval header forwarded: %q", got)
			}
		})
	}
}

// TestAgentSecurityFirewallSchedule pins the only firewall write: exact POST,
// security.firewall.apply as a write, and the body the approval hash binds.
func TestAgentSecurityFirewallSchedule(t *testing.T) {
	body := `{"rule":{"id":"0123456789abcdef","action":"deny","proto":"udp","port":53,"source":"any"},"guard_ports":[22]}`
	for _, path := range []string{
		"/api/v1/security/firewall/changes",
		"/api/nodes/n1/v1/security/firewall/changes",
	} {
		t.Run(path, func(t *testing.T) {
			client := &proxyBFF{resp: bff.Response{
				Status:      http.StatusAccepted,
				Body:        []byte(`{"ok":true,"data":{"change":{"change_id":"fedcba9876543210"}}}`),
				ContentType: "application/json; charset=utf-8",
			}}
			h := newInventoryHandler(newProxyNodes(), client)
			rec := doAgentWriteAs(t, h, "alice", http.MethodPost, path, body)
			if rec.Code != http.StatusAccepted {
				t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
			}
			if client.req.Path != "/v1/security/firewall/changes" {
				t.Fatalf("path = %q", client.req.Path)
			}
			ap := client.req.Approval
			if ap == nil || ap.Tool != "security.firewall.apply" ||
				ap.Risk != bff.ApprovalRiskWrite || ap.NodeID != "n1" || ap.Actor != "alice" {
				t.Fatalf("approval = %+v", ap)
			}
			if got := readProxyBody(t, client); got != body {
				t.Fatalf("body bytes = %q, want %q", got, body)
			}
		})
	}
}

// TestAgentSecurityFirewallUndo pins §4.7's stop-loss route: an undo needs no
// token, and a percent-escaped change id is decoded exactly once before the BFF
// re-escapes the path.
func TestAgentSecurityFirewallUndo(t *testing.T) {
	cases := []struct{ path, wantPath string }{
		{"/api/v1/security/firewall/changes/fedcba9876543210/undo",
			"/v1/security/firewall/changes/fedcba9876543210/undo"},
		{"/api/nodes/n1/v1/security/firewall/changes/fedcba9876543210/undo",
			"/v1/security/firewall/changes/fedcba9876543210/undo"},
		{"/api/v1/security/firewall/changes/%66edcba9876543210/undo",
			"/v1/security/firewall/changes/fedcba9876543210/undo"},
	}
	for _, tc := range cases {
		t.Run(tc.path, func(t *testing.T) {
			client := &proxyBFF{resp: bff.Response{
				Status:      http.StatusOK,
				Body:        []byte(`{"ok":true,"data":{"change":{"status":"undone"}}}`),
				ContentType: "application/json; charset=utf-8",
			}}
			h := newInventoryHandler(newProxyNodes(), client)
			rec := doAgentWriteAs(t, h, "alice", http.MethodPost, tc.path, "")
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
			}
			if client.req.Method != http.MethodPost || client.req.Path != tc.wantPath {
				t.Fatalf("request = %s %s, want POST %s",
					client.req.Method, client.req.Path, tc.wantPath)
			}
			if client.req.Approval != nil {
				t.Fatalf("undo carried approval %+v", client.req.Approval)
			}
		})
	}
}

// TestAgentSecuritySSHApproval pins the dry-run switch: a dry_run body is a
// read and mints no token, an apply (no dry_run, or dry_run=false) spends
// security.ssh.harden as a write.
func TestAgentSecuritySSHApproval(t *testing.T) {
	cases := []struct {
		name, body string
		approval   bool
	}{
		{"dry run", `{"dry_run":true,"port":2222,"admin_user":"deploy"}`, false},
		{"apply", `{"port":2222,"admin_user":"deploy"}`, true},
		{"explicit apply", `{"dry_run":false,"port":2222}`, true},
		{"malformed body", `{"dry_run":tru`, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := &proxyBFF{resp: bff.Response{
				Status:      http.StatusOK,
				Body:        []byte(`{"ok":true,"data":{"dry_run":false}}`),
				ContentType: "application/json; charset=utf-8",
			}}
			h := newInventoryHandler(newProxyNodes(), client)
			rec := doAgentWriteAs(t, h, "alice", http.MethodPost, "/api/v1/security/ssh", tc.body)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
			}
			if client.req.Path != "/v1/security/ssh" {
				t.Fatalf("path = %q", client.req.Path)
			}
			if got := readProxyBody(t, client); got != tc.body {
				t.Fatalf("body bytes = %q, want %q", got, tc.body)
			}
			if !tc.approval {
				if client.req.Approval != nil {
					t.Fatalf("dry-run carried approval %+v", client.req.Approval)
				}
				return
			}
			ap := client.req.Approval
			if ap == nil || ap.Tool != "security.ssh.harden" ||
				ap.Risk != bff.ApprovalRiskWrite || ap.NodeID != "n1" || ap.Actor != "alice" {
				t.Fatalf("approval = %+v", ap)
			}
		})
	}
}

// TestAgentSecurityWriteRejects is the exact-route guard: an unknown method or
// path under the security domain must never become a buffered read or an
// approval for a different action.
func TestAgentSecurityWriteRejects(t *testing.T) {
	cases := []struct{ method, path string }{
		{http.MethodPost, "/api/v1/security/firewall"},
		{http.MethodPut, "/api/v1/security/firewall/plan"},
		{http.MethodDelete, "/api/v1/security/firewall/changes"},
		{http.MethodPost, "/api/v1/security/bogus"},
		{http.MethodPost, "/api/v1/security/ssh/"},
		{http.MethodPost, "/api/v1/security/ssh/apply"},
		{http.MethodPost, "/api/v1/security/firewall/changes/"},
		{http.MethodPost, "/api/v1/security/firewall/changes/fedcba9876543210"},
		{http.MethodPost, "/api/v1/security/firewall/changes/fedcba9876543210/undo/extra"},
		{http.MethodPost, "/api/v1/security/firewall/changes/./undo"},
		{http.MethodPost, "/api/v1/security/firewall/changes/%2E%2E/undo"},
		{http.MethodPost, "/api/v1/security/firewall/changes/a%2Fb/undo"},
		{http.MethodPost, "/api/v1/security/firewall/changes//undo"},
		{http.MethodPost, "/api/v1/security/firewall/changes/fedcba9876543210/undo/"},
		{http.MethodDelete, "/api/v1/security/firewall/changes/fedcba9876543210/undo"},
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

// TestAgentSecurityNoHomeNode keeps the /api/v1 shape fail-closed: without a
// home node the panel cannot know whose firewall is meant, so it answers 409
// before reaching the BFF.
func TestAgentSecurityNoHomeNode(t *testing.T) {
	nodes := proxyNodes{inventoryTestNodes: newInventoryNode()}
	cases := []struct{ method, path, body string }{
		{http.MethodGet, "/api/v1/security/firewall", ""},
		{http.MethodGet, "/api/v1/security/firewall/changes/fedcba9876543210", ""},
		{http.MethodPost, "/api/v1/security/firewall/plan", `{"rule":{}}`},
		{http.MethodPost, "/api/v1/security/firewall/changes", `{"rule":{}}`},
		{http.MethodPost, "/api/v1/security/firewall/changes/fedcba9876543210/undo", ""},
		{http.MethodPost, "/api/v1/security/ssh", `{"dry_run":true}`},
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

// TestAgentSecurityChangeID covers the one-segment rule directly. A decoded dot
// segment or an escaped slash names no change, and a literal percent is not an
// escape when the request carried no RawPath.
func TestAgentSecurityChangeID(t *testing.T) {
	cases := []struct {
		segment string
		escaped bool
		id      string
		ok      bool
	}{
		{"fedcba9876543210", false, "fedcba9876543210", true},
		{"%66edcba9876543210", true, "fedcba9876543210", true},
		{"", false, "", false},
		{".", false, "", false},
		{"..", false, "", false},
		{"%2E%2E", true, "", false},
		{"a%2Fb", true, "", false},
		{"a/b", false, "", false},
		{"a\\b", false, "", false},
		{"%ZZ", true, "", false},
		{"%", false, "%", true},
	}
	for _, tc := range cases {
		t.Run(tc.segment, func(t *testing.T) {
			id, ok := agentSecurityChangeID(tc.segment, tc.escaped)
			if ok != tc.ok || id != tc.id {
				t.Fatalf("agentSecurityChangeID(%q, %v) = %q, %v; want %q, %v",
					tc.segment, tc.escaped, id, ok, tc.id, tc.ok)
			}
		})
	}
}

// TestAgentBodyIsDryRun pins the probe that keeps a preview from consuming an
// approval: only a JSON true counts, and a body the agent would reject is
// treated as a write because the agent answers 422 before it verifies a token.
func TestAgentBodyIsDryRun(t *testing.T) {
	cases := []struct {
		body string
		want bool
	}{
		{`{"dry_run":true}`, true},
		{`{"dry_run":true,"plan_token":"p"}`, true},
		{`{"dry_run":false}`, false},
		{`{}`, false},
		{`{"dry_run":"true"}`, false},
		{`{"dry_run":1}`, false},
		{`{"dry_run":tru`, false},
		{``, false},
		{`  `, false},
	}
	for _, tc := range cases {
		if got := agentBodyIsDryRun([]byte(tc.body)); got != tc.want {
			t.Fatalf("agentBodyIsDryRun(%q) = %v, want %v", tc.body, got, tc.want)
		}
	}
}

// TestAgentSecurityWriteHeaders pins the header boundary on a write: the
// browser's Content-Type reaches the agent so the body can be decoded, while the
// panel cookie, origin and the browser's own approval header never do.
func TestAgentSecurityWriteHeaders(t *testing.T) {
	client := &proxyBFF{resp: bff.Response{Status: http.StatusAccepted}}
	h := newInventoryHandler(newProxyNodes(), client)
	rec := doAgentWrite(t, h, http.MethodPost, "/api/v1/security/firewall/changes",
		`{"rule":{}}`, map[string]string{
			"Content-Type":     "application/json; charset=utf-8",
			"Cookie":           "saopanel_session=secret",
			"Origin":           "https://panel.example",
			"X-Approval-Token": "browser-token",
		})
	if rec.Code != http.StatusAccepted {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if got := client.req.Header.Get("Content-Type"); got != "application/json; charset=utf-8" {
		t.Fatalf("content-type = %q", got)
	}
	for _, name := range []string{"Cookie", "Origin", "X-Approval-Token"} {
		if v := client.req.Header.Get(name); v != "" {
			t.Fatalf("%s forwarded to the agent: %q", name, v)
		}
	}
	if ap := client.req.Approval; ap == nil || ap.Actor != "dev" {
		t.Fatalf("approval = %+v, want the dev-mode actor", ap)
	}
}
