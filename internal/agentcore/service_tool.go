package agentcore

// Host service and process management. The agent owns every privileged read
// and write: systemctl is invoked with a fixed argv and /proc is read directly.
// The panel only sends a validated request from the closed protocol vocabulary.

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"saopanel/pkg/protocol"
)

type serviceBackend interface {
	Services(context.Context, protocol.SystemServicesRequest) (protocol.SystemServicesResult, error)
	Service(context.Context, protocol.SystemServiceRequest) (protocol.SystemServiceResult, error)
	Processes(context.Context, protocol.SystemProcessesRequest) (protocol.SystemProcessesResult, error)
	Kill(context.Context, protocol.SystemProcessKillRequest) (protocol.SystemProcessKillResult, error)
}

type agentService struct {
	backend serviceBackend
}

func newAgentService(procRoot string) *agentService {
	return &agentService{backend: newPlatformService(procRoot)}
}

func (a *Agent) execServiceTool(ctx context.Context, id string, call *protocol.ToolCall) (protocol.Frame, bool) {
	if call == nil {
		return protocol.Frame{}, false
	}
	switch call.Tool {
	case protocol.SystemServicesTool, protocol.SystemServiceTool,
		protocol.SystemProcessesTool, protocol.SystemProcessKillTool:
	default:
		return protocol.Frame{}, false
	}
	return execServiceToolWith(ctx, id, call, newAgentService(a.opts.ProcRoot)), true
}

func execServiceToolWith(ctx context.Context, id string, call *protocol.ToolCall, svc *agentService) protocol.Frame {
	if svc == nil || svc.backend == nil {
		return serviceErrorFrame(id, protocol.SystemCoded(protocol.CodeSystemUnavailable, "系统管理器未初始化"))
	}
	runCtx, cancel := context.WithTimeout(ctx, protocol.SystemTimeout(call.Tool))
	defer cancel()
	data, err := dispatchService(runCtx, svc.backend, call)
	if err != nil {
		return serviceErrorFrame(id, err)
	}
	return serviceFrame(id, true, "", "", data)
}

func dispatchService(ctx context.Context, b serviceBackend, call *protocol.ToolCall) (any, error) {
	switch call.Tool {
	case protocol.SystemServicesTool:
		var req protocol.SystemServicesRequest
		if err := decodeStrict(call.Args, &req); err != nil {
			return nil, protocol.SystemCoded(protocol.CodeSystemRequest, err.Error())
		}
		if err := protocol.NormalizeServicesRequest(&req); err != nil {
			return nil, err
		}
		return b.Services(ctx, req)
	case protocol.SystemServiceTool:
		var req protocol.SystemServiceRequest
		if err := decodeStrict(call.Args, &req); err != nil {
			return nil, protocol.SystemCoded(protocol.CodeSystemRequest, err.Error())
		}
		if err := protocol.NormalizeServiceRequest(&req); err != nil {
			return nil, err
		}
		return b.Service(ctx, req)
	case protocol.SystemProcessesTool:
		var req protocol.SystemProcessesRequest
		if err := decodeStrict(call.Args, &req); err != nil {
			return nil, protocol.SystemCoded(protocol.CodeSystemRequest, err.Error())
		}
		if err := protocol.NormalizeProcessesRequest(&req); err != nil {
			return nil, err
		}
		return b.Processes(ctx, req)
	case protocol.SystemProcessKillTool:
		var req protocol.SystemProcessKillRequest
		if err := decodeStrict(call.Args, &req); err != nil {
			return nil, protocol.SystemCoded(protocol.CodeSystemRequest, err.Error())
		}
		if err := protocol.NormalizeKillRequest(&req); err != nil {
			return nil, err
		}
		return b.Kill(ctx, req)
	default:
		return nil, protocol.SystemCoded(protocol.CodeSystemRequest, "不支持的系统操作")
	}
}

func serviceErrorFrame(id string, err error) protocol.Frame {
	code := protocol.SystemCodeOf(err)
	if code == "" {
		if errors.Is(err, context.DeadlineExceeded) {
			code = protocol.CodeSystemTimeout
		} else {
			code = protocol.CodeSystemError
		}
	}
	return serviceFrame(id, false, code, err.Error(), nil)
}

func serviceFrame(id string, ok bool, code, msg string, data any) protocol.Frame {
	var raw []byte
	if data != nil {
		encoded, err := json.Marshal(data)
		if err != nil {
			ok, code, msg = false, "internal", err.Error()
		} else {
			raw = encoded
		}
	}
	return protocol.Frame{Type: protocol.TypeToolResult, ID: id, ToolResult: &protocol.ToolResult{
		OK: ok, Code: code, Msg: msg, Data: raw,
	}}
}

// serviceTestClock is shared by the parser tests so they never depend on the
// wall clock.
func serviceTestClock() time.Time { return time.Unix(1_700_000_000, 0).UTC() }
