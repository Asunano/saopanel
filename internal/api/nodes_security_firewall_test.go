package api

// P4a firewall contract tests: the two browser shapes are normalized before the
// agent sees them. The agent decodes plan/schedule strictly, so rule.id and a
// non-empty guard_ports must always be present and confirm/plan_token must be
// gone; the approval hash must bind the normalized bytes.

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"testing"
	"time"

	"saopanel/internal/bff"
	"saopanel/pkg/approvaltoken"
)

var firewallRuleIDPattern = regexp.MustCompile(`^[0-9a-f]{16}$`)

// newSecurityHandler is newInventoryHandler plus the PanelListen the firewall
// normalization reads. The BFF stays a fake unless a test passes a real one.
func newSecurityHandler(nodes NodeLister, client InventoryBFF, listen string) http.Handler {
	return New(Options{
		Logger:      slog.New(slog.NewTextHandler(io.Discard, nil)),
		DevMode:     true,
		Nodes:       nodes,
		BFF:         client,
		PanelListen: listen,
	})
}

// forwardedFirewallBody is the closed shape the agent's strict decoder expects.
type forwardedFirewallBody struct {
	Rule struct {
		ID     string `json:"id"`
		Action string `json:"action"`
		Proto  string `json:"proto"`
		Port   int    `json:"port"`
		Source string `json:"source"`
	} `json:"rule"`
	GuardPorts []int `json:"guard_ports"`
}

func decodeForwardedFirewallBody(t *testing.T, client *proxyBFF) forwardedFirewallBody {
	t.Helper()
	var got forwardedFirewallBody
	if err := json.Unmarshal(client.req.BodyBytes, &got); err != nil {
		t.Fatalf("forwarded body is not JSON: %v (%q)", err, client.req.BodyBytes)
	}
	return got
}

// assertNoBrowserOnlyKeys proves the top-level flat form and the browser gates
// did not survive normalization; the agent rejects every one of these.
func assertNoBrowserOnlyKeys(t *testing.T, body []byte) {
	t.Helper()
	var top map[string]json.RawMessage
	if err := json.Unmarshal(body, &top); err != nil {
		t.Fatalf("decode forwarded body: %v", err)
	}
	for _, key := range []string{
		"confirm", "plan_token", "action", "proto", "port", "source",
	} {
		if _, ok := top[key]; ok {
			t.Fatalf("top-level %q reached the agent: %q", key, body)
		}
	}
}

// TestAgentSecurityFirewallFlatBodyNormalized covers the old browser body on
// both routes: rule.id is minted, guard_ports defaults to panel/22/80/443, and
// confirm/plan_token disappear before the BFF forwards the bytes.
func TestAgentSecurityFirewallFlatBodyNormalized(t *testing.T) {
	const flat = `{"confirm":"host","plan_token":"plan-1","action":"allow","proto":"tcp","port":443,"source":"any"}`
	cases := []struct {
		name          string
		path          string
		status        int
		wantsApproval bool
	}{
		{"plan", "/api/v1/security/firewall/plan", http.StatusOK, false},
		{"schedule", "/api/v1/security/firewall/changes", http.StatusAccepted, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := &proxyBFF{resp: bff.Response{
				Status: tc.status, Body: []byte(`{"ok":true}`),
			}}
			h := newSecurityHandler(newProxyNodes(), client, "127.0.0.1:8443")
			rec := doAgentWriteAs(t, h, "alice", http.MethodPost, tc.path, flat)
			if rec.Code != tc.status {
				t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
			}
			if client.calls != 1 {
				t.Fatalf("bff calls = %d, want 1", client.calls)
			}
			if string(client.req.BodyBytes) == flat {
				t.Fatal("flat body was forwarded unchanged")
			}
			got := decodeForwardedFirewallBody(t, client)
			if !firewallRuleIDPattern.MatchString(got.Rule.ID) {
				t.Fatalf("rule.id = %q, want 16 lowercase hex", got.Rule.ID)
			}
			if got.Rule.Action != "allow" || got.Rule.Proto != "tcp" ||
				got.Rule.Port != 443 || got.Rule.Source != "any" {
				t.Fatalf("rule = %+v", got.Rule)
			}
			if want := []int{8443, 22, 80, 443}; !slices.Equal(got.GuardPorts, want) {
				t.Fatalf("guard_ports = %v, want %v", got.GuardPorts, want)
			}
			assertNoBrowserOnlyKeys(t, client.req.BodyBytes)
			if tc.wantsApproval {
				if ap := client.req.Approval; ap == nil ||
					ap.Tool != "security.firewall.apply" || ap.Actor != "alice" {
					t.Fatalf("approval = %+v", ap)
				}
			} else if client.req.Approval != nil {
				t.Fatalf("plan carried approval %+v", client.req.Approval)
			}
		})
	}
}

// TestAgentSecurityFirewallNestedRuleNormalized covers the current front-end
// shape: it already nests rule but carries neither id nor guard_ports.
func TestAgentSecurityFirewallNestedRuleNormalized(t *testing.T) {
	const nested = `{"rule":{"action":"allow","proto":"tcp","port":8080,"source":"any"}}`
	client := &proxyBFF{resp: bff.Response{Status: http.StatusOK}}
	h := newSecurityHandler(newProxyNodes(), client, "0.0.0.0:9000")
	rec := doAgentWriteAs(t, h, "alice", http.MethodPost,
		"/api/v1/security/firewall/plan", nested)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	got := decodeForwardedFirewallBody(t, client)
	if !firewallRuleIDPattern.MatchString(got.Rule.ID) {
		t.Fatalf("rule.id = %q, want 16 lowercase hex", got.Rule.ID)
	}
	if want := []int{9000, 22, 80, 443}; !slices.Equal(got.GuardPorts, want) {
		t.Fatalf("guard_ports = %v, want %v", got.GuardPorts, want)
	}
	if got.Rule.Port != 8080 {
		t.Fatalf("rule.port = %d, want 8080", got.Rule.Port)
	}
}

// TestAgentSecurityFirewallNormalizedBodyUntouched keeps an already valid body
// byte-for-byte: re-marshaling would change the approval hash for no reason.
func TestAgentSecurityFirewallNormalizedBodyUntouched(t *testing.T) {
	const body = `{"rule":{"id":"0123456789abcdef","action":"deny","proto":"udp","port":53,"source":"any"},"guard_ports":[2222]}`
	client := &proxyBFF{resp: bff.Response{Status: http.StatusOK}}
	h := newSecurityHandler(newProxyNodes(), client, "127.0.0.1:8443")
	rec := doAgentWriteAs(t, h, "alice", http.MethodPost,
		"/api/v1/security/firewall/plan", body)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if got := string(client.req.BodyBytes); got != body {
		t.Fatalf("body = %q, want untouched %q", got, body)
	}
	got := decodeForwardedFirewallBody(t, client)
	if got.Rule.ID != "0123456789abcdef" || !slices.Equal(got.GuardPorts, []int{2222}) {
		t.Fatalf("id/guard changed: %+v", got)
	}
}

// TestAgentSecurityFirewallScheduleApprovalHash runs the real BFF: the agent
// double and the token must agree on the normalized bytes.
func TestAgentSecurityFirewallScheduleApprovalHash(t *testing.T) {
	const flat = `{"confirm":"host","plan_token":"plan-1","action":"deny","proto":"tcp","port":3306,"source":"any"}`
	var seen agentWriteSeen
	srv := httptest.NewServer(captureAgentWrite(&seen))
	defer srv.Close()

	client, key := newSignedWriteClient(t)
	nodes := newProxyNodes()
	nodes.addrs = map[string]string{"n1": srv.URL}
	h := newSecurityHandler(nodes, client, "127.0.0.1:8443")
	rec := doAgentWriteAs(t, h, "alice", http.MethodPost,
		"/api/v1/security/firewall/changes", flat)
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if seen.path != "/v1/security/firewall/changes" {
		t.Fatalf("agent path = %q", seen.path)
	}
	if seen.body == flat {
		t.Fatal("agent received the flat body unchanged")
	}
	claims, err := approvaltoken.ParseVerify(key.PublicKey(), seen.approval, time.Now())
	if err != nil {
		t.Fatalf("verify approval: %v", err)
	}
	if claims.Tool != "security.firewall.apply" || claims.NodeID != "n1" ||
		claims.Actor != "alice" || claims.Risk != "write" {
		t.Fatalf("claims = %+v", claims)
	}
	want := approvaltoken.ArgsHash(http.MethodPost, "/v1/security/firewall/changes",
		[]byte(seen.body))
	if claims.ArgsHash != want {
		t.Fatalf("args_hash = %q, want %q (hash of the normalized body)",
			claims.ArgsHash, want)
	}
	var got forwardedFirewallBody
	if err := json.Unmarshal([]byte(seen.body), &got); err != nil {
		t.Fatalf("agent body: %v", err)
	}
	if !firewallRuleIDPattern.MatchString(got.Rule.ID) ||
		!slices.Equal(got.GuardPorts, []int{8443, 22, 80, 443}) {
		t.Fatalf("normalized agent body = %+v", got)
	}
}

// TestAgentSecurityFirewallBodyRejects makes a body the agent would reject a
// panel-side 422, before any BFF call or token is minted.
func TestAgentSecurityFirewallBodyRejects(t *testing.T) {
	bodies := []string{
		``,
		`{`,
		`[]`,
		`{"rule":"nope"}`,
		`{"rule":{"id":42}}`,
		`{"rule":{},"guard_ports":"22"}`,
	}
	for _, body := range bodies {
		t.Run(body, func(t *testing.T) {
			client := &proxyBFF{}
			h := newSecurityHandler(newProxyNodes(), client, "127.0.0.1:8443")
			rec := doAgentWriteAs(t, h, "alice", http.MethodPost,
				"/api/v1/security/firewall/changes", body)
			if rec.Code != http.StatusUnprocessableEntity {
				t.Fatalf("status = %d, want 422: %s", rec.Code, rec.Body.String())
			}
			if code := decodedErrorCode(t, rec); code != "args_invalid" {
				t.Fatalf("code = %q", code)
			}
			if client.calls != 0 {
				t.Fatalf("bff calls = %d, want 0", client.calls)
			}
		})
	}
}

// TestDefaultFirewallGuardPorts pins the fallback: only a valid host:port
// contributes the panel port; everything else keeps 22/80/443.
func TestDefaultFirewallGuardPorts(t *testing.T) {
	cases := []struct {
		listen string
		want   []int
	}{
		{"127.0.0.1:8443", []int{8443, 22, 80, 443}},
		{":9000", []int{9000, 22, 80, 443}},
		{"[::1]:8443", []int{8443, 22, 80, 443}},
		{"0.0.0.0:22", []int{22, 80, 443}},
		{"0.0.0.0:80", []int{80, 22, 443}},
		{"127.0.0.1", []int{22, 80, 443}},
		{"127.0.0.1:notaport", []int{22, 80, 443}},
		{"127.0.0.1:70000", []int{22, 80, 443}},
		{"", []int{22, 80, 443}},
	}
	for _, tc := range cases {
		t.Run(tc.listen, func(t *testing.T) {
			if got := defaultFirewallGuardPorts(tc.listen); !slices.Equal(got, tc.want) {
				t.Fatalf("defaultFirewallGuardPorts(%q) = %v, want %v",
					tc.listen, got, tc.want)
			}
		})
	}
}
