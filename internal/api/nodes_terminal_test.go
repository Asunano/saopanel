package api

// P4a-10 ticket tests: the panel's POST /api/v1/terminal/tickets is a write
// with an administrator gate and a signed terminal.open approval, and the
// agent's v1 envelope is flattened to the ticket the view consumes.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"saopanel/internal/auth"
	"saopanel/internal/bff"
)

func terminalTicketEnvelopeBody() []byte {
	return []byte(`{"ok":true,"data":{"ticket":"tk_1","expires_in":60,"ws_path":"/v1/terminal"}}`)
}

func TestAgentTerminalTicketProxiesHome(t *testing.T) {
	client := &proxyBFF{resp: bff.Response{
		Status:      http.StatusCreated,
		Body:        terminalTicketEnvelopeBody(),
		ContentType: "application/json; charset=utf-8",
	}}
	h := newInventoryHandler(newProxyNodes(), client)

	rec := doProxy(t, h, http.MethodPost, "/api/v1/terminal/tickets", map[string]string{
		"Cookie":           "saopanel_session=secret",
		"Origin":           "https://panel.example",
		"X-Approval-Token": "browser-supplied",
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if client.calls != 1 || client.req.Path != "/v1/terminal/tickets" || client.req.Method != http.MethodPost {
		t.Fatalf("bff call = %d %s %s", client.calls, client.req.Method, client.req.Path)
	}
	if ap := client.req.Approval; ap == nil || ap.Tool != "terminal.open" ||
		ap.NodeID != "n1" || ap.Risk != bff.ApprovalRiskWrite {
		t.Fatalf("approval = %+v", client.req.Approval)
	}
	for _, name := range []string{"Cookie", "Origin", "X-Approval-Token"} {
		if v := client.req.Header.Get(name); v != "" {
			t.Fatalf("%s forwarded to the agent: %q", name, v)
		}
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("cache-control = %q, want no-store", got)
	}
	var ticket terminalTicketBody
	if err := json.Unmarshal(rec.Body.Bytes(), &ticket); err != nil {
		t.Fatalf("decode body: %v (%s)", err, rec.Body.String())
	}
	if ticket.Ticket != "tk_1" || ticket.ExpiresIn != 60 || ticket.WSPath != "/v1/terminal" {
		t.Fatalf("ticket = %+v", ticket)
	}
}

func TestAgentTerminalTicketExplicitNode(t *testing.T) {
	client := &proxyBFF{resp: bff.Response{Status: http.StatusCreated, Body: terminalTicketEnvelopeBody()}}
	h := newInventoryHandler(newProxyNodes(), client)

	rec := doProxy(t, h, http.MethodPost, "/api/nodes/n1/v1/terminal/tickets", nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if client.req.Path != "/v1/terminal/tickets" {
		t.Fatalf("agent path = %q", client.req.Path)
	}
	if ap := client.req.Approval; ap == nil || ap.NodeID != "n1" || ap.Tool != "terminal.open" {
		t.Fatalf("approval = %+v", client.req.Approval)
	}
}

func TestAgentTerminalTicketAcceptsFlatBody(t *testing.T) {
	client := &proxyBFF{resp: bff.Response{Status: http.StatusCreated,
		Body: []byte(`{"ticket":"tk_flat","expires_in":60,"ws_path":"/v1/terminal"}`)}}
	h := newInventoryHandler(newProxyNodes(), client)

	rec := doProxy(t, h, http.MethodPost, "/api/v1/terminal/tickets", nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	var ticket terminalTicketBody
	if err := json.Unmarshal(rec.Body.Bytes(), &ticket); err != nil {
		t.Fatalf("decode body: %v", err)
	}
	if ticket.Ticket != "tk_flat" || ticket.WSPath != "/v1/terminal" {
		t.Fatalf("ticket = %+v", ticket)
	}
}

func TestAgentTerminalTicketApprovalBindsBodyAndActor(t *testing.T) {
	body := `{"target":"web-1","shell":"bash","cwd":"/srv/www","cols":120,"rows":32}`
	client := &proxyBFF{resp: bff.Response{Status: http.StatusCreated, Body: terminalTicketEnvelopeBody()}}
	h := newInventoryHandler(newProxyNodes(), client)

	rec := doAgentWriteAs(t, h, "alice", http.MethodPost, "/api/v1/terminal/tickets", body)
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	ap := client.req.Approval
	if ap == nil || ap.Tool != "terminal.open" || ap.NodeID != "n1" || ap.Actor != "alice" {
		t.Fatalf("approval = %+v", ap)
	}
	if ap.Risk != bff.ApprovalRiskWrite {
		t.Fatalf("risk = %q, want write", ap.Risk)
	}
	if string(client.req.BodyBytes) != body {
		t.Fatalf("body = %q", client.req.BodyBytes)
	}
	if client.req.Body != nil {
		t.Fatal("ticket used Body; the approval hash binds BodyBytes")
	}
}

func TestAgentTerminalTicketRequiresAdmin(t *testing.T) {
	client := &proxyBFF{}
	h := newInventoryHandler(newProxyNodes(), client)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/terminal/tickets", nil)
	ctx := context.WithValue(req.Context(), userKey{}, auth.User{Username: "op", Role: auth.RoleOperator})
	req = req.WithContext(ctx)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403: %s", rec.Code, rec.Body.String())
	}
	if code := decodedErrorCode(t, rec); code != "admin_required" {
		t.Fatalf("code = %q", code)
	}
	if client.calls != 0 {
		t.Fatalf("operator reached the BFF %d time(s)", client.calls)
	}
}

func TestAgentTerminalTicketNoHomeIs409(t *testing.T) {
	client := &proxyBFF{}
	nodes := proxyNodes{inventoryTestNodes: newInventoryNode()}
	h := newInventoryHandler(nodes, client)

	rec := doProxy(t, h, http.MethodPost, "/api/v1/terminal/tickets", nil)
	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409: %s", rec.Code, rec.Body.String())
	}
	if code := decodedErrorCode(t, rec); code != "node_required" {
		t.Fatalf("code = %q", code)
	}
	if client.calls != 0 {
		t.Fatalf("no-home ticket reached the BFF %d time(s)", client.calls)
	}
}

func TestAgentTerminalTicketMethodNotAllowed(t *testing.T) {
	client := &proxyBFF{}
	h := newInventoryHandler(newProxyNodes(), client)
	rec := doProxy(t, h, http.MethodGet, "/api/v1/terminal/tickets", nil)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want 405: %s", rec.Code, rec.Body.String())
	}
	if code := decodedErrorCode(t, rec); code != "method_not_allowed" {
		t.Fatalf("code = %q", code)
	}
	if client.calls != 0 {
		t.Fatalf("GET reached the BFF %d time(s)", client.calls)
	}
}

func TestAgentTerminalTicketBodyOver4MiBIs413(t *testing.T) {
	client := &proxyBFF{}
	h := newInventoryHandler(newProxyNodes(), client)
	body := strings.Repeat("x", agentWriteBodyMax+1)

	rec := doAgentWriteAs(t, h, "alice", http.MethodPost, "/api/v1/terminal/tickets", body)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, want 413: %s", rec.Code, rec.Body.String())
	}
	if code := decodedErrorCode(t, rec); code != "payload_too_large" {
		t.Fatalf("code = %q", code)
	}
	if client.calls != 0 {
		t.Fatalf("oversize ticket reached the BFF %d time(s)", client.calls)
	}

	// The bound itself is valid: 4 MiB must not be rejected by the reader.
	client = &proxyBFF{resp: bff.Response{Status: http.StatusCreated, Body: terminalTicketEnvelopeBody()}}
	h = newInventoryHandler(newProxyNodes(), client)
	atLimit := strings.Repeat("x", agentWriteBodyMax)
	rec = doAgentWriteAs(t, h, "alice", http.MethodPost, "/api/v1/terminal/tickets", atLimit)
	if rec.Code != http.StatusCreated {
		t.Fatalf("4 MiB status = %d: %s", rec.Code, rec.Body.String())
	}
	if len(client.req.BodyBytes) != agentWriteBodyMax {
		t.Fatalf("4 MiB body length = %d", len(client.req.BodyBytes))
	}
}

// TestAgentTerminalTicketAgent401Is503 keeps the panel's session separate from
// the node's credential: a 401 from the agent is an unavailable node, not a
// browser logout.
func TestAgentTerminalTicketAgent401Is503(t *testing.T) {
	client := &proxyBFF{resp: bff.Response{Status: http.StatusUnauthorized,
		Body: []byte(`{"ok":false,"error":{"code":"unauthorized"}}`)}}
	h := newInventoryHandler(newProxyNodes(), client)

	rec := doProxy(t, h, http.MethodPost, "/api/v1/terminal/tickets", nil)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503: %s", rec.Code, rec.Body.String())
	}
	if code := decodedErrorCode(t, rec); code != "agent_api_unavailable" {
		t.Fatalf("code = %q", code)
	}
}
