package loop

// Tool-call batches: one assistant response can name several calls, and a human
// approval in the middle must pause, not discard the rest. Ids are normalized
// before the assistant message is written, so history, approvals and tool
// results all name the same call.

import (
	"context"
	"encoding/json"

	"saopanel/internal/ai/callids"
	"saopanel/internal/ai/client"
)

// normalizeToolCalls assigns every call a unique id before it enters history.
func normalizeToolCalls(s *Session, calls []client.ToolCall) []client.ToolCall {
	return callids.Normalize(calls, usedCallIDs(s))
}

// maxToolCallArgs bounds one call's argument blob. The model can emit an
// arbitrarily long argument string, and it would be charged against the context
// budget (and echoed back in every later request) without ever being usable:
// every tool's schema is orders of magnitude smaller. Refusing it before the
// assistant message is written keeps the history consistent.
const maxToolCallArgs = 128 << 10

// oversizedCall returns the first call whose arguments exceed the limit.
func oversizedCall(calls []client.ToolCall) (client.ToolCall, bool) {
	for _, c := range calls {
		if len(c.Args) > maxToolCallArgs {
			return c, true
		}
	}
	return client.ToolCall{}, false
}

// usedCallIDs collects ids already in history. A batch is written before it runs,
// so this also covers the calls of the current assistant message.
func usedCallIDs(s *Session) map[string]bool {
	used := map[string]bool{}
	for _, m := range s.Messages {
		for _, tc := range m.ToolCalls {
			if tc.ID != "" {
				used[tc.ID] = true
			}
		}
	}
	return used
}

// startBatch remembers the whole response before the first call runs. BatchRound
// names this assistant message for the repeated-call breaker.
func startBatch(s *Session, calls []client.ToolCall) {
	s.Batch = calls
	s.BatchIndex = 0
	s.BatchRound++
}

// runBatch executes calls from BatchIndex onward. It stops at the first call
// that needs a human and returns complete=false; BatchIndex still names that
// call, and Pending carries its id and arguments.
func (r *Runner) runBatch(ctx context.Context, s *Session, emit Emitter) (bool, error) {
	for s.BatchIndex < len(s.Batch) {
		call := s.Batch[s.BatchIndex]
		pending, err := r.handleCall(ctx, s, call, emit)
		if err != nil {
			// A half-executed assistant message is illegal: fill the current
			// call and every call after it before ending the turn.
			r.failBatch(ctx, s, emit, err)
			return false, err
		}
		if pending {
			r.store.Put(s)
			return false, nil
		}
		s.BatchIndex++
	}
	s.Batch = nil
	s.BatchIndex = 0
	return true, nil
}

// advanceBatch moves past the call a human just answered, then runs the rest.
// It is the resume-side twin of runBatch.
func (r *Runner) advanceBatch(ctx context.Context, s *Session, call client.ToolCall,
	emit Emitter) (bool, error) {
	if s.BatchIndex < len(s.Batch) && s.Batch[s.BatchIndex].ID == call.ID {
		s.BatchIndex++
	}
	return r.runBatch(ctx, s, emit)
}

// failBatch closes every call that has not produced a result yet. beginCall,
// approvals.Create and other pre-execution failures happen before any result,
// so the current index and everything after it are filled with a coded error.
func (r *Runner) failBatch(ctx context.Context, s *Session, emit Emitter, err error) {
	code, msg, _ := classifyError(err)
	r.failRemaining(ctx, s, emit, s.BatchIndex, code, msg)
}

// failRemaining writes the same structured error for [start, len(Batch)) and
// clears the half-batch. It never touches calls before start: those already
// have their real result.
func (r *Runner) failRemaining(ctx context.Context, s *Session, emit Emitter,
	start int, code, msg string) {
	for i := start; i < len(s.Batch); i++ {
		body, _ := json.Marshal(map[string]string{"error": code, "message": msg})
		r.appendToolResult(ctx, s, emit, s.Batch[i], "", false, string(body))
	}
	s.Batch = nil
	s.BatchIndex = 0
	s.Pending = nil
	r.store.Put(s)
}
