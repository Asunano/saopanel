package ai

// Rebuilding the provider-facing conversation from the saved transcript.

import (
	"encoding/json"
	"strings"

	"saopanel/internal/ai/client"
	aihist "saopanel/internal/ai/history"
)

// historyMessages turns saved transcript items into the message sequence a
// provider accepts: prose becomes user/assistant messages, and each run of
// finished tool cards becomes one assistant tool_calls message followed by its
// tool results. An unfinished card is skipped: a tool_call without a result is
// a request strict providers reject, and the live session (if any) still has
// the real state.
//
// The thinking is restored with it: DeepSeek requires the assistant's
// reasoning_content back when that message carries tool calls, so the bubble
// that held the thinking is rebuilt as the reasoning of the message it belongs
// to (F-02).
func historyMessages(items []aihist.Item, maxMessages, maxChars int) []client.Message {
	groups := historyGroups(items)
	// Keep the newest groups that fit: the start of a long conversation matters
	// less than the tool results that answer the current question.
	out := make([]client.Message, 0, maxMessages)
	total := 0
	for i := len(groups) - 1; i >= 0; i-- {
		size := messageGroupSize(groups[i])
		if len(out) > 0 && (len(out)+len(groups[i]) > maxMessages || total+size > maxChars) {
			break
		}
		merged := make([]client.Message, 0, len(groups[i])+len(out))
		merged = append(merged, groups[i]...)
		out = append(merged, out...)
		total += size
	}
	return out
}

// historyBuilder assembles the message groups of one rebuilt conversation.
// A group is one message the provider sees: a bubble, or an assistant message
// with its tool calls followed by their results.
type historyBuilder struct {
	groups  [][]client.Message
	calls   []client.MessageToolCall
	results []client.Message
	// pendingReasoning is the thinking that belongs to the next assistant
	// message: the one carrying the tool calls, or the prose that follows it.
	pendingReasoning string
	// cardReasoning is the thinking a tool card carries itself: the only
	// place a browser's payload can keep it (F-02).
	cardReasoning string
}

// flush closes the run of tool cards into one assistant message and its
// results. The thinking collected so far belongs to that message.
func (b *historyBuilder) flush() {
	if len(b.calls) == 0 {
		return
	}
	reasoning := b.pendingReasoning
	if reasoning == "" {
		reasoning = b.cardReasoning
	}
	group := make([]client.Message, 0, 1+len(b.results))
	group = append(group, client.Message{Role: "assistant", ToolCalls: b.calls,
		ReasoningContent: reasoning})
	b.pendingReasoning = ""
	b.cardReasoning = ""
	group = append(group, b.results...)
	b.groups = append(b.groups, group)
	b.calls, b.results = nil, nil
}

// prose adds one user or assistant bubble. An assistant bubble that carries
// only thinking is not a message of its own: it is the thinking of the tool
// call that follows it.
func (b *historyBuilder) prose(role, text, reasoning string) {
	if role == "assistant" {
		if reasoning != "" {
			b.pendingReasoning = reasoning
		}
		if text == "" {
			return
		}
	}
	msg := client.Message{Role: role, Content: text}
	if role == "assistant" && b.pendingReasoning != "" {
		msg.ReasoningContent = b.pendingReasoning
		b.pendingReasoning = ""
	}
	b.groups = append(b.groups, []client.Message{msg})
}

// addTool adds one finished tool card to the pending run. An unfinished card
// is skipped: a tool_call without a result is a request strict providers
// reject.
func (b *historyBuilder) addTool(item aihist.Item) {
	if item.Status == "running" || item.Status == "proposed" {
		return
	}
	text := strings.TrimSpace(item.Text)
	if text == "" || item.CallID == "" || item.Name == "" {
		return
	}
	call := client.MessageToolCall{ID: item.CallID, Type: "function"}
	call.Function.Name = providerSafeName(item.Name)
	call.Function.Arguments = historyArgs(item)
	b.calls = append(b.calls, call)
	if b.cardReasoning == "" {
		b.cardReasoning = strings.TrimSpace(item.Reasoning)
	}
	b.results = append(b.results, client.Message{
		Role: "tool", ToolCallID: item.CallID,
		Content: "<tool_output>\n" + truncateHistoryText(text) + "\n</tool_output>",
	})
}

// historyGroups turns the transcript into the groups of the rebuilt
// conversation.
func historyGroups(items []aihist.Item) [][]client.Message {
	b := &historyBuilder{groups: make([][]client.Message, 0, len(items))}
	for _, item := range items {
		switch item.Role {
		case "user", "assistant":
			// The group boundary comes first: the tool cards before this bubble
			// are one message, and the thinking that followed them belongs to
			// this bubble, not to that message.
			b.flush()
			b.prose(item.Role, strings.TrimSpace(item.Text), strings.TrimSpace(item.Reasoning))
		case "reasoning":
			// The browser's own thinking block: the same text the server's
			// draft keeps in the assistant bubble. The pending tool group is
			// closed first, so this thinking is not mistaken for its own.
			b.flush()
			if text := strings.TrimSpace(item.Text); text != "" {
				b.pendingReasoning = text
			}
		case "tool":
			b.addTool(item)
		}
	}
	b.flush()
	return b.groups
}

func messageGroupSize(group []client.Message) int {
	n := 0
	for _, m := range group {
		n += len(m.Content) + len(m.ReasoningContent)
		for _, tc := range m.ToolCalls {
			n += len(tc.Function.Name) + len(tc.Function.Arguments)
		}
	}
	return n
}

// providerSafeName spells a panel tool name the way the catalogue does, so the
// echoed assistant message names a tool the provider knows about.
func providerSafeName(name string) string {
	var b strings.Builder
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_', r == '-':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	if b.Len() > 64 {
		return b.String()[:64]
	}
	return b.String()
}

// historyArgs echoes arguments the provider can accept. A truncated preview is
// not valid JSON, so it becomes an empty object instead of a broken echo.
func historyArgs(item aihist.Item) string {
	args := strings.TrimSpace(item.Args)
	if item.ArgsTruncated || args == "" || !json.Valid([]byte(args)) {
		return "{}"
	}
	return args
}

func truncateHistoryText(text string) string {
	if len(text) <= historyToolOutputMax {
		return text
	}
	return text[:historyToolOutputMax] + "\n… 已截断 …"
}
