package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"saopanel/internal/auth"
	"saopanel/internal/bff"
)

func TestBFFNormalizeFirewallEnableBody(t *testing.T) {
	out, err := normalizeFirewallEnableBody([]byte(`{"backend":"ufw","confirm":"ENABLE FIREWALL"}`),
		"127.0.0.1:8443")
	if err != nil {
		t.Fatalf("normalize: %v", err)
	}
	var got map[string]any
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatal(err)
	}
	ports, ok := got["guard_ports"].([]any)
	if !ok || len(ports) != 2 || ports[0].(float64) != 8443 || ports[1].(float64) != 22 {
		t.Fatalf("guard_ports = %#v", got["guard_ports"])
	}
	explicit, err := normalizeFirewallEnableBody(
		[]byte(`{"backend":"ufw","guard_ports":[2222]}`), "127.0.0.1:8443")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(explicit, &got); err != nil {
		t.Fatal(err)
	}
	ports = got["guard_ports"].([]any)
	if len(ports) != 1 || ports[0].(float64) != 2222 {
		t.Fatalf("explicit guard_ports = %#v", got["guard_ports"])
	}
	if _, err := normalizeFirewallEnableBody([]byte(`not-json`), ""); err == nil {
		t.Fatal("invalid JSON must be refused")
	}
}

func TestBFFFirewallOperationWrites(t *testing.T) {
	client := &proxyBFF{resp: bff.Response{
		Status:      http.StatusOK,
		Body:        []byte(`{"ok":true,"data":{"schema_version":1}}`),
		ContentType: "application/json; charset=utf-8",
	}}
	handler := New(Options{
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), DevMode: true,
		Nodes: newProxyNodes(),
		BFF:   client, PanelListen: "127.0.0.1:8443",
	})
	cases := []struct {
		path, tool, risk string
		body             map[string]any
	}{
		{"/api/v1/firewall/enable", agentFirewallEnableTool, bff.ApprovalRiskDestructive,
			map[string]any{"backend": "ufw", "confirm": "ENABLE FIREWALL"}},
		{"/api/v1/firewall/disable", agentFirewallDisableTool, bff.ApprovalRiskDestructive,
			map[string]any{"backend": "ufw", "confirm": "DISABLE FIREWALL"}},
		{"/api/v1/firewall/ping", agentFirewallPingTool, bff.ApprovalRiskWrite,
			map[string]any{"enabled": true}},
		{"/api/v1/firewall/backend/switch", agentFirewallBackendTool, bff.ApprovalRiskWrite,
			map[string]any{"mode": "iptables"}},
		{"/api/v1/firewall/import", agentFirewallImportTool, bff.ApprovalRiskDestructive,
			map[string]any{"format": "saopanel-firewall/v1", "confirm": "IMPORT FIREWALL RULES"}},
	}
	for _, tc := range cases {
		rec := firewallDoBody(t, handler, http.MethodPost, tc.path, tc.body)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s = %d: %s", tc.path, rec.Code, rec.Body)
		}
		if client.req.Approval == nil || client.req.Approval.Tool != tc.tool ||
			client.req.Approval.Risk != tc.risk {
			t.Fatalf("%s approval = %+v", tc.path, client.req.Approval)
		}
		if client.req.Path != "/v1"+tc.path[len("/api/v1"):] {
			t.Fatalf("%s proxied %s", tc.path, client.req.Path)
		}
	}
}

func TestBFFFirewallReadPostDoesNotSpendApproval(t *testing.T) {
	client := &proxyBFF{resp: bff.Response{
		Status:      http.StatusOK,
		Body:        []byte(`{"ok":true,"data":{"schema_version":1}}`),
		ContentType: "application/json; charset=utf-8",
	}}
	handler := newInventoryHandler(newProxyNodes(), client)
	for _, path := range []string{
		"/api/v1/firewall/scan", "/api/v1/firewall/sync",
		"/api/nodes/n1/v1/firewall/import/preview",
	} {
		req := httptest.NewRequest(http.MethodPost, path, nil)
		req = req.WithContext(context.WithValue(req.Context(), userKey{},
			auth.User{Username: "viewer", Role: "viewer"}))
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s = %d: %s", path, rec.Code, rec.Body)
		}
		if client.req.Approval != nil {
			t.Fatalf("%s minted an approval: %+v", path, client.req.Approval)
		}
	}
}

func TestBFFFirewallReadGetProxies(t *testing.T) {
	client := &proxyBFF{resp: bff.Response{
		Status:      http.StatusOK,
		Body:        []byte(`{"ok":true,"data":{"format":"saopanel-firewall/v1"}}`),
		ContentType: "application/json; charset=utf-8",
	}}
	handler := newInventoryHandler(newProxyNodes(), client)
	for _, path := range []string{"/api/v1/firewall/export", "/api/v1/firewall/persist"} {
		rec := doProxy(t, handler, http.MethodGet, path, nil)
		if rec.Code != http.StatusOK || client.req.Approval != nil {
			t.Fatalf("%s = %d approval=%+v", path, rec.Code, client.req.Approval)
		}
	}
}

func TestBFFFirewallNewWritesRequireAdmin(t *testing.T) {
	client := &proxyBFF{resp: bff.Response{Status: http.StatusOK, Body: []byte(`{"ok":true}`)}}
	handler := newInventoryHandler(newProxyNodes(), client)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/firewall/enable",
		bytes.NewReader([]byte(`{"backend":"ufw","confirm":"ENABLE FIREWALL"}`)))
	req = req.WithContext(context.WithValue(req.Context(), userKey{},
		auth.User{Username: "bob", Role: "viewer"}))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden || client.calls != 0 {
		t.Fatalf("viewer status=%d calls=%d", rec.Code, client.calls)
	}
}
