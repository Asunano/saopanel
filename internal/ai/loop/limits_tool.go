package loop

// The model-facing budget escape hatch. This is deliberately a loop-owned
// meta tool, not a registry module: it changes the loop's own accounting and
// must not be reachable through the normal invoke path. It is still announced
// with the other tools so the model can ask before the 128th call instead of
// failing the turn after it.

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"saopanel/internal/ai/client"
	aitools "saopanel/internal/ai/tools"
	"saopanel/internal/core/audit"
	"saopanel/pkg/tool"
)

const (
	// RequestMoreCallsTool is the provider-visible name after dot-to-underscore
	// translation.
	RequestMoreCallsTool = "ai.request_more_calls"
	// maxExtraTurnCalls keeps a self-service escalation bounded. The base
	// per-turn budget is 128, so the hard ceiling is 512 calls.
	maxExtraTurnCalls  = 384
	maxGrantPerRequest = 128
	moreCallsReasonMax = 800
)

type moreCallsArgs struct {
	Calls  int    `json:"calls"`
	Reason string `json:"reason"`
}

func requestMoreCallsTool() aitools.Tool {
	return aitools.Tool{
		Name:   RequestMoreCallsTool,
		Desc:   "本轮工具调用快用完时申请额外次数；calls 为 1–128，reason 说明长任务尚未完成的原因",
		Risk:   tool.RiskRead.String(),
		Schema: json.RawMessage(`{"type":"object","required":["calls","reason"],"properties":{"calls":{"type":"integer","minimum":1,"maximum":128},"reason":{"type":"string"}}}`),
	}
}

func parseMoreCalls(raw json.RawMessage) (moreCallsArgs, error) {
	var in moreCallsArgs
	if err := json.Unmarshal(raw, &in); err != nil {
		return in, fmt.Errorf("args_invalid: calls and reason are required")
	}
	if in.Calls < 1 || in.Calls > maxGrantPerRequest {
		return in, fmt.Errorf("args_invalid: calls must be between 1 and %d", maxGrantPerRequest)
	}
	in.Reason = strings.TrimSpace(in.Reason)
	if in.Reason == "" {
		return in, fmt.Errorf("args_invalid: reason is required")
	}
	if len(in.Reason) > moreCallsReasonMax {
		return in, fmt.Errorf("args_invalid: reason is longer than %d bytes", moreCallsReasonMax)
	}
	return in, nil
}

// grantMoreCalls is the pure accounting half, kept separate so the cap can be
// tested without an HTTP server or a registry.
func (r *Runner) grantMoreCalls(s *Session, requested int) (int, error) {
	if requested < 1 {
		return 0, coded("args_invalid", "calls must be at least 1")
	}
	if requested > maxGrantPerRequest {
		requested = maxGrantPerRequest
	}
	left := maxExtraTurnCalls - s.ExtraTurnCalls
	if left <= 0 {
		return 0, coded("limit_request_denied",
			"extra call budget is already at its %d-call ceiling", maxExtraTurnCalls)
	}
	if requested > left {
		requested = left
	}
	s.ExtraTurnCalls += requested
	return requested, nil
}

// handleMoreCalls runs before beginCall: granting must happen before the
// normal limit check, otherwise the escape hatch itself would be blocked.
// A denied request still produces a visible failed tool card, but does not
// consume a call slot (there is nothing left to consume).
func (r *Runner) handleMoreCalls(ctx context.Context, s *Session,
	call client.ToolCall, emit Emitter) (bool, error) {

	cardID := nextCardID(s)
	args, err := parseMoreCalls(call.Args)
	if err != nil {
		r.emitCall(ctx, s, call, cardID, emit)
		r.appendToolResult(ctx, s, emit, call, cardID, false, "error "+err.Error())
		r.noteOutcome(s, call, false, "args_invalid")
		return false, nil
	}
	granted, err := r.grantMoreCalls(s, args.Calls)
	if err != nil {
		r.emitCall(ctx, s, call, cardID, emit)
		r.appendToolResult(ctx, s, emit, call, cardID, false, "error "+err.Error())
		code := "limit_request_denied"
		if ce, ok := err.(*CodedError); ok {
			code = ce.Code
		}
		r.noteOutcome(s, call, false, code)
		audit.Emit(ctx, audit.Event{
			Event: "ai.limit_request", Module: "ai", SessionID: s.ID, Tool: call.Name,
			Extra: map[string]any{"requested": args.Calls, "granted": 0, "reason": args.Reason},
		})
		return false, nil
	}
	if err := r.beginCall(s); err != nil {
		s.ExtraTurnCalls -= granted
		return false, err
	}

	r.emitCall(ctx, s, call, cardID, emit)
	summary, _ := json.Marshal(map[string]any{
		"granted":          granted,
		"extra_turn_calls": s.ExtraTurnCalls,
		"turn_limit":       r.limits.PerTurn + s.ExtraTurnCalls,
		"used_this_turn":   s.CallsThisTurn,
	})
	r.appendToolResult(ctx, s, emit, call, cardID, true, string(summary))
	r.noteOutcome(s, call, true, "")
	audit.Emit(ctx, audit.Event{
		Event: "ai.limit_request", Module: "ai", SessionID: s.ID, Tool: call.Name,
		Extra: map[string]any{
			"requested": args.Calls, "granted": granted, "extra": s.ExtraTurnCalls,
			"reason": args.Reason,
		},
	})
	return false, nil
}
