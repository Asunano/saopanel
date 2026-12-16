package api

// P13 takeover BFF contract: apply is an admin destructive write that injects
// the panel/SSH guard ports and forwards to /v1/firewall/takeover; preview is a
// read-shaped POST proxied without an approval token but with the same defaults.

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"saopanel/internal/auth"
	"saopanel/internal/bff"
)

func TestBFFFirewallTakeoverApplyAndPreview(t *testing.T) {
	client := &proxyBFF{resp: bff.Response{
		Status:      http.StatusOK,
		Body:        []byte(`{"ok":true,"data":{"schema_version":1}}`),
		ContentType: "application/json; charset=utf-8",
	}}
	h := newInventoryHandler(newProxyNodes(), client)
	rec := firewallDoBody(t, h, http.MethodPost, "/api/v1/firewall/takeover",
		map[string]any{"target": "iptables", "confirm": "TAKE OVER iptables"})
	if rec.Code != http.StatusOK {
		t.Fatalf("apply = %d: %s", rec.Code, rec.Body)
	}
	if client.req.Path != "/v1/firewall/takeover" || client.req.Method != http.MethodPost {
		t.Fatalf("proxied %s %s", client.req.Method, client.req.Path)
	}
	if client.req.Approval == nil || client.req.Approval.Tool != agentFirewallTakeoverTool ||
		client.req.Approval.Risk != bff.ApprovalRiskDestructive {
		t.Fatalf("approval = %+v", client.req.Approval)
	}
	var forwarded map[string]any
	if err := json.Unmarshal(client.req.BodyBytes, &forwarded); err != nil {
		t.Fatalf("body = %q: %v", client.req.BodyBytes, err)
	}
	ports, ok := forwarded["guard_ports"].([]any)
	if !ok || len(ports) == 0 || ports[0].(float64) != 22 {
		t.Fatalf("guard_ports = %#v body=%s", forwarded["guard_ports"], client.req.BodyBytes)
	}
	if forwarded["confirm"] != "TAKE OVER iptables" {
		t.Fatalf("confirm = %v", forwarded["confirm"])
	}

	client.req = bff.ProxyRequest{}
	rec = firewallDoBody(t, h, http.MethodPost, "/api/v1/firewall/takeover/preview",
		map[string]any{"target": "iptables", "include_all": true})
	if rec.Code != http.StatusOK {
		t.Fatalf("preview = %d: %s", rec.Code, rec.Body)
	}
	if client.req.Path != "/v1/firewall/takeover/preview" || client.req.Approval != nil {
		t.Fatalf("preview proxied path=%s approval=%+v", client.req.Path, client.req.Approval)
	}
	if err := json.Unmarshal(client.req.BodyBytes, &forwarded); err != nil ||
		forwarded["include_all"] != true {
		t.Fatalf("preview body = %s err=%v", client.req.BodyBytes, err)
	}
	if _, ok := forwarded["guard_ports"]; !ok {
		t.Fatalf("preview body lacks guard_ports: %s", client.req.BodyBytes)
	}
}

func TestBFFFirewallTakeoverRejectsNonAdminAndBadPath(t *testing.T) {
	client := &proxyBFF{resp: bff.Response{Status: http.StatusOK, Body: []byte(`{"ok":true}`)}}
	h := newInventoryHandler(newProxyNodes(), client)
	// A non-admin session is refused before anything reaches the BFF.
	body := []byte(`{"target":"iptables","confirm":"TAKE OVER iptables"}`)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/firewall/takeover", bytes.NewReader(body))
	req = req.WithContext(context.WithValue(req.Context(), userKey{},
		auth.User{Username: "viewer", Role: "viewer"}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden || client.calls != 0 {
		t.Fatalf("viewer apply = %d calls=%d", rec.Code, client.calls)
	}
	// A sibling path is not the takeover write.
	rec = firewallDoBody(t, h, http.MethodPost, "/api/v1/firewall/takeover/extra", nil)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("extra path = %d", rec.Code)
	}
	// PUT is not the documented method.
	rec = firewallDoBody(t, h, http.MethodPut, "/api/v1/firewall/takeover", nil)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("PUT = %d", rec.Code)
	}
}
