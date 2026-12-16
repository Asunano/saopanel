package api

import (
	"net/http"
	"testing"

	"saopanel/internal/bff"
)

// P13-1: the panel BFF exposes the read-only firewall inventory at
// /api/v1/firewall/inventory and the node-scoped shape. The old
// /api/v1/security/firewall routes stay untouched (their tests still run).
func TestBFFFirewallInventoryProxies(t *testing.T) {
	client := &proxyBFF{resp: bff.Response{
		Status: http.StatusOK,
		Body: []byte(`{"ok":true,"data":{"schema_version":1,"available":true,` +
			`"mode":"auto","conflict":false,"backends":[],"defaults":[],` +
			`"rules":[],"forwards":[],"docker_ports":[],"warnings":[]}}`),
		ContentType: "application/json; charset=utf-8",
	}}
	h := newInventoryHandler(newProxyNodes(), client)

	for _, path := range []string{
		"/api/v1/firewall/inventory",
		"/api/nodes/n1/v1/firewall/inventory",
	} {
		client.calls = 0
		rec := doProxy(t, h, http.MethodGet, path, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s = %d: %s", path, rec.Code, rec.Body.String())
		}
		if client.calls != 1 {
			t.Fatalf("%s reached the BFF %d time(s), want 1", path, client.calls)
		}
		if client.req.Path != "/v1/firewall/inventory" || client.req.Method != http.MethodGet {
			t.Fatalf("%s proxied %s %s", path, client.req.Method, client.req.Path)
		}
		if client.req.NodeID != "n1" {
			t.Fatalf("%s node = %q", path, client.req.NodeID)
		}
	}
}
