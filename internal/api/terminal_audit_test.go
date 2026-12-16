package api

// P9 M-3: both terminal bridges must leave an open and a close row with the
// node/target/user/session metadata and no command content.

import (
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"saopanel/internal/core/audit"
)

func waitAPIAuditEvent(t *testing.T, rec *apiAuditRecorder, event string) audit.Event {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		for _, ev := range rec.list() {
			if ev.Event == event {
				return ev
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("audit event %s not emitted (got %v)", event, rec.list())
	return audit.Event{}
}

func assertTerminalAuditFields(t *testing.T, ev audit.Event, node, target, user, session string) {
	t.Helper()
	if ev.Module != "terminal" || ev.Actor != user {
		t.Fatalf("%s module/actor = %q/%q, want terminal/%q", ev.Event, ev.Module, ev.Actor, user)
	}
	for key, want := range map[string]string{
		"node": node, "target": target, "user": user, "session": session,
	} {
		if got := fmt.Sprint(ev.Extra[key]); got != want {
			t.Fatalf("%s extra[%s] = %q, want %q (%v)", ev.Event, key, got, want, ev.Extra)
		}
	}
}

func TestAgentTerminalProxyAuditsOpenAndClose(t *testing.T) {
	rec := &terminalAgentRecorder{}
	agent := newTerminalAgentServer(t, rec)
	nodes := newProxyNodes()
	nodes.addrs = map[string]string{"n1": agent.URL}
	panel := newTerminalPanelServer(t, nodes, &proxyBFF{})

	sink := &apiAuditRecorder{}
	audit.SetSink(sink)
	t.Cleanup(func() { audit.SetSink(audit.NewLogSink(nil)) })

	conn, resp := dialPanelTerminal(t, panel, "/api/nodes/n1/v1/terminal", "tk_audit", nil)
	if conn == nil {
		status := 0
		if resp != nil {
			status = resp.StatusCode
			_ = resp.Body.Close()
		}
		t.Fatalf("ws dial failed with status %d", status)
	}
	if err := conn.WriteMessage(websocket.TextMessage, []byte("SECRET-COMMAND")); err != nil {
		t.Fatalf("write frame: %v", err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, _, err := conn.ReadMessage(); err != nil {
		t.Fatalf("read echo: %v", err)
	}
	_ = conn.Close()

	open := waitAPIAuditEvent(t, sink, "terminal.open")
	closing := waitAPIAuditEvent(t, sink, "terminal.close")
	session := fmt.Sprint(open.Extra["session"])
	user := fmt.Sprint(open.Extra["user"])
	if session == "" || user == "" {
		t.Fatalf("open audit metadata = %v", open.Extra)
	}
	assertTerminalAuditFields(t, open, "n1", "host", user, session)
	assertTerminalAuditFields(t, closing, "n1", "host", user, session)
	if closing.Extra["reason"] == "" {
		t.Fatalf("close audit has no reason: %v", closing.Extra)
	}
	text := fmt.Sprint(open, closing)
	for _, leak := range []string{"SECRET-COMMAND", "tk_audit"} {
		if strings.Contains(text, leak) {
			t.Fatalf("terminal audit leaked %q: %s", leak, text)
		}
	}
}

func TestExternalSSHTerminalAuditsOpenAndClose(t *testing.T) {
	host, port := startAPIFakeSSH(t, "pw")
	svc, h := newSSHTestHandler(t, "admin")
	targetID := prepareBridgeTarget(t, svc, host, port)
	server := httptest.NewServer(h)
	defer server.Close()

	sink := &apiAuditRecorder{}
	audit.SetSink(sink)
	t.Cleanup(func() { audit.SetSink(audit.NewLogSink(nil)) })

	ticket := bridgeTicket(t, server.URL, targetID)
	conn := dialBridge(t, server.URL, ticket)
	awaitBridgePrompt(t, conn)
	sendBridgeInput(t, conn, "SECRET-COMMAND\n")
	if err := conn.WriteJSON(sshClientFrame{Type: "close"}); err != nil {
		t.Fatalf("close frame: %v", err)
	}

	open := waitAPIAuditEvent(t, sink, "ssh.terminal.open")
	closing := waitAPIAuditEvent(t, sink, "ssh.terminal.close")
	if open.Module != "ssh" || open.Actor != "alice" {
		t.Fatalf("ssh open = %+v", open)
	}
	if got := fmt.Sprint(open.Extra["target_id"]); got != targetID {
		t.Fatalf("open target_id = %q, want %q", got, targetID)
	}
	if got := fmt.Sprint(open.Extra["user"]); got != "root" {
		t.Fatalf("open user = %q, want root", got)
	}
	session := fmt.Sprint(open.Extra["session"])
	if session == "" {
		t.Fatalf("ssh open audit has no session: %v", open.Extra)
	}
	for _, ev := range []audit.Event{open, closing} {
		if got := fmt.Sprint(ev.Extra["target_id"]); got != targetID {
			t.Fatalf("%s target_id = %q, want %q", ev.Event, got, targetID)
		}
		if got := fmt.Sprint(ev.Extra["session"]); got != session {
			t.Fatalf("%s session = %q, want %q", ev.Event, got, session)
		}
	}
	text := fmt.Sprint(open, closing)
	for _, leak := range []string{ticket.Ticket, "SECRET-COMMAND"} {
		if strings.Contains(text, leak) {
			t.Fatalf("ssh audit leaked %q: %s", leak, text)
		}
	}
}
