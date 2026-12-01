package ai

// POST /chat and POST /approve (03 §12.2): the HTTP face of the turn loop.
//
// The module owns the two endpoints and nothing else: preconditions here, the
// loop in internal/ai/loop, the transport in sse. Because the module owns them,
// ai.enabled=false removes them exactly like the menu entry.
//
// This file is package ai, so it may not import internal/api — hence the emit
// adapter below and the sse package living in core.

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"saopanel/internal/ai/client"
	ailp "saopanel/internal/ai/loop"
	"saopanel/internal/core/nodehub"
	"saopanel/internal/core/sse"
	"saopanel/pkg/protocol"
)

const (
	// maxBody is generous for a chat turn and small enough to refuse a file.
	maxBody = 1 << 20
)

type chatRequest struct {
	Message   string           `json:"message"`
	Messages  []client.Message `json:"messages,omitempty"`
	SessionID string           `json:"session_id,omitempty"`
	// NodeID pins this turn to one node. Empty keeps the legacy "most recently
	// active node" behaviour; a non-empty value is validated before the stream
	// opens so the browser sees 404/409 instead of a mid-turn tool failure.
	NodeID string `json:"node_id,omitempty"`
}

type approveRequest struct {
	ApprovalID string `json:"approval_id"`
	Decision   string `json:"decision"`
}

// handleChat validates, then streams one turn.
func (m *Module) handleChat(w http.ResponseWriter, r *http.Request) {
	if !m.ready(w) {
		return
	}
	var body chatRequest
	if !decode(w, r, &body) {
		return
	}
	if body.Message == "" && len(body.Messages) == 0 {
		writeJSONError(w, http.StatusUnprocessableEntity, "args_invalid", "message is required")
		return
	}
	ctx, ok := m.turnContext(w, r, body.NodeID)
	if !ok {
		return
	}
	session := body.SessionID
	if session == "" {
		session = newSessionID()
	}
	in := ailp.TurnInput{Message: body.Message, History: body.Messages}
	m.stream(w, r.WithContext(ctx), session, func(ctx context.Context, emit ailp.Emitter) (ailp.TurnResult, error) {
		return m.deps.Loop.Turn(ctx, session, in, emit)
	})
}

// turnContext validates an explicit node selector and binds it to the turn.
// The check happens before SSE headers so an unknown or offline node is a
// normal JSON error the browser can classify.
func (m *Module) turnContext(w http.ResponseWriter, r *http.Request, raw string) (context.Context, bool) {
	if raw == "" {
		return r.Context(), true
	}
	id, err := protocol.NormalizeNodeID(raw)
	if err != nil {
		writeJSONError(w, http.StatusUnprocessableEntity, "args_invalid", "node_id: "+err.Error())
		return nil, false
	}
	if m.deps.Nodes == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "node_hub_unavailable",
			"the node hub is not wired; remove node_id to use the most recent node")
		return nil, false
	}
	for _, n := range m.deps.Nodes.List() {
		if n.ID != id {
			continue
		}
		if n.Status != "online" {
			writeJSONError(w, http.StatusConflict, protocol.CodeNodeOffline,
				"node "+id+" is offline")
			return nil, false
		}
		return nodehub.WithNodeID(r.Context(), id), true
	}
	writeJSONError(w, http.StatusNotFound, protocol.CodeNodeNotFound, "no such node: "+id)
	return nil, false
}

// handleApprove resumes the session waiting on one approval.
func (m *Module) handleApprove(w http.ResponseWriter, r *http.Request) {
	if !m.ready(w) {
		return
	}
	var body approveRequest
	if !decode(w, r, &body) {
		return
	}
	if body.ApprovalID == "" {
		writeJSONError(w, http.StatusUnprocessableEntity, "args_invalid", "approval_id is required")
		return
	}
	decision := strings.ToLower(strings.TrimSpace(body.Decision))
	if decision != "approve" && decision != "deny" {
		writeJSONError(w, http.StatusUnprocessableEntity, "invalid_decision",
			"decision must be approve or deny")
		return
	}
	m.stream(w, r, "", func(ctx context.Context, emit ailp.Emitter) (ailp.TurnResult, error) {
		return m.deps.Loop.Resume(ctx, body.ApprovalID, decision, emit)
	})
}

// run is one SSE response around a loop call.
type run func(ctx context.Context, emit ailp.Emitter) (ailp.TurnResult, error)

func (m *Module) stream(w http.ResponseWriter, r *http.Request, session string, fn run) {
	trace := newTurnTrace(session)
	defer m.recordTrace(trace)
	err := sse.Serve(w, r, m.deps.Streams, "panel", sse.Chat, m.log(), func(ctx context.Context, send func(sse.Event)) {
		// The loop emits transport-agnostic events; this closure is the only
		// place that knows they travel as SSE frames.
		var sentError, sentDone bool
		emit := func(event string, payload any) {
			trace.observe(event, payload)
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

// ready enforces the two preconditions: the layer must be usable at all.
func (m *Module) ready(w http.ResponseWriter) bool {
	if m.deps.Unavailable != nil {
		writeJSONError(w, http.StatusServiceUnavailable, "ai_unavailable",
			"the assistant is enabled but not usable: "+m.deps.Unavailable.Error())
		return false
	}
	if m.deps.Loop == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "ai_unavailable",
			"the assistant is enabled but its orchestrator is not wired")
		return false
	}
	return true
}

func decode(w http.ResponseWriter, r *http.Request, dst any) bool {
	dec := json.NewDecoder(io.LimitReader(r.Body, maxBody))
	if err := dec.Decode(dst); err != nil {
		writeJSONError(w, http.StatusUnprocessableEntity, "args_invalid", "body is not valid JSON: "+err.Error())
		return false
	}
	return true
}

// classifyLoopError maps a loop failure to a wire code for the log line; the
// stream itself already carried the error event.
func classifyLoopError(err error) (string, string, bool) {
	var ce *client.Error
	if errors.As(err, &ce) {
		return ce.Code, ce.Msg, ce.Retryable
	}
	var coded *ailp.CodedError
	if errors.As(err, &coded) {
		return coded.Code, coded.Msg, false
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return ailp.CodeTurnTimeout, "the turn timed out", false
	}
	return "turn_failed", err.Error(), false
}

func writeJSONError(w http.ResponseWriter, status int, code, msg string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"code": code, "msg": msg}})
}

func newSessionID() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "sess_unknown"
	}
	return "sess_" + hex.EncodeToString(b[:])
}
