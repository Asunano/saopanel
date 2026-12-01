package loop

// Executing one tool call, and everything around it: validation, the approval
// hand-off, the result envelope and the truncation that keeps a chat turn from
// carrying a whole log file.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"saopanel/internal/ai/approvalargs"
	"saopanel/internal/ai/client"
	"saopanel/internal/core/approval"
	"saopanel/internal/core/audit"
	"saopanel/internal/core/invoke"
	"saopanel/internal/core/nodehub"
	"saopanel/internal/core/policy"
	"saopanel/pkg/tool"
)

// handleCall validates and either runs the call or asks a human first. The bool
// says the turn must suspend.
func (r *Runner) handleCall(ctx context.Context, s *Session, call client.ToolCall, emit Emitter) (bool, error) {
	// normalizeToolCalls runs before the assistant message is written. An empty
	// id here means history and result would diverge, so refuse instead of
	// minting a second id space.
	if strings.TrimSpace(call.ID) == "" {
		return false, coded("tool_call_id_missing", "tool call %q has no id", call.Name)
	}
	if call.Name == RequestMoreCallsTool {
		return r.handleMoreCalls(ctx, s, call, emit)
	}
	if err := r.beginCall(s); err != nil {
		return false, err
	}
	cardID := nextCardID(s)
	argsText := r.emitCall(ctx, s, call, cardID, emit)

	t, err := r.validate(call.Name, call.Args)
	if err != nil {
		// A refused tool is a tool result, not a dead turn: the model can read
		// the reason and try something else.
		r.appendToolResult(ctx, s, emit, call, cardID, false, err.Error())
		return false, nil
	}
	if !t.Risk.NeedsApproval() {
		env, _ := r.invoker.Invoke(ctx, invoke.Request{Tool: call.Name, Args: call.Args, Actor: actorAI})
		r.appendToolResult(ctx, s, emit, call, cardID, env.OK, renderEnvelope(env))
		return false, nil
	}
	if approvalargs.TooLarge(argsText) {
		r.appendToolResult(ctx, s, emit, call, cardID, false,
			fmt.Sprintf("error approval_args_too_large: 参数超过 %d 字节，请拆成多次调用", approvalargs.Limit))
		return false, nil
	}
	return r.askApproval(ctx, s, call, cardID, argsText, t.Risk.String(), emit)
}

func (r *Runner) beginCall(s *Session) error {
	s.CallsThisTurn++
	s.CallsTotal++
	// Budgets are checked before anything is announced or run: a refused call
	// is not a tool_call event, it is an error.
	if s.CallsThisTurn > r.limits.PerTurn+s.ExtraTurnCalls {
		return coded(CodeTurnLimit, "at most %d tool calls per turn", r.limits.PerTurn+s.ExtraTurnCalls)
	}
	if s.CallsTotal > r.limits.PerSession {
		return coded(CodeSessionLimit, "at most %d tool calls per session", r.limits.PerSession)
	}
	return nil
}

func (r *Runner) emitCall(ctx context.Context, s *Session, call client.ToolCall,
	cardID string, emit Emitter) string {
	argsText := approvalargs.Text(call.Args)
	previewText := preview(call.Args, 400)
	emit(EventToolCall, toolCallPayload{
		ID: call.ID, CardID: cardID, Name: call.Name, Args: previewText,
		ArgsBytes: len(argsText), ArgsTruncated: len(previewText) != len(argsText),
		Risk: r.riskOf(call.Name), Node: nodeOf(ctx),
	})
	extra := map[string]any{
		"turn_calls": s.CallsThisTurn, "session_calls": s.CallsTotal,
	}
	if node := nodeOf(ctx); node != "" {
		extra["node_id"] = node
	}
	audit.Emit(ctx, audit.Event{Event: "ai.tool_call", Module: "ai", SessionID: s.ID,
		Tool: call.Name, Extra: extra})
	return argsText
}

func (r *Runner) askApproval(ctx context.Context, s *Session, call client.ToolCall,
	cardID, argsText, risk string, emit Emitter) (bool, error) {
	a, err := r.approvals.Create(ctx, approval.Request{
		Tool: call.Name, ArgsHash: approval.HashArgs(call.Name, call.Args),
		Risk: risk, Actor: actorAI, Reason: "AI 请求写操作",
	})
	if err != nil {
		return false, coded("approval_create_failed", "%v", err)
	}
	s.Pending = &Pending{ApprovalID: a.ID, Nonce: a.Nonce, CallID: call.ID,
		CardID: cardID, Tool: call.Name, Args: call.Args, Node: nodeOf(ctx)}
	s.ApprovalIDs = append(s.ApprovalIDs, a.ID)
	extra := map[string]any{}
	if node := nodeOf(ctx); node != "" {
		extra["node_id"] = node
	}
	audit.Emit(ctx, audit.Event{
		Event: "ai.approval_requested", Module: "ai", SessionID: s.ID,
		Tool: call.Name, ApprovalID: a.ID, Extra: extra,
	})
	emit(EventApproval, approvalPayload{
		ApprovalID: a.ID, CallID: call.ID, CardID: cardID, Tool: call.Name,
		Args: argsText, ArgsBytes: len(argsText), Roots: r.rootsFor(call.Name),
		Node: nodeOf(ctx),
	})
	return true, nil
}

// nodeOf reports the explicit node selector carried by the turn, if any.
func nodeOf(ctx context.Context) string {
	id, _ := nodehub.NodeIDFromContext(ctx)
	return id
}

// validate is the loop's own copy of the three guards, so a bad call becomes a
// readable tool result instead of a 500 from invoke.
func (r *Runner) validate(name string, args json.RawMessage) (tool.Tool, error) {
	owner, t, ok := r.reg.FindTool(name)
	if !ok {
		return tool.Tool{}, coded(CodeToolNotAllowed, "the assistant may not call %q", name)
	}
	if r.reg.IsDisabled(owner) {
		return tool.Tool{}, coded(CodeModuleDisabled, "module %q is disabled", owner)
	}
	if len(t.PathParams) == 0 {
		return t, nil
	}
	roots := r.expandRoots(owner)
	if len(roots) == 0 {
		return tool.Tool{}, coded("tool_roots_undeclared",
			"module %q declares no roots, so %q cannot be checked", owner, name)
	}
	for _, key := range t.PathParams {
		p := pathArg(args, key)
		if p == "" {
			continue
		}
		if !withinAny(p, roots) {
			return tool.Tool{}, coded(CodeOutsideRoots, "%s is outside %s's declared roots", p, owner)
		}
	}
	return t, nil
}

// riskOf reports a tool's risk class for the card. An unknown tool is "read":
// it will be refused anyway, and a red badge on a call that never runs would
// teach the operator to ignore red badges.
func (r *Runner) riskOf(name string) string {
	_, t, ok := r.reg.FindTool(name)
	if !ok {
		return "read"
	}
	return t.Risk.String()
}

// rootsFor reports where a tool may act, for the approval card. Best effort:
// the modal says "影响范围" and an empty list means the module declared none.
func (r *Runner) rootsFor(name string) []string {
	owner, _, ok := r.reg.FindTool(name)
	if !ok {
		return nil
	}
	return r.expandRoots(owner)
}

// expandRoots resolves a module's declared roots through policy. A failure is a
// wiring problem, not a model problem, and is reported as such.
func (r *Runner) expandRoots(owner string) []string {
	if r.pol == nil {
		return nil
	}
	roots, err := r.pol.ExpandRoots(r.reg.Resources(owner).Roots)
	if err != nil {
		r.log.Warn("ai tool roots unresolved", "module", owner, "err", err)
		return nil
	}
	return roots
}

func nextCardID(s *Session) string {
	s.CardSeq++
	return fmt.Sprintf("card_%d", s.CardSeq)
}

// appendToolResult wraps the output, truncates it and feeds it back as a tool
// message. The wrapper is what the system prompt tells the model to treat as
// data.
func (r *Runner) appendToolResult(ctx context.Context, s *Session, emit Emitter,
	call client.ToolCall, cardID string, ok bool, text string) {
	body, truncated := truncate(text, r.limits.ToolResultBytes)
	s.Messages = append(s.Messages, client.Message{
		Role: "tool", ToolCallID: call.ID,
		Content: "<tool_output>\n" + body + "\n</tool_output>",
	})
	emit(EventToolResult, toolResultPayload{
		ID: call.ID, CardID: cardID, Name: call.Name, OK: ok,
		// The card needs the same body the model saw so it can parse and fold the
		// result. first-line(200) cut long JSON into an unparsable fragment,
		// which is exactly the raw dump users saw in chat.
		Summary: body, Truncated: truncated,
	})
	audit.Emit(ctx, audit.Event{Event: "ai.tool_result", Module: "ai", SessionID: s.ID,
		Tool: call.Name, Extra: map[string]any{"ok": ok, "bytes": len(body), "truncated": truncated}})
}

// renderEnvelope turns an invoke envelope into the text the model reads.
func renderEnvelope(env invoke.Envelope) string {
	if !env.OK {
		if env.Error != nil {
			return "error " + env.Error.Code + ": " + env.Error.Msg
		}
		return "error: the tool failed without a code"
	}
	b, err := json.Marshal(env.Data)
	if err != nil {
		return "error: the tool returned unprintable data"
	}
	return string(b)
}

// classifyError maps a loop or client error to the wire code.
func classifyError(err error) (string, string, time.Duration) {
	var ce *client.Error
	if errors.As(err, &ce) {
		return ce.Code, ce.Msg, ce.RetryAfter
	}
	var le *CodedError
	if errors.As(err, &le) {
		return le.Code, le.Msg, 0
	}
	if errors.Is(err, context.Canceled) {
		return "turn_cancelled", "the turn was cancelled", 0
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return CodeTurnTimeout, "the turn timed out", 0
	}
	return "internal", err.Error(), 0
}

// withinAny reports whether p lives under one of roots.
func withinAny(p string, roots []string) bool {
	for _, root := range roots {
		if policy.WithinRoot(p, root) {
			return true
		}
	}
	return false
}

// pathArg reads one declared path argument.
func pathArg(args json.RawMessage, key string) string {
	if len(args) == 0 {
		return ""
	}
	var m map[string]any
	if err := json.Unmarshal(args, &m); err != nil {
		return ""
	}
	s, _ := m[key].(string)
	return s
}

// preview shortens an argument blob for the UI and the log.
func preview(raw json.RawMessage, max int) string {
	s := strings.TrimSpace(string(raw))
	if s == "" {
		return "{}"
	}
	if len(s) <= max {
		return s
	}
	return s[:max] + "…"
}

// truncate keeps the head and the tail of a result: a log answer is usually at
// one end, and a middle cut keeps both.
func truncate(s string, max int) (string, bool) {
	if max <= 0 || len(s) <= max {
		return s, false
	}
	half := max / 2
	return s[:half] + "\n… 已截断 " + itoa(len(s)-max) + " 字节 …\n" + s[len(s)-half:], true
}

func firstLine(s string, max int) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	if len(s) > max {
		return s[:max] + "…"
	}
	return s
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}
