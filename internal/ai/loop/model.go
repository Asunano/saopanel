package loop

// Model access, the system prompt, context trimming and the audit lines.

import (
	"context"
	"errors"
	"time"

	"saopanel/internal/ai/client"
	"saopanel/internal/ai/endpoint"
	"saopanel/internal/ai/provider"
	aitools "saopanel/internal/ai/tools"
	"saopanel/internal/core/audit"
	"saopanel/internal/core/nodehub"
)

// Wire payloads.
type (
	toolCallPayload struct {
		ID     string `json:"id"`
		CardID string `json:"card_id"`
		Name   string `json:"name"`
		Args   string `json:"args"`
		// ArgsBytes and ArgsTruncated describe the preview, not the approval
		// frame: the card may shorten a long blob, the modal never does.
		ArgsBytes     int  `json:"args_bytes"`
		ArgsTruncated bool `json:"args_truncated,omitempty"`
		// Risk is the tool's risk class, so the card can colour itself without
		// a second lookup in the browser. Unknown tools report read, which is
		// the least alarming label for a call that will not run.
		Risk string `json:"risk"`
		// Node is the explicit execution target, empty when the turn uses the
		// most recently active node.
		Node string `json:"node,omitempty"`
	}
	toolResultPayload struct {
		ID        string `json:"id"`
		CardID    string `json:"card_id,omitempty"`
		Name      string `json:"name"`
		OK        bool   `json:"ok"`
		Summary   string `json:"summary"`
		Truncated bool   `json:"truncated,omitempty"`
	}
	approvalPayload struct {
		ApprovalID string `json:"approval_id"`
		// CallID names the exact tool call this approval gates. CardID is the
		// browser's unique binding even when a model repeats its own id.
		CallID    string   `json:"call_id"`
		CardID    string   `json:"card_id"`
		Tool      string   `json:"tool"`
		Args      string   `json:"args"`
		ArgsBytes int      `json:"args_bytes"`
		Roots     []string `json:"roots,omitempty"`
		// Node is the node the approved call will run on.
		Node string `json:"node,omitempty"`
		// Plan is present in plan approval mode (never for destructive calls).
		Plan *approvalPlanPayload `json:"plan,omitempty"`
	}
	approvalPlanPayload struct {
		PlanID    string   `json:"plan_id"`
		Scope     string   `json:"scope"`
		Tools     []string `json:"tools"`
		Remaining int      `json:"remaining"`
		Mode      string   `json:"mode"`
		ExpiresAt int64    `json:"expires_at"`
	}
	grantPayload struct {
		PlanID    string   `json:"plan_id"`
		Owners    []string `json:"owners"`
		Tools     []string `json:"tools"`
		Remaining int      `json:"remaining"`
		Mode      string   `json:"mode"`
		ExpiresAt int64    `json:"expires_at"`
	}
	grantUsedPayload struct {
		PlanID    string `json:"plan_id"`
		Tool      string `json:"tool"`
		Remaining int    `json:"remaining"`
	}
	deltaPayload struct {
		Text string `json:"text"`
	}
	errorPayload struct {
		Code         string `json:"code"`
		Msg          string `json:"msg"`
		RetryAfterMS int64  `json:"retry_after_ms,omitempty"`
		Pending      string `json:"pending_approval,omitempty"`
		// Committed is true once the store accepted the human decision. The
		// browser uses Decision to settle the card even if a later step failed.
		Committed bool   `json:"approval_committed,omitempty"`
		Decision  string `json:"decision,omitempty"`
		Provider  string `json:"provider_id,omitempty"`
	}
	donePayload struct {
		FinishReason string       `json:"finish_reason"`
		Usage        client.Usage `json:"usage"`
		Model        string       `json:"model"`
		ProviderID   string       `json:"provider_id,omitempty"`
		ToolCalls    int          `json:"tool_calls"`
		SessionID    string       `json:"session_id"`
		Pending      string       `json:"pending_approval,omitempty"`
		Committed    bool         `json:"approval_committed,omitempty"`
		Decision     string       `json:"decision,omitempty"`
	}
)

// providerChoice is one resolved endpoint.
type providerChoice struct {
	ID              string
	BaseURL         string
	Model           string
	Key             string
	Thinking        string
	ReasoningEffort string
	ContextTokens   int64
	MaxOutputTokens int64
}

// pick returns the first usable enabled provider and resolves its key. A row
// saved before the /v1 rule is skipped, never fed to the HTTP client as-is.
func (r *Runner) pick(ctx context.Context, s *Session) (providerChoice, error) {
	list, err := r.providers.List(ctx)
	if err != nil {
		return providerChoice{}, coded("provider_list_failed", "%v", err)
	}
	invalid := false
	for _, p := range list {
		if !p.Enabled || !provider.KindSupported(p.Kind) {
			continue
		}
		if _, err := endpoint.NormalizeBaseURL(p.BaseURL); err != nil {
			invalid = true
			continue
		}
		key, err := r.providers.Secret(ctx, p.ID)
		if err != nil {
			return providerChoice{}, coded("provider_key_unreadable", "%v", err)
		}
		// The provider is the truth for this request. Updating every pick keeps
		// the header and done.model in step when the operator switches models.
		s.Model = p.Model
		s.Provider = p.ID
		return providerChoice{
			ID: p.ID, BaseURL: p.BaseURL, Model: p.Model, Key: key,
			Thinking: p.Thinking, ReasoningEffort: p.ReasoningEffort,
			ContextTokens: p.ContextTokens, MaxOutputTokens: p.MaxOutputTokens,
		}, nil
	}
	if invalid {
		return providerChoice{}, coded("provider_base_url_invalid",
			"the enabled model's base_url is invalid; disable it or add a /v1 endpoint")
	}
	return providerChoice{}, coded("provider_not_configured", "no enabled provider; add one in settings")
}

// toolList projects the registry. A broken declaration fails the turn loudly
// rather than talking to a model that cannot call anything. The loop-owned
// budget tool is appended last; it is not a registry capability and never
// reaches invoke.
func (r *Runner) toolList() ([]aitools.Tool, error) {
	list, err := aitools.List(r.reg, r.pol)
	if err != nil {
		return nil, err
	}
	if r.toolFilter != nil {
		list = r.toolFilter(list)
	}
	return append(list, requestMoreCallsTool()), nil
}

// streamOnce runs one model call, retrying a timeout or an unreachable endpoint
// exactly once while the client has seen no token yet.
func (r *Runner) streamOnce(ctx context.Context, s *Session, p providerChoice,
	block string, specs []client.Tool, emit Emitter) (client.Result, error) {

	req := client.Request{
		BaseURL: p.BaseURL, Model: p.Model, APIKey: p.Key,
		Messages: r.messages(s, block, p), Tools: specs,
		Thinking: p.Thinking, ReasoningEffort: p.ReasoningEffort,
		MaxTokens: p.MaxOutputTokens,
	}
	cb := client.Callbacks{
		OnDelta:     func(text string) { emit(EventDelta, deltaPayload{Text: text}) },
		OnReasoning: func(text string) { emit(EventReasoning, deltaPayload{Text: text}) },
	}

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
// the conversation, trimmed to the context budget. A provider-level
// context_tokens wins over the panel default; it is a token budget, while the
// stored value counts characters, so four characters approximate one token.
func (r *Runner) messages(s *Session, block string, p providerChoice) []client.Message {
	hints := ""
	if r.skillHints != nil {
		hints = r.skillHints()
	}
	content := systemPrompt(block, hints) + attachmentBlock(s.Attachments)
	system := client.Message{Role: "system", Content: content}
	limit := r.limits.ContextChars
	if p.ContextTokens > 0 {
		if chars := p.ContextTokens * 4; chars <= 4*1024*1024 {
			limit = int(chars)
		} else {
			limit = 4 * 1024 * 1024
		}
	}
	body := trimContext(s.Messages, limit)
	out := make([]client.Message, 0, len(body)+1)
	out = append(out, system)
	return append(out, body...)
}

// toolNameSet projects the visible catalogue into a lookup for validate.
func toolNameSet(list []aitools.Tool) map[string]bool {
	out := make(map[string]bool, len(list))
	for _, t := range list {
		out[t.Name] = true
	}
	return out
}

// SetToolFilter installs the scenario filter. It is called once at startup;
// the function itself may read configuration per turn.
func (r *Runner) SetToolFilter(fn func([]aitools.Tool) []aitools.Tool) {
	r.toolFilter = fn
}

// SetSkillHints installs the prompt fragment for enabled scenarios.
func (r *Runner) SetSkillHints(fn func() string) { r.skillHints = fn }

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

// groupSize is the character budget a group consumes. It counts everything the
// request carries, not just the prose: a tool call's name and arguments are
// echoed back on every later request, and DeepSeek requires the assistant's
// reasoning_content to be resent with its tool calls. Counting only Content let
// a 100-byte budget keep 200KB of request body (L-1).
func groupSize(g []client.Message) int {
	n := 0
	for _, m := range g {
		n += len(m.Content) + len(m.ReasoningContent)
		for _, tc := range m.ToolCalls {
			n += len(tc.Function.Name) + len(tc.Function.Arguments)
		}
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
	extra := map[string]any{"decision": decision}
	if id, ok := nodehub.NodeIDFromContext(ctx); ok {
		extra["node_id"] = id
	}
	audit.Emit(ctx, audit.Event{
		Event: "ai.approval_decision", Module: "ai", SessionID: s.ID,
		Tool: tool, ApprovalID: approvalID, Actor: actorUser,
		Extra: extra,
	})
}
