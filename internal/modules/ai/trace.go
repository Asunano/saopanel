package ai

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"sort"
	"strings"
	"time"

	"saopanel/internal/ai/observability"
	"saopanel/internal/core/rt"
)

type callTrace struct {
	name  string
	risk  string
	start time.Time
	ok    bool
	ended time.Time
}

type turnTrace struct {
	id        string
	conv      string
	started   time.Time
	firstByte time.Time
	calls     map[string]*callTrace
	done      map[string]any
	errCode   string
}

func newTurnTrace(conv string) *turnTrace {
	return &turnTrace{
		id: "turn_" + randomHex(8), conv: conv, started: time.Now(),
		calls: map[string]*callTrace{},
	}
}

func (t *turnTrace) observe(event string, payload any) {
	var m map[string]any
	raw, err := json.Marshal(payload)
	if err == nil {
		_ = json.Unmarshal(raw, &m)
	}
	switch event {
	case "delta", "reasoning":
		if t.firstByte.IsZero() && payloadText(m) != "" {
			t.firstByte = time.Now()
		}
	case "tool_call":
		id, name := textKey(m, "id"), textKey(m, "name")
		if id != "" {
			t.calls[id] = &callTrace{name: name, risk: textKey(m, "risk"), start: time.Now()}
		}
	case "approval_required":
		id := textKey(m, "call_id")
		if id != "" && t.calls[id] == nil {
			t.calls[id] = &callTrace{name: textKey(m, "tool"), risk: "write", start: time.Now()}
		}
	case "tool_result":
		id := textKey(m, "id")
		c := t.calls[id]
		if c == nil {
			c = &callTrace{name: textKey(m, "name"), start: time.Now()}
			t.calls[id] = c
		}
		c.ok, _ = m["ok"].(bool)
		c.ended = time.Now()
	case "error":
		t.errCode = textKey(m, "code")
	case "done":
		t.done = m
	}
}

func (t *turnTrace) finish() (observability.Turn, []observability.ToolCall) {
	now := time.Now()
	turn := observability.Turn{
		ID: t.id, ConvID: t.conv, StartedAt: t.started.UnixMilli(),
		EndedAt: now.UnixMilli(), DurationMS: now.Sub(t.started).Milliseconds(),
	}
	if !t.firstByte.IsZero() {
		turn.TTFBMS = t.firstByte.Sub(t.started).Milliseconds()
	}
	if t.done != nil {
		turn.Model = textKey(t.done, "model")
		turn.ProviderID = textKey(t.done, "provider_id")
		turn.Decision = textKey(t.done, "decision")
		if usage, ok := t.done["usage"].(map[string]any); ok {
			turn.InputTokens = number(usage["prompt_tokens"])
			turn.OutputTokens = number(usage["completion_tokens"])
			turn.TotalTokens = number(usage["total_tokens"])
		}
	}
	calls := make([]observability.ToolCall, 0, len(t.calls))
	for id, c := range t.calls {
		ended := c.ended
		if ended.IsZero() {
			ended = now
		}
		calls = append(calls, observability.ToolCall{
			TurnID: t.id, ConvID: t.conv, Tool: c.name, Module: moduleOfTool(c.name),
			Risk: c.risk, OK: c.ok, DurationMS: ended.Sub(c.start).Milliseconds(),
			CreatedAt: c.start.UnixMilli(),
		})
		_ = id
	}
	sort.Slice(calls, func(i, j int) bool { return calls[i].CreatedAt < calls[j].CreatedAt })
	turn.ToolCalls = len(calls)
	turn.Status = traceStatus(t)
	if turn.Model != "" || turn.InputTokens+turn.OutputTokens > 0 {
		turn.CostMicros, turn.Priced = observability.EstimateCost(
			turn.Model, turn.InputTokens, turn.OutputTokens)
	}
	return turn, calls
}

func traceStatus(t *turnTrace) string {
	finish := textKey(t.done, "finish_reason")
	if t.errCode != "" {
		if strings.Contains(t.errCode, "timeout") {
			return "timeout"
		}
		return "error"
	}
	if finish == "approval_required" {
		return "pending"
	}
	if finish == "error" {
		return "error"
	}
	return "ok"
}

func payloadText(m map[string]any) string {
	return textKey(m, "text")
}

func textKey(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	v, _ := m[key].(string)
	return v
}

func number(v any) int {
	switch n := v.(type) {
	case float64:
		return int(n)
	case int:
		return n
	case json.Number:
		i, _ := n.Int64()
		return int(i)
	default:
		return 0
	}
}

func moduleOfTool(name string) string {
	if i := strings.IndexByte(name, '.'); i > 0 {
		return name[:i]
	}
	return ""
}

func randomHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "fallback"
	}
	return hex.EncodeToString(b)
}

func (m *Module) recordTrace(t *turnTrace) {
	if m.stats == nil || t == nil {
		return
	}
	turn, calls := t.finish()
	rt.GoTimeout("ai.stats.record", 5*time.Second, func(ctx context.Context) {
		if err := m.stats.Record(ctx, turn, calls); err != nil {
			m.log().Warn("ai stats write failed", "turn", turn.ID, "err", err)
		}
	})
}
