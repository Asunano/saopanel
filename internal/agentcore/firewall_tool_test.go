package agentcore

import (
	"context"
	"testing"

	"saopanel/internal/firewall"
	"saopanel/pkg/protocol"
)

func TestFirewallToolRejectsUnknownAndExtraJSON(t *testing.T) {
	a := &Agent{}
	cases := []string{
		`{"op":"inspect","shell":"sh"}`,
		`{"op":"inspect"} {"op":"plan"}`,
		`{"op":"inspect","argv":["ufw","disable"]}`,
	}
	for _, body := range cases {
		frame, ok := a.execSecurityTool(context.Background(), "1", &protocol.ToolCall{
			Tool: firewallTool, Args: []byte(body),
		})
		if !ok || frame.ToolResult == nil || frame.ToolResult.Code != "args_invalid" {
			t.Fatalf("%s = %+v ok=%v", body, frame, ok)
		}
	}
}

func TestFirewallToolUnavailableWithoutExecutor(t *testing.T) {
	a := &Agent{}
	frame, ok := a.execSecurityTool(context.Background(), "1", &protocol.ToolCall{
		Tool: firewallTool, Args: []byte(`{"op":"inspect"}`),
	})
	if !ok || frame.ToolResult == nil || frame.ToolResult.OK ||
		frame.ToolResult.Code != protocol.CodeFirewallUnavailable {
		t.Fatalf("frame = %+v ok=%v", frame, ok)
	}
}

func TestFirewallToolNameIsFixed(t *testing.T) {
	if firewallTool != "sec.firewall" {
		t.Fatalf("tool name = %q", firewallTool)
	}
	a := &Agent{}
	for _, name := range []string{"sec.firewall.extra", "security.firewall", "sec.ssh.harden"} {
		if _, ok := a.execSecurityTool(context.Background(), "1", &protocol.ToolCall{
			Tool: name,
		}); ok && name != "sec.ssh.harden" {
			t.Fatalf("security handler accepted %q", name)
		}
	}
}

func TestFirewallUnknownOpIsRejected(t *testing.T) {
	a := &Agent{firewall: firewall.New(firewall.Options{})}
	frame, ok := a.execSecurityTool(context.Background(), "1", &protocol.ToolCall{
		Tool: firewallTool, Args: []byte(`{"op":"flush"}`),
	})
	if !ok || frame.ToolResult == nil || frame.ToolResult.Code != "args_invalid" {
		t.Fatalf("frame = %+v ok=%v", frame, ok)
	}
}
