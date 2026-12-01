package agentcore

import (
	"context"
	"encoding/json"
	"testing"

	"saopanel/pkg/protocol"
)

type fakeRuntimeDetector struct {
	result protocol.RuntimeDetectResult
	err    error
	called bool
}

func (f *fakeRuntimeDetector) Detect(context.Context) (protocol.RuntimeDetectResult, error) {
	f.called = true
	return f.result, f.err
}

type fakeNginxAdopt struct {
	req    protocol.NginxAdoptRequest
	result protocol.NginxAdoptResult
	err    error
	called bool
}

func (f *fakeNginxAdopt) Adopt(_ context.Context, req protocol.NginxAdoptRequest) (protocol.NginxAdoptResult, error) {
	f.called, f.req = true, req
	return f.result, f.err
}

func TestExecRuntimeToolDetectIsStrictAndAcceptsEmptyArgs(t *testing.T) {
	fake := &fakeRuntimeDetector{result: protocol.RuntimeDetectResult{
		Systemd: false, SystemdCode: protocol.CodeSystemdUnavailable,
	}}
	call := &protocol.ToolCall{Tool: protocol.RuntimeDetectTool}
	frame, ok := execRuntimeToolWith(context.Background(), "detect", call,
		runtimeServices{detect: fake})
	if !ok || frame.ToolResult == nil || !frame.ToolResult.OK || !fake.called {
		t.Fatalf("frame = %+v called=%v", frame, fake.called)
	}

	call.Args = json.RawMessage(`{"shell":"sh"}`)
	fake.called = false
	frame, ok = execRuntimeToolWith(context.Background(), "detect", call,
		runtimeServices{detect: fake})
	if !ok || frame.ToolResult == nil || frame.ToolResult.OK ||
		frame.ToolResult.Code != "args_invalid" || fake.called {
		t.Fatalf("unknown args frame = %+v called=%v", frame, fake.called)
	}

	call.Args = json.RawMessage(`{} {}`)
	frame, ok = execRuntimeToolWith(context.Background(), "detect", call,
		runtimeServices{detect: fake})
	if !ok || frame.ToolResult == nil || frame.ToolResult.Code != "args_invalid" {
		t.Fatalf("trailing JSON frame = %+v", frame)
	}
}

func TestExecRuntimeToolNginxValidationAndErrorMapping(t *testing.T) {
	nginx := &fakeNginxAdopt{result: protocol.NginxAdoptResult{
		Hostname: "test-host", State: "adopted", Applied: true, Reloaded: true,
	}}
	call := &protocol.ToolCall{
		Tool: protocol.NginxAdoptTool,
		Args: json.RawMessage(`{"dry_run":true,"plan_token":"not-allowed"}`),
	}
	frame, ok := execRuntimeToolWith(context.Background(), "nginx", call,
		runtimeServices{nginx: nginx})
	if !ok || frame.ToolResult == nil || frame.ToolResult.Code != protocol.CodeTakeoverRequestInvalid {
		t.Fatalf("invalid dry-run frame = %+v", frame)
	}

	call.Args = json.RawMessage(`{"plan_token":"token"}`)
	frame, ok = execRuntimeToolWith(context.Background(), "nginx", call,
		runtimeServices{nginx: nginx})
	if !ok || frame.ToolResult == nil || frame.ToolResult.Code != protocol.CodeTakeoverRequestInvalid {
		t.Fatalf("missing confirm frame = %+v", frame)
	}

	call.Args = json.RawMessage(`{"plan_token":"token","confirm":"test-host"}`)
	frame, ok = execRuntimeToolWith(context.Background(), "nginx", call,
		runtimeServices{nginx: nginx})
	if !ok || frame.ToolResult == nil || !frame.ToolResult.OK || !nginx.called ||
		nginx.req.DryRun || nginx.req.PlanToken != "token" {
		t.Fatalf("valid apply frame = %+v request=%+v", frame, nginx.req)
	}

	nginx = &fakeNginxAdopt{err: &codedError{code: protocol.CodeNginxBusy, msg: "busy"}}
	frame, ok = execRuntimeToolWith(context.Background(), "nginx", call,
		runtimeServices{nginx: nginx})
	if !ok || frame.ToolResult == nil || frame.ToolResult.OK ||
		frame.ToolResult.Code != protocol.CodeNginxBusy {
		t.Fatalf("busy frame = %+v", frame)
	}
}

func TestExecRuntimeToolIgnoresOtherTools(t *testing.T) {
	call := &protocol.ToolCall{Tool: "runtime.other", Args: json.RawMessage(`{}`)}
	if _, ok := execRuntimeToolWith(context.Background(), "x", call, runtimeServices{}); ok {
		t.Fatal("unknown runtime tool was handled")
	}
	if _, ok := execRuntimeToolWith(context.Background(), "x", nil, runtimeServices{}); ok {
		t.Fatal("nil call was handled")
	}
}
