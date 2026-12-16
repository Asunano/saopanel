package loop

// The loop itself: stream, execute or suspend, repeat.

import (
	"context"

	"saopanel/internal/ai/client"
)

// run is the loop itself: stream, execute or suspend, repeat.
func (r *Runner) run(ctx context.Context, s *Session, emit Emitter) (TurnResult, error) {
	// No provider is current until pick succeeds. Clearing first prevents a
	// disabled or failed provider from leaving the previous model in done.
	s.Model, s.Provider = "", ""
	toolList, err := r.toolList()
	if err != nil {
		return r.failTurn(ctx, s, emit, coded("tool_list_error", "%v", err))
	}
	p, err := r.pick(ctx, s)
	if err != nil {
		return r.failTurn(ctx, s, emit, err)
	}
	specs, wireNames := ToolSpecsAndNames(toolList)
	block := ToolBlock(toolList)
	// The visible catalogue is also the call allowlist for this turn: a tool a
	// disabled skill removed cannot be called by name from an older context.
	s.Allowed = toolNameSet(toolList)

	for i := 0; i < maxModelCalls; i++ {
		if r.now().After(s.Deadline) {
			return r.failTurn(ctx, s, emit, coded(CodeTurnTimeout, "the turn exceeded %s", r.limits.Turn))
		}
		if s.loopDetected() {
			// The same call failed the same way twice in a row. Another attempt
			// cannot produce a different answer, so end the turn with advice
			// instead of spending the rest of the budget on it.
			return r.failTurn(ctx, s, emit, coded(CodeToolLoop,
				"工具 %s 以相同参数连续失败 %d 次，本轮已停止。请改用其它方法（例如先查询现状）或缩小查询范围，不要重复同一调用。",
				s.FailTool, s.FailStreak))
		}
		res, err := r.streamOnce(ctx, s, p, block, specs, emit)
		if err != nil {
			return r.failTurn(ctx, s, emit, err)
		}
		s.Tokens += res.Usage.Total
		if len(res.ToolCalls) == 0 {
			return r.finish(ctx, s, res, emit)
		}
		calls := normalizeToolCalls(s, res.ToolCalls)
		mapWireNames(calls, wireNames)
		if err := appendAssistantTurn(s, res, calls); err != nil {
			return r.failTurn(ctx, s, emit, err)
		}
		startBatch(s, calls)
		complete, err := r.runBatch(ctx, s, emit)
		if err != nil {
			return r.failTurn(ctx, s, emit, err)
		}
		if !complete {
			return r.suspend(ctx, s, emit)
		}
	}
	return r.failTurn(ctx, s, emit, coded(CodeTurnLimit, "the model kept calling tools; turn stopped"))
}

// mapWireNames turns the provider's wire names back into the catalogue names
// the loop and the turn's allowlist use.
func mapWireNames(calls []client.ToolCall, wireNames map[string]string) {
	for i := range calls {
		if real, ok := wireNames[calls[i].Name]; ok {
			calls[i].WireName = calls[i].Name
			calls[i].Name = real
		}
	}
}

// appendAssistantTurn writes the model's answer and its tool calls into the
// session history. An oversized call is refused before the assistant message is
// written: a call that large is unusable, and keeping it in history would
// charge every later request for it.
func appendAssistantTurn(s *Session, res client.Result, calls []client.ToolCall) error {
	if bad, over := oversizedCall(calls); over {
		return coded("args_too_large",
			"工具 %s 的参数有 %d 字节，超过单次调用 %d 字节的上限；请缩小范围后重试",
			bad.Name, len(bad.Args), maxToolCallArgs)
	}
	s.Messages = append(s.Messages, client.Message{
		Role: "assistant", Content: res.Content, ReasoningContent: res.Reasoning,
		ToolCalls: client.AssistantToolCalls(calls),
	})
	return nil
}
