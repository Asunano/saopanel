package loop

// Context trimming: groups, not messages.

import (
	"testing"

	"saopanel/internal/ai/client"
)

func toolExchange(id string) []client.Message {
	return []client.Message{
		{Role: "assistant", ToolCalls: []client.MessageToolCall{{ID: id, Type: "function"}}},
		{Role: "tool", ToolCallID: id, Content: "result-" + id},
	}
}

// TestTrimKeepsGroupsWhole: dropping half an exchange leaves a tool result whose
// call is gone, which a strict provider rejects outright.
func TestTrimKeepsGroupsWhole(t *testing.T) {
	msgs := []client.Message{{Role: "user", Content: "first-question"}}
	msgs = append(msgs, toolExchange("c1")...)
	msgs = append(msgs, client.Message{Role: "user", Content: "second-question"})

	got := trimContext(msgs, 20)
	// 20 characters cannot hold everything; the single surviving message must be
	// the newest question, and no tool message may appear without its call.
	if len(got) != 1 || got[0].Content != "second-question" {
		t.Fatalf("trimmed = %+v", got)
	}
	for i, m := range got {
		if m.Role == "tool" && (i == 0 || got[i-1].Role != "assistant") {
			t.Fatalf("orphan tool message at %d: %+v", i, got)
		}
	}
}

// TestTrimKeepsSystemAndNewest: the system prompt and the newest group are never
// dropped, even when they alone exceed the budget.
func TestTrimKeepsSystemAndNewest(t *testing.T) {
	msgs := []client.Message{
		{Role: "system", Content: "SYSTEM-PROMPT"},
		{Role: "user", Content: "old"},
		{Role: "assistant", Content: "old answer"},
		{Role: "user", Content: "new"},
	}
	got := trimContext(msgs, 5)
	if len(got) != 2 || got[0].Role != "system" || got[1].Content != "new" {
		t.Fatalf("trimmed = %+v", got)
	}
}

// TestTrimLeavesSmallContextsAlone.
func TestTrimLeavesSmallContextsAlone(t *testing.T) {
	msgs := []client.Message{{Role: "user", Content: "hi"}}
	if got := trimContext(msgs, 1000); len(got) != 1 {
		t.Fatalf("trimmed = %+v", got)
	}
}
