package agentcore

import (
	"context"
	"testing"

	"saopanel/pkg/protocol"
)

func TestSSHToolRejectsUnknownAndExtraJSON(t *testing.T) {
	a := &Agent{}
	cases := []string{
		`{"port":22,"disable_password":true,"admin_user":"deploy","shell":"sh"}`,
		`{"port":22,"disable_password":true,"admin_user":"deploy"} {"port":2222}`,
	}
	for _, body := range cases {
		frame, ok := a.execSecurityTool(context.Background(), "1", &protocol.ToolCall{
			Tool: sshHardenTool, Args: []byte(body),
		})
		if !ok || frame.ToolResult == nil || frame.ToolResult.Code != "args_invalid" {
			t.Fatalf("%s = %+v ok=%v", body, frame, ok)
		}
	}
}

func TestSSHToolUnavailableWithoutExecutor(t *testing.T) {
	a := &Agent{}
	frame, ok := a.execSecurityTool(context.Background(), "1", &protocol.ToolCall{
		Tool: sshHardenTool,
		Args: []byte(`{"port":22,"disable_password":true,"admin_user":"deploy"}`),
	})
	if !ok || frame.ToolResult == nil || frame.ToolResult.OK ||
		frame.ToolResult.Code != protocol.CodeSSHUnavailable {
		t.Fatalf("frame = %+v ok=%v", frame, ok)
	}
}

func TestSSHToolNameIsFixed(t *testing.T) {
	a := &Agent{}
	if _, ok := a.execSecurityTool(context.Background(), "1", &protocol.ToolCall{
		Tool: "cron.run",
	}); ok {
		t.Fatal("security tool handler accepted a different tool name")
	}
}
