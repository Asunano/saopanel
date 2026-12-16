package api

// P13-2 BFF tests: the browser reaches only the five fixed write paths, each
// spends the approval tool and risk the agent's route declares, and DELETE keeps
// the typed confirm in the query the agent hashes.

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"saopanel/internal/auth"
	"saopanel/internal/bff"
)

func firewallDoBody(t *testing.T, h http.Handler, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var raw []byte
	if body != nil {
		var err error
		raw, err = json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
	}
	req := httptest.NewRequest(method, path, bytes.NewReader(raw))
	req = req.WithContext(context.WithValue(req.Context(), userKey{},
		auth.User{Username: "alice", Role: "admin"}))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestBFFFirewallRuleAddAndPersist(t *testing.T) {
	client := &proxyBFF{resp: bff.Response{
		Status:      http.StatusOK,
		Body:        []byte(`{"ok":true,"data":{"schema_version":1}}`),
		ContentType: "application/json; charset=utf-8",
	}}
	h := newInventoryHandler(newProxyNodes(), client)
	body := map[string]any{
		"backend": "iptables", "family": "both", "direction": "in", "action": "allow",
		"protocol": "tcp", "ports": "80,443", "sources": []string{"0.0.0.0/0"},
		"note": "web",
	}
	rec := firewallDoBody(t, h, http.MethodPost, "/api/v1/firewall/rules", body)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body)
	}
	if client.req.Path != "/v1/firewall/rules" || client.req.Method != http.MethodPost {
		t.Fatalf("proxied %s %s", client.req.Method, client.req.Path)
	}
	if client.req.Approval == nil || client.req.Approval.Tool != agentFirewallRuleAddTool ||
		client.req.Approval.Risk != bff.ApprovalRiskWrite {
		t.Fatalf("approval = %+v", client.req.Approval)
	}
	if client.req.Timeout < 30*time.Second {
		t.Fatalf("timeout = %s, want an expansion budget", client.req.Timeout)
	}
	var forwarded map[string]any
	if err := json.Unmarshal(client.req.BodyBytes, &forwarded); err != nil ||
		forwarded["ports"] != "80,443" {
		t.Fatalf("body = %q err=%v", client.req.BodyBytes, err)
	}

	rec = firewallDoBody(t, h, http.MethodPost, "/api/v1/firewall/persist",
		map[string]any{"backend": "iptables"})
	if rec.Code != http.StatusOK || client.req.Path != "/v1/firewall/persist" ||
		client.req.Approval.Tool != agentFirewallPersistTool {
		t.Fatalf("persist status=%d path=%s approval=%+v", rec.Code,
			client.req.Path, client.req.Approval)
	}
}

func TestBFFFirewallDeletesKeepConfirm(t *testing.T) {
	client := &proxyBFF{resp: bff.Response{
		Status:      http.StatusOK,
		Body:        []byte(`{"ok":true,"data":{"schema_version":1}}`),
		ContentType: "application/json; charset=utf-8",
	}}
	h := newInventoryHandler(newProxyNodes(), client)
	cases := []struct {
		path, tool string
	}{
		{"/api/nodes/n1/v1/firewall/rules/0123456789abcdef?confirm=0123456789abcdef", agentFirewallRuleDelTool},
		{"/api/v1/firewall/forwards/fedcba9876543210?confirm=fedcba9876543210", agentFirewallFwdDelTool},
	}
	for _, tc := range cases {
		rec := firewallDoBody(t, h, http.MethodDelete, tc.path, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s = %d: %s", tc.path, rec.Code, rec.Body)
		}
		if client.req.Approval == nil || client.req.Approval.Tool != tc.tool ||
			client.req.Approval.Risk != bff.ApprovalRiskDestructive {
			t.Fatalf("%s approval = %+v", tc.path, client.req.Approval)
		}
		if client.req.RawQuery != "confirm="+lastID(tc.path) {
			t.Fatalf("%s query = %q", tc.path, client.req.RawQuery)
		}
	}
}

func lastID(path string) string {
	if i := bytes.IndexByte([]byte(path), '?'); i >= 0 {
		path = path[:i]
	}
	for i := len(path) - 1; i >= 0; i-- {
		if path[i] == '/' {
			return path[i+1:]
		}
	}
	return path
}

func TestBFFFirewallWriteGates(t *testing.T) {
	client := &proxyBFF{resp: bff.Response{Status: http.StatusOK, Body: []byte(`{"ok":true}`)}}
	h := newInventoryHandler(newProxyNodes(), client)

	// A path outside the five is a 405, not a proxied write.
	for _, tc := range []struct{ method, path string }{
		{http.MethodPost, "/api/v1/firewall/rules/0123456789abcdef/extra"},
		{http.MethodPut, "/api/v1/firewall/rules"},
		{http.MethodDelete, "/api/v1/firewall/rules/0123456789abcdef/"},
		{http.MethodPost, "/api/v1/firewall/backend"},
	} {
		rec := firewallDoBody(t, h, tc.method, tc.path, nil)
		if rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("%s %s = %d, want 405", tc.method, tc.path, rec.Code)
		}
	}

	// A non-admin session is refused before anything reaches the BFF.
	client.calls = 0
	req := httptest.NewRequest(http.MethodPost, "/api/v1/firewall/rules", bytes.NewReader([]byte(`{}`)))
	req = req.WithContext(context.WithValue(req.Context(), userKey{},
		auth.User{Username: "bob", Role: "viewer"}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden || client.calls != 0 {
		t.Fatalf("viewer status=%d calls=%d", rec.Code, client.calls)
	}
}

func TestBFFFirewallCapabilitiesReadProxies(t *testing.T) {
	client := &proxyBFF{resp: bff.Response{
		Status:      http.StatusOK,
		Body:        []byte(`{"ok":true,"data":{"schema_version":1,"writes":{"rules":true}}}`),
		ContentType: "application/json; charset=utf-8",
	}}
	h := newInventoryHandler(newProxyNodes(), client)
	rec := doProxy(t, h, http.MethodGet, "/api/v1/firewall/capabilities", nil)
	if rec.Code != http.StatusOK || client.req.Path != "/v1/firewall/capabilities" {
		t.Fatalf("status=%d path=%s", rec.Code, client.req.Path)
	}
}
