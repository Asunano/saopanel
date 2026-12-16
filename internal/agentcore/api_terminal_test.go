package agentcore

// P4a-10 ticket-route tests. The WebSocket half lives in api_terminal_ws_test.go
// so each file stays inside the 400-line architecture budget.

import (
	"net/http"
	"testing"

	"saopanel/pkg/agentapi"
)

func TestTerminalTicketEndpoint(t *testing.T) {
	fx := newApprovalFixture(t)

	// No bearer: the ordinary auth gate answers before the route.
	noAuth := apiWriteBody(t, fx.s, http.MethodPost, apiPathTerminalTickets, "", nil, nil)
	wantAPIError(t, noAuth, http.StatusUnauthorized, "unauthenticated")

	// Bearer but no approval: terminal.open is a write.
	unapproved := fx.do(t, http.MethodPost, apiPathTerminalTickets, nil, "")
	wantAPIError(t, unapproved, http.StatusForbidden, codeApprovalRequired)

	// A signed terminal.open token mints one ticket.
	token := fx.mint(t, apiToolTerminalOpen, http.MethodPost, apiPathTerminalTickets, nil, nil)
	rec := fx.do(t, http.MethodPost, apiPathTerminalTickets, nil, token)
	if rec.Code != http.StatusCreated {
		t.Fatalf("mint status = %d, want 201 (%s)", rec.Code, rec.Body)
	}
	ticket := dataAs[agentapi.TerminalTicket](t, envelopeOf(t, rec))
	if len(ticket.Ticket) != 43 {
		t.Fatalf("ticket = %q, want 43 base64url characters", ticket.Ticket)
	}
	if ticket.ExpiresIn != 60 || ticket.WSPath != apiPathTerminalWS {
		t.Fatalf("ticket response = %+v", ticket)
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control = %q, want no-store", got)
	}
	if _, ok := fx.s.tickets.consume(ticket.Ticket); !ok {
		t.Fatal("the returned ticket is not live in the store")
	}

	// The route accepts exactly POST.
	get := apiWriteBody(t, fx.s, http.MethodGet, apiPathTerminalTickets, apiTestToken, nil, nil)
	wantAPIError(t, get, http.StatusMethodNotAllowed, "method_not_allowed")
}

// TestTerminalTicketRequestBody proves the approval binds the open parameters
// and that the minted ticket carries them to the upgrade.
func TestTerminalTicketRequestBody(t *testing.T) {
	fx := newApprovalFixture(t)
	body := jsonBytes(t, agentapi.TerminalTicketRequest{
		Target: "web-1", Shell: "bash", Cols: 120, Rows: 32})
	token := fx.mint(t, apiToolTerminalOpen, http.MethodPost, apiPathTerminalTickets, body, nil)
	rec := fx.do(t, http.MethodPost, apiPathTerminalTickets, body, token)
	if rec.Code != http.StatusCreated {
		t.Fatalf("mint status = %d, want 201 (%s)", rec.Code, rec.Body)
	}
	ticket := dataAs[agentapi.TerminalTicket](t, envelopeOf(t, rec))
	tk, ok := fx.s.tickets.consume(ticket.Ticket)
	if !ok {
		t.Fatal("minted ticket is not live")
	}
	if tk.target != "web-1" || tk.shell != "bash" || tk.cols != 120 || tk.rows != 32 {
		t.Fatalf("ticket request was not carried: %+v", tk)
	}
}
