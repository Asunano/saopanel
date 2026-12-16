package agentcore

// P13 takeover API contract: preview is read-shaped, apply is a destructive
// write with a target-bound typed phrase, and capabilities publish both.

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"saopanel/internal/firewallrules"
)

func TestAPIFirewallTakeoverPreviewAndApply(t *testing.T) {
	s, _ := newTestAPIServer(t, APIOptions{})
	fake := &fakeFirewallRules{
		takeoverPre: firewallrules.TakeoverPreviewResult{SchemaVersion: 1,
			Target: "iptables", Supported: true, Valid: true},
		takeoverRes: firewallrules.TakeoverResult{SchemaVersion: 1,
			Target: "iptables", Mode: "iptables", Changed: true,
			Created: []string{"saopanel:0123456789abcdef"}},
	}
	s.firewallRules = fake
	rec := firewallDo(t, s, http.MethodPost, apiPathFirewallTakeoverPreview,
		map[string]any{"target": "iptables", "include_all": true, "guard_ports": []int{22}})
	if rec.Code != http.StatusOK {
		t.Fatalf("preview = %d: %s", rec.Code, rec.Body)
	}
	if fake.takeoverReq.Target != "iptables" || !fake.takeoverReq.IncludeAll ||
		len(fake.takeoverReq.GuardPorts) != 1 {
		t.Fatalf("preview request = %+v", fake.takeoverReq)
	}
	rec = firewallDo(t, s, http.MethodPost, apiPathFirewallTakeover, map[string]any{
		"target": "iptables", "confirm": "TAKE OVER iptables", "guard_ports": []int{22}})
	if rec.Code != http.StatusOK {
		t.Fatalf("apply = %d: %s", rec.Code, rec.Body)
	}
	res := dataAs[firewallrules.TakeoverResult](t, envelopeOf(t, rec))
	if res.Mode != "iptables" || len(res.Created) != 1 {
		t.Fatalf("result = %+v", res)
	}
}

func TestAPIFirewallTakeoverMethodsAndRisk(t *testing.T) {
	s, _ := newTestAPIServer(t, APIOptions{})
	s.firewallRules = &fakeFirewallRules{}
	rec := apiDo(t, s, http.MethodGet, apiPathFirewallTakeover, apiTestToken, "")
	if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != http.MethodPost {
		t.Fatalf("GET apply = %d Allow=%q", rec.Code, rec.Header().Get("Allow"))
	}
	if toolRisk(apiToolFirewallTakeover) != apiApprovalRiskDestructive {
		t.Fatalf("risk = %q", toolRisk(apiToolFirewallTakeover))
	}
	if route := routeByKey(http.MethodPost, apiPathFirewallTakeover); route.Approval != apiToolFirewallTakeover {
		t.Fatalf("manifest route = %+v", route)
	}
	if route := routeByKey(http.MethodPost, apiPathFirewallTakeoverPreview); route.Exempt != ExemptReadShaped {
		t.Fatalf("preview manifest route = %+v", route)
	}
}

func TestFirewallTakeoverTypedConfirm(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, apiPathFirewallTakeover, nil)
	rec := httptest.NewRecorder()
	if requireToolConfirm(rec, req, apiToolFirewallTakeover, nil, "rid") ||
		!bytes.Contains(rec.Body.Bytes(), []byte("confirm_required")) {
		t.Fatalf("empty body = %s", rec.Body)
	}
	wrong, _ := json.Marshal(map[string]string{"target": "iptables", "confirm": "TAKE OVER ufw"})
	req = httptest.NewRequest(http.MethodPost, apiPathFirewallTakeover, bytes.NewReader(wrong))
	rec = httptest.NewRecorder()
	if requireToolConfirm(rec, req, apiToolFirewallTakeover, wrong, "rid") ||
		!bytes.Contains(rec.Body.Bytes(), []byte("confirm_mismatch")) {
		t.Fatalf("wrong phrase = %s", rec.Body)
	}
	right, _ := json.Marshal(map[string]string{"target": "iptables", "confirm": "TAKE OVER iptables"})
	req = httptest.NewRequest(http.MethodPost, apiPathFirewallTakeover, bytes.NewReader(right))
	if !requireToolConfirm(httptest.NewRecorder(), req, apiToolFirewallTakeover, right, "rid") {
		t.Fatal("right phrase refused")
	}
	badTarget, _ := json.Marshal(map[string]string{"target": "nft", "confirm": "TAKE OVER nft"})
	req = httptest.NewRequest(http.MethodPost, apiPathFirewallTakeover, bytes.NewReader(badTarget))
	if requireToolConfirm(httptest.NewRecorder(), req, apiToolFirewallTakeover, badTarget, "rid") {
		t.Fatal("unsupported target accepted")
	}
}

func TestFirewallCapabilitiesPublishTakeover(t *testing.T) {
	s, _ := newTestAPIServer(t, APIOptions{})
	rec := apiDo(t, s, http.MethodGet, apiPathFirewallCapabilities, apiTestToken, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("capabilities = %d", rec.Code)
	}
	caps := dataAs[firewallrules.Capabilities](t, envelopeOf(t, rec))
	if !caps.Writes["takeover"] || !caps.Reads["takeover.preview"] ||
		caps.Confirms["takeover"] != "TAKE OVER <target>" ||
		len(caps.TakeoverTargets) != 5 {
		t.Fatalf("capabilities = %+v", caps)
	}
}

func routeByKey(method, pattern string) Route {
	for _, route := range agentRoutes {
		if route.Method == method && route.Pattern == pattern {
			return route
		}
	}
	return Route{}
}
