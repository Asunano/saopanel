package callids

// Normalize assigns a unique id to every tool call before the assistant message
// is written. Ids already used by the session are never reused, and the model's
// order is preserved. Pure, so the rule is testable without a database.

import (
	"fmt"
	"strings"

	"saopanel/internal/ai/client"
)

// Normalize returns a copy of calls with non-empty, session-unique ids. used is
// updated in place with the ids this batch takes.
func Normalize(calls []client.ToolCall, used map[string]bool) []client.ToolCall {
	out := make([]client.ToolCall, len(calls))
	copy(out, calls)
	for i := range out {
		id := strings.TrimSpace(out[i].ID)
		if id == "" || used[id] {
			id = unique(used)
		}
		out[i].ID = id
		used[id] = true
	}
	return out
}

func unique(used map[string]bool) string {
	for n := 1; ; n++ {
		id := fmt.Sprintf("call_%d", n)
		if !used[id] {
			return id
		}
	}
}
