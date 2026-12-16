package ai

// The model's thinking in the server-side draft.
//
// DeepSeek requires the assistant's reasoning_content back on the next request
// when that message also carries tool calls, so the thinking has to survive in
// the transcript: a rebuilt session that lost it is refused by the provider
// (F-02). The browser renders the same block, but its payload has no field for
// it, so the server keeps it in the assistant bubble it belongs to.
//
// This file is separate from transcript.go so both stay inside the structural
// budget without changing the draft's public shape.

import (
	aihist "saopanel/internal/ai/history"
)

// observeReasoning accumulates the thinking deltas into the current assistant
// bubble. The bubble may not exist yet: the same rule as the prose deltas
// apply, so a thinking block after a tool card opens a new bubble instead of
// appending to the card's neighbour.
func (d *turnDraft) observeReasoning(fields map[string]any) {
	text := textField(fields, "text")
	if text == "" {
		return
	}
	if d.assistant < 0 || d.assistant >= len(d.items) || d.items[d.assistant].Role != "assistant" {
		d.nextID++
		d.items = append(d.items, aihist.Item{ID: d.nextID, Role: "assistant", Text: ""})
		d.assistant = len(d.items) - 1
	}
	d.items[d.assistant].Reasoning += text
}
