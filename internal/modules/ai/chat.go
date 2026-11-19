package ai

// POST /chat (03 §12.2): one turn of the assistant, streamed.
//
// This milestone streams text and passes tool calls through; it does not run
// them. Execution — validate, approve, invoke, feed the result back — is the
// loop's job (next package), which is why a tool_call event is emitted and the
// turn ends with finish_reason=tool_calls.

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"saopanel/internal/ai/client"
	aitools "saopanel/internal/ai/tools"
	"saopanel/internal/core/audit"
	"saopanel/internal/core/sse"
)

const (
	// turnBudget bounds one request end to end; the client bounds each HTTP
	// attempt at 60s, so a turn can retry once inside this.
	turnBudget = 90 * time.Second
	// maxBody is generous for a chat turn and small enough to refuse a file.
	maxBody = 1 << 20
	// maxToolList caps the prompt's tool block until the loop owns trimming
	// (03 §3.2). It is a safety valve, not the final design.
	maxToolList = 40
)

// Event names on the wire. The SPA switches on these.
const (
	EventDelta  = "delta"
	EventTool   = "tool_call"
	EventApprov = "approval_required"
	EventError  = "error"
	EventDone   = "done"
)

type chatRequest struct {
	Message  string           `json:"message"`
	Messages []client.Message `json:"messages,omitempty"`
}

func (c chatRequest) conversation() []client.Message {
	if len(c.Messages) > 0 {
		out := make([]client.Message, 0, len(c.Messages)+1)
		out = append(out, systemMessage())
		return append(out, c.Messages...)
	}
	return []client.Message{systemMessage(), {Role: "user", Content: strings.TrimSpace(c.Message)}}
}

func (c chatRequest) empty() bool {
	if strings.TrimSpace(c.Message) != "" {
		return false
	}
	for _, m := range c.Messages {
		if strings.TrimSpace(m.Content) != "" {
			return false
		}
	}
	return true
}

type deltaPayload struct {
	Text string `json:"text"`
}

type toolPayload struct {
	ID   string          `json:"id"`
	Name string          `json:"name"`
	Args json.RawMessage `json:"args"`
}

type errorPayload struct {
	Code         string `json:"code"`
	Msg          string `json:"msg"`
	RetryAfterMS int64  `json:"retry_after_ms,omitempty"`
}

type donePayload struct {
	FinishReason string       `json:"finish_reason"`
	Usage        client.Usage `json:"usage"`
	Model        string       `json:"model"`
	ToolCalls    int          `json:"tool_calls"`
}

// handleChat validates, picks a provider and hands the stream to sse.Serve so
// the conversation queue (256, nothing dropped) applies.
func (m *Module) handleChat(w http.ResponseWriter, r *http.Request) {
	if m.deps.Providers == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "provider_not_configured",
			"no model provider is configured; add one in settings")
		return
	}
	var body chatRequest
	dec := json.NewDecoder(io.LimitReader(r.Body, maxBody))
	if err := dec.Decode(&body); err != nil {
		writeJSONError(w, http.StatusUnprocessableEntity, "args_invalid", "body is not valid JSON: "+err.Error())
		return
	}
	if body.empty() {
		writeJSONError(w, http.StatusUnprocessableEntity, "args_invalid", "message is required")
		return
	}
	prov, err := m.pickProvider(r.Context())
	if err != nil {
		writeJSONError(w, http.StatusConflict, "provider_not_configured", err.Error())
		return
	}
	key, err := m.deps.Providers.Secret(r.Context(), prov.ID)
	if err != nil {
		writeJSONError(w, http.StatusConflict, "provider_key_unreadable", err.Error())
		return
	}
	req := client.Request{
		BaseURL: prov.BaseURL, Model: prov.Model, APIKey: key,
		Messages: body.conversation(), Tools: m.toolSpecs(),
	}
	session := newSessionID()

	err = sse.Serve(w, r, m.deps.Streams, "panel", sse.Chat, m.deps.Logger, func(ctx context.Context, emit func(sse.Event)) {
		m.runTurn(ctx, emit, req, session)
	})
	if err != nil && !errors.Is(err, context.Canceled) {
		m.log().Debug("ai chat stream ended", "err", err, "session", session)
	}
}

// runTurn owns retry, the terminal events and the audit line.
func (m *Module) runTurn(ctx context.Context, emit func(sse.Event), req client.Request, session string) {
	ctx, cancel := context.WithTimeout(ctx, turnBudget)
	defer cancel()

	start := time.Now()
	res, emitted, err := m.attempt(ctx, req, emit)
	if err != nil && retryable(err) && emitted == 0 && ctx.Err() == nil {
		// One retry, only when the client has seen nothing yet: repeating a
		// half-delivered answer would duplicate text on screen.
		select {
		case <-ctx.Done():
			err = ctx.Err()
		case <-time.After(m.retryDelay()):
			res, _, err = m.attempt(ctx, req, emit)
		}
	}
	m.finish(ctx, emit, req, session, res, err, start)
}

// attempt runs one request and reports how many events the client has seen, so
// the caller knows whether a retry would be visible.
func (m *Module) attempt(ctx context.Context, req client.Request, emit func(sse.Event)) (client.Result, int, error) {
	seen := 0
	res, err := m.client().Stream(ctx, req, client.Callbacks{
		OnDelta: func(text string) {
			seen++
			emit(sse.Event{Name: EventDelta, Data: deltaPayload{Text: text}})
		},
	})
	if err != nil {
		return res, seen, err
	}
	for _, tc := range res.ToolCalls {
		seen++
		emit(sse.Event{Name: EventTool, Data: toolPayload{ID: tc.ID, Name: tc.Name, Args: tc.Args}})
	}
	return res, seen, nil
}

// finish emits the terminal event and writes the audit line either way.
func (m *Module) finish(ctx context.Context, emit func(sse.Event), req client.Request,
	session string, res client.Result, err error, start time.Time) {

	code, msg := "", ""
	var retryAfter time.Duration
	if err != nil {
		code, msg, retryAfter = classify(err)
		emit(sse.Event{Name: EventError, Data: errorPayload{
			Code: code, Msg: msg, RetryAfterMS: retryAfter.Milliseconds(),
		}})
		if errors.Is(err, context.Canceled) || errors.Is(ctx.Err(), context.Canceled) {
			m.log().Info("ai chat cancelled", "session", session, "model", req.Model)
		} else {
			m.log().Warn("ai chat failed", "session", session, "code", code)
		}
	} else {
		emit(sse.Event{Name: EventDone, Data: donePayload{
			FinishReason: res.FinishReason, Usage: res.Usage, Model: req.Model,
			ToolCalls: len(res.ToolCalls),
		}})
	}

	names := make([]string, 0, len(res.ToolCalls))
	for _, tc := range res.ToolCalls {
		names = append(names, tc.Name)
	}
	audit.Emit(ctx, audit.Event{
		Event: "ai.session", Module: Name, SessionID: session, Model: req.Model,
		Tokens: res.Usage.Total,
		Extra: map[string]any{
			"tool_calls": len(res.ToolCalls), "tool_names": names,
			"approval_ids": []string{}, "finish_reason": res.FinishReason,
			"elapsed_ms": time.Since(start).Milliseconds(), "error": code,
		},
	})
}

// classify maps a stream error to the wire code and message.
func classify(err error) (string, string, time.Duration) {
	var ce *client.Error
	if errors.As(err, &ce) {
		return ce.Code, ce.Msg, ce.RetryAfter
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return client.CodeTimeout, "the turn was cancelled", 0
	}
	return "internal", err.Error(), 0
}

func retryable(err error) bool {
	var ce *client.Error
	return errors.As(err, &ce) && ce.Retryable
}

// pickProvider returns the first enabled provider. Selection by model or by
// conversation lands with the loop.
func (m *Module) pickProvider(ctx context.Context) (providerChoice, error) {
	list, err := m.deps.Providers.List(ctx)
	if err != nil {
		return providerChoice{}, err
	}
	for _, p := range list {
		if p.Enabled {
			return providerChoice{ID: p.ID, BaseURL: p.BaseURL, Model: p.Model}, nil
		}
	}
	return providerChoice{}, errors.New("no enabled provider; add one in settings")
}

// toolSpecs projects the registry for the model. A projection error is not
// fatal for the turn: the assistant can still answer without tools, and saying
// so beats refusing to talk.
func (m *Module) toolSpecs() []client.Tool {
	if m.reg == nil {
		return nil
	}
	list, err := aitools.List(m.reg, m.deps.Policy)
	if err != nil {
		m.log().Warn("ai tool list unavailable", "err", err.Error())
		return nil
	}
	if len(list) > maxToolList {
		list = list[:maxToolList]
	}
	out := make([]client.Tool, 0, len(list))
	for _, t := range list {
		out = append(out, client.Tool{Name: t.Name, Description: t.Desc, Parameters: t.Schema})
	}
	return out
}

func systemMessage() client.Message {
	return client.Message{Role: "system", Content: strings.Join([]string{
		"你是 saopanel 的服务器运维助手。",
		"回答用中文，先给结论再给证据。工具调用由用户在界面上确认后才执行；",
		"不要声称自己已经执行过任何写操作。",
	}, "\n")}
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
