package agentcore

import (
	"context"
	"encoding/json"
	"testing"

	"saopanel/pkg/protocol"
)

type fakeServiceBackend struct {
	called string
}

func (f *fakeServiceBackend) Services(context.Context, protocol.SystemServicesRequest) (protocol.SystemServicesResult, error) {
	f.called = "services"
	return protocol.SystemServicesResult{Count: 1, Total: 1, Systemd: true}, nil
}

func (f *fakeServiceBackend) Service(context.Context, protocol.SystemServiceRequest) (protocol.SystemServiceResult, error) {
	f.called = "service"
	return protocol.SystemServiceResult{OK: true}, nil
}

func (f *fakeServiceBackend) Processes(context.Context, protocol.SystemProcessesRequest) (protocol.SystemProcessesResult, error) {
	f.called = "processes"
	return protocol.SystemProcessesResult{Count: 1, Total: 1}, nil
}

func (f *fakeServiceBackend) Kill(context.Context, protocol.SystemProcessKillRequest) (protocol.SystemProcessKillResult, error) {
	f.called = "kill"
	return protocol.SystemProcessKillResult{Terminated: true}, nil
}

func TestDispatchServiceFixedTools(t *testing.T) {
	backend := &fakeServiceBackend{}
	svc := &agentService{backend: backend}
	cases := []struct {
		tool string
		args string
		want string
	}{
		{protocol.SystemServicesTool, `{"state":"active","limit":5}`, "services"},
		{protocol.SystemServiceTool, `{"unit":"nginx.service","action":"restart"}`, "service"},
		{protocol.SystemProcessesTool, `{"sort":"cpu","limit":5}`, "processes"},
		{protocol.SystemProcessKillTool, `{"pid":42,"confirm":"42"}`, "kill"},
	}
	for _, tc := range cases {
		frame := execServiceToolWith(context.Background(), "id", &protocol.ToolCall{
			Tool: tc.tool, Args: json.RawMessage(tc.args),
		}, svc)
		if frame.ToolResult == nil || !frame.ToolResult.OK {
			t.Fatalf("%s frame = %+v", tc.tool, frame)
		}
		if backend.called != tc.want {
			t.Fatalf("%s called %q", tc.tool, backend.called)
		}
	}
}

func TestDispatchServiceRejectsInvalidRequestBeforeBackend(t *testing.T) {
	backend := &fakeServiceBackend{}
	svc := &agentService{backend: backend}
	frame := execServiceToolWith(context.Background(), "id", &protocol.ToolCall{
		Tool: protocol.SystemServiceTool,
		Args: json.RawMessage(`{"unit":"saopanel.service","action":"restart"}`),
	}, svc)
	if frame.ToolResult == nil || frame.ToolResult.Code != protocol.CodeUnitConfirm {
		t.Fatalf("frame = %+v", frame)
	}
	if backend.called != "" {
		t.Fatal("backend was called for an invalid request")
	}
}
