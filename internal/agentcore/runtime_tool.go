package agentcore

// The fixed runtime takeover tools. The panel can only ask for runtime
// detection and nginx adoption; no path, argv, shell or Redis-style operation
// crosses this boundary.

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"saopanel/pkg/protocol"
)

type runtimeDetectionService interface {
	Detect(context.Context) (protocol.RuntimeDetectResult, error)
}

type nginxAdoptService interface {
	Adopt(context.Context, protocol.NginxAdoptRequest) (protocol.NginxAdoptResult, error)
}

type runtimeServices struct {
	detect runtimeDetectionService
	nginx  nginxAdoptService
}

func (a *Agent) execRuntimeTool(ctx context.Context, id string, call *protocol.ToolCall) (protocol.Frame, bool) {
	if call == nil || (call.Tool != protocol.RuntimeDetectTool && call.Tool != protocol.NginxAdoptTool) {
		return protocol.Frame{}, false
	}
	root := agentRoot(a.opts)
	services := runtimeServices{
		detect: newRuntimeDetector(root, a.opts.Site),
		nginx:  newNginxManager(a.opts),
	}
	return execRuntimeToolWith(ctx, id, call, services)
}

func execRuntimeToolWith(ctx context.Context, id string, call *protocol.ToolCall,
	services runtimeServices) (protocol.Frame, bool) {
	if call == nil {
		return protocol.Frame{}, false
	}
	switch call.Tool {
	case protocol.RuntimeDetectTool:
		var req struct{}
		if len(strings.TrimSpace(string(call.Args))) != 0 {
			if err := decodeStrict(call.Args, &req); err != nil {
				return runtimeFrame(id, false, "args_invalid", err.Error(), nil), true
			}
		}
		if services.detect == nil {
			return runtimeFrame(id, false, protocol.CodeRuntimeDetectFailed,
				"runtime detector is not initialized", nil), true
		}
		res, err := services.detect.Detect(ctx)
		if err != nil {
			return runtimeErrorFrame(id, err, nil), true
		}
		return runtimeFrame(id, true, "", "", res), true
	case protocol.NginxAdoptTool:
		var req protocol.NginxAdoptRequest
		if err := decodeStrict(call.Args, &req); err != nil {
			return runtimeFrame(id, false, "args_invalid", err.Error(), nil), true
		}
		if err := validateNginxRequest(req); err != nil {
			return runtimeFrame(id, false, protocol.CodeTakeoverRequestInvalid, err.Error(), nil), true
		}
		if services.nginx == nil {
			return runtimeFrame(id, false, protocol.CodeTakeoverUnavailable,
				"nginx takeover is not initialized", nil), true
		}
		res, err := services.nginx.Adopt(ctx, req)
		if err != nil {
			return runtimeErrorFrame(id, err, res), true
		}
		return runtimeFrame(id, true, "", "", res), true
	default:
		return protocol.Frame{}, false
	}
}

func validateNginxRequest(req protocol.NginxAdoptRequest) error {
	if req.DryRun {
		if req.PlanToken != "" || req.Confirm != "" {
			return errors.New("dry_run 不接受 plan_token/confirm")
		}
		return nil
	}
	if strings.TrimSpace(req.PlanToken) == "" {
		return errors.New("apply 需要 plan_token")
	}
	if strings.TrimSpace(req.Confirm) == "" {
		return errors.New("apply 需要主机名 confirm")
	}
	return nil
}

func runtimeErrorFrame(id string, err error, result any) protocol.Frame {
	code := protocol.CodeTakeoverUnavailable
	var coded interface{ Code() string }
	if errors.As(err, &coded) {
		code = coded.Code()
	}
	return runtimeFrame(id, false, code, err.Error(), result)
}

func runtimeFrame(id string, ok bool, code, msg string, data any) protocol.Frame {
	var raw json.RawMessage
	if data != nil {
		if encoded, err := json.Marshal(data); err == nil {
			raw = encoded
		} else {
			ok, code, msg, raw = false, "internal", err.Error(), nil
		}
	}
	return protocol.Frame{Type: protocol.TypeToolResult, ID: id, ToolResult: &protocol.ToolResult{
		OK: ok, Code: code, Msg: msg, Data: raw,
	}}
}
