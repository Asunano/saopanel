package ai

// One SSE response around a loop call: the loop emits transport-agnostic
// events, and this closure is the only place that knows they travel as SSE
// frames.

import (
	"context"
	"errors"
	"net/http"

	ailp "saopanel/internal/ai/loop"
	"saopanel/internal/core/sse"
)

// run is one SSE response around a loop call.
type run func(ctx context.Context, emit ailp.Emitter) (ailp.TurnResult, error)

func (m *Module) stream(w http.ResponseWriter, r *http.Request, session string, draft *turnDraft, fn run) {
	trace := newTurnTrace(session)
	defer m.recordTrace(trace)
	err := sse.Serve(w, r, m.deps.Streams, "panel", sse.Chat, m.log(), func(ctx context.Context, send func(sse.Event)) {
		// The loop emits transport-agnostic events; this closure is the only
		// place that knows they travel as SSE frames.
		var sentError, sentDone bool
		emit := func(event string, payload any) {
			trace.observe(event, payload)
			if draft != nil {
				draft.observe(event, payload)
			}
			if event == ailp.EventError {
				sentError = true
			}
			if event == ailp.EventDone {
				sentDone = true
			}
			send(sse.Event{Name: event, Data: payload})
		}
		res, fnErr := fn(ctx, emit)
		if errors.Is(fnErr, context.Canceled) {
			return
		}
		// A stream that opened must end with terminal frames. If the loop
		// already sent them this is a no-op; if it returned early they are
		// synthesized here so the browser never sees a silent 200.
		if fnErr != nil {
			code, msg, _ := classifyLoopError(fnErr)
			m.log().Warn("ai turn ended", "session", session, "code", code, "msg", msg)
			if !sentError {
				emit(ailp.EventError, sseErrorPayload(code, msg, res))
			}
			if !sentDone {
				emit(ailp.EventDone, sseDonePayload(res))
			}
			return
		}
		if !sentError && !sentDone {
			emit(ailp.EventError, sseErrorPayload("turn_incomplete",
				"the turn ended without a terminal frame", res))
		}
		if !sentDone {
			emit(ailp.EventDone, sseDonePayload(res))
		}
	})
	if err != nil && !errors.Is(err, context.Canceled) {
		m.log().Debug("ai stream ended", "err", err, "session", session)
	}
	if draft != nil {
		status := "done"
		if err != nil || r.Context().Err() != nil {
			status = "interrupted"
		}
		draft.finish(status)
	}
}

// sseErrorPayload mirrors the loop's error frame. The module cannot use the
// loop's unexported payload type, but the JSON field names are part of the wire.
func sseErrorPayload(code, msg string, res ailp.TurnResult) map[string]any {
	out := map[string]any{"code": code, "msg": msg}
	if res.Pending != "" {
		out["pending_approval"] = res.Pending
	}
	if res.Committed {
		out["approval_committed"] = true
	}
	if res.Decision != "" {
		out["decision"] = res.Decision
	}
	if res.Provider != "" {
		out["provider_id"] = res.Provider
	}
	return out
}

func sseDonePayload(res ailp.TurnResult) map[string]any {
	out := map[string]any{
		"finish_reason": "error",
		"model":         res.Model,
		"tool_calls":    res.ToolCalls,
		"session_id":    res.SessionID,
	}
	if res.Provider != "" {
		out["provider_id"] = res.Provider
	}
	if res.Pending != "" {
		out["pending_approval"] = res.Pending
	}
	if res.Committed {
		out["approval_committed"] = true
	}
	if res.Decision != "" {
		out["decision"] = res.Decision
	}
	return out
}
