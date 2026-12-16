package agentapi

import (
	"encoding/json"
	"testing"
)

// TestDomainTerminal pins the capability domain name the panel filters on.
func TestDomainTerminal(t *testing.T) {
	if DomainTerminal != "terminal" {
		t.Fatalf("DomainTerminal = %q, want terminal", DomainTerminal)
	}
}

// TestTerminalTicketJSON pins the 201 response shape: no target/shell echo, the
// three fields the panel reads, and ws_path as the bare endpoint.
func TestTerminalTicketJSON(t *testing.T) {
	raw, err := json.Marshal(TerminalTicket{Ticket: "tk_1", ExpiresIn: 60, WSPath: "/v1/terminal"})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var got map[string]any
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(got) != 3 || got["ticket"] != "tk_1" || got["expires_in"] != float64(60) ||
		got["ws_path"] != "/v1/terminal" {
		t.Fatalf("ticket JSON = %s", raw)
	}
}

// TestTerminalWSFrameJSON pins base64 for PTY bytes and the two different code
// types: exit.code is a number, error.code is a string.
func TestTerminalWSFrameJSON(t *testing.T) {
	raw, err := json.Marshal(TerminalWSOutput{Type: TerminalMessageOutput, Data: []byte("hi")})
	if err != nil {
		t.Fatalf("marshal output: %v", err)
	}
	if string(raw) != `{"type":"output","data":"aGk="}` {
		t.Fatalf("output frame = %s", raw)
	}
	var in TerminalWSClient
	if err := json.Unmarshal([]byte(`{"type":"input","data":"aGk="}`), &in); err != nil {
		t.Fatalf("unmarshal input: %v", err)
	}
	if in.Type != TerminalMessageInput || string(in.Data) != "hi" {
		t.Fatalf("input frame = %+v", in)
	}

	exit, err := json.Marshal(TerminalWSExit{Type: TerminalMessageExit, Code: 2, Reason: "shell_exit"})
	if err != nil {
		t.Fatalf("marshal exit: %v", err)
	}
	if string(exit) != `{"type":"exit","code":2,"reason":"shell_exit"}` {
		t.Fatalf("exit frame = %s", exit)
	}
	failure, err := json.Marshal(TerminalWSError{Type: TerminalMessageError, Code: "terminal_limit", Message: "no slot"})
	if err != nil {
		t.Fatalf("marshal error: %v", err)
	}
	if string(failure) != `{"type":"error","code":"terminal_limit","message":"no slot"}` {
		t.Fatalf("error frame = %s", failure)
	}
}
