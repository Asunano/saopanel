package loop

// Model access, the system prompt, context trimming and the audit lines.

import (
	"context"
	"errors"
	"time"

	"saopanel/internal/ai/client"
	aitools "saopanel/internal/ai/tools"
	"saopanel/internal/core/audit"
)

// Wire payloads.
type (
	toolCallPayload struct {
		ID   string `json:"id"`
		Name string `json:"name"`
		Args string `json:"args"`
		// Risk is the tool's risk class, so the card can colour itself without
		// a second lookup in the browser. Unknown tools report read, which is
		// the least alarming label for a call that will not run.
		Risk string `json:"risk"`
	}
	toolResultPayload struct {
		ID        string `json:"id"`
		Name      string `json:"name"`
		OK        bool   `json:"ok"`
		Summary   string `json:"summary"`
		Truncated bool   `json:"truncated,omitempty"`
	}
	approvalPayload struct {
		ApprovalID string   `json:"approval_id"`
		Tool       string   `json:"tool"`
		Args       string   `json:"args"`
		Roots      []string `json:"roots,omitempty"`
	}
	deltaPayload struct {
		Text string `json:"text"`
	}
	errorPayload struct {
		Code         string `json:"code"`
		Msg          string `json:"msg"`
		RetryAfterMS int64  `json:"retry_after_ms,omitempty"`
	}
	donePayload struct {
		FinishReason string       `json:"finish_reason"`
		Usage        client.Usage `json:"usage"`
		Model        string       `json:"model"`
		ToolCalls    int          `json:"tool_calls"`
		SessionID    string       `json:"session_id"`
		Pending      string       `json:"pending_approval,omitempty"`
	}
)

// providerChoice is one resolved endpoint.
type providerChoice struct {
	ID      string
	BaseURL string
	Model   string
	Key     string
}

// pick returns the first enabled provider and resolves its key.
func (r *Runner) pick(ctx context.Context, s *Session) (providerChoice, error) {
	list, err := r.providers.List(ctx)
	if err != nil {
		return providerChoice{}, coded("provider_list_failed", "%v", err)
	}
	for _, p := range list {
		if !p.Enabled {
			continue
		}
		key, err := r.providers.Secret(ctx, p.ID)
		if err != nil {
			return providerChoice{}, coded("provider_key_unreadable", "%v", err)
		}
		if s.Model == "" {
			s.Model = p.Model
		}
		return providerChoice{ID: p.ID, BaseURL: p.BaseURL, Model: p.Model, Key: key}, nil
	}
	return providerChoice{}, coded("provider_not_configured", "no enabled provider; add one in settings")
}

// toolList projects the registry. A broken declaration fails the turn loudly
// rather than talking to a model that cannot call anything.
func (r *Runner) toolList() ([]aitools.Tool, error) { return aitools.List(r.reg, r.pol) }

// streamOnce runs one model call, retrying a timeout or an unreachable endpoint
// exactly once while the client has seen no token yet.
func (r *Runner) streamOnce(ctx context.Context, s *Session, p providerChoice,
	block string, specs []client.Tool, emit Emitter) (client.Result, error) {

	req := client.Request{
		BaseURL: p.BaseURL, Model: p.Model, APIKey: p.Key,
		Messages: r.messages(s, block), Tools: specs,
	}
	cb := client.Callbacks{OnDelta: func(text string) { emit(EventDelta, deltaPayload{Text: text}) }}

	ctx, cancel := context.WithDeadline(ctx, s.Deadline)
	defer cancel()

	res, err := r.client.Stream(ctx, req, cb)
	if err == nil || !retryable(err) || res.Deltas > 0 || ctx.Err() != nil {
		return res, err
	}
	select {
	case <-ctx.Done():
		return res, ctx.Err()
	case <-time.After(300 * time.Millisecond):
	}
	return r.client.Stream(ctx, req, cb)
}

func retryable(err error) bool {
	var ce *client.Error
	return errors.As(err, &ce) && ce.Retryable
}

// messages builds the request: system prompt first (with the catalogue), then
// the conversation, trimmed to the context budget.
func (r *Runner) messages(s *Session, block string) []client.Message {
	system := client.Message{Role: "system", Content: systemPrompt(block)}
	body := trimContext(s.Messages, r.limits.ContextChars)
	out := make([]client.Message, 0, len(body)+1)
	out = append(out, system)
	return append(out, body...)
}

// trimContext drops the oldest *groups* until the character budget fits (24k
// tokens approximated at 4 chars each).
//
// A group is one message, or an assistant message with tool calls plus the tool
// results that answer it. Dropping half a group would leave a tool result whose
// call is gone — a request a strict provider rejects, and a context that makes
// no sense to a lenient one. The system prompt and the newest group are never
// dropped: without the newest question there is nothing to answer.
func trimContext(msgs []client.Message, max int) []client.Message {
	if max <= 0 {
		return msgs
	}
	groups := groupMessages(msgs)
	total := 0
	for _, g := range groups {
		total += groupSize(g)
	}
	for total > max && len(groups) > 1 {
		// Drop the oldest droppable group: never a system message, never the
		// newest group.
		idx := -1
		for i := 0; i < len(groups)-1; i++ {
			if groups[i][0].Role != "system" {
				idx = i
				break
			}
		}
		if idx < 0 {
			break
		}
		total -= groupSize(groups[idx])
		groups = append(groups[:idx], groups[idx+1:]...)
	}
	out := make([]client.Message, 0, len(msgs))
	for _, g := range groups {
		out = append(out, g...)
	}
	return out
}

// groupMessages splits a conversation into assistant+tool groups.
func groupMessages(msgs []client.Message) [][]client.Message {
	out := make([][]client.Message, 0, len(msgs))
	for i := 0; i < len(msgs); i++ {
		group := []client.Message{msgs[i]}
		if msgs[i].Role == "assistant" && len(msgs[i].ToolCalls) > 0 {
			for i+1 < len(msgs) && msgs[i+1].Role == "tool" {
				i++
				group = append(group, msgs[i])
			}
		}
		out = append(out, group)
	}
	return out
}

func groupSize(g []client.Message) int {
	n := 0
	for _, m := range g {
		n += len(m.Content)
	}
	return n
}

// auditSession records the end of a turn.
func (r *Runner) auditSession(ctx context.Context, s *Session, errCode string, tokens int) {
	audit.Emit(ctx, audit.Event{
		Event: "ai.session", Module: "ai", SessionID: s.ID, Model: s.Model, Tokens: tokens,
		Extra: map[string]any{
			"tool_calls": s.CallsThisTurn, "tool_calls_total": s.CallsTotal,
			"approval_ids": s.ApprovalIDs, "error": errCode,
		},
	})
}

func (r *Runner) auditDecision(ctx context.Context, s *Session, approvalID, tool, decision string) {
	audit.Emit(ctx, audit.Event{
		Event: "ai.approval_decision", Module: "ai", SessionID: s.ID,
		Tool: tool, ApprovalID: approvalID, Actor: actorUser,
		Extra: map[string]any{"decision": decision},
	})
}
