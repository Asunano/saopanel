package ai

// The thinking a browser's save cannot express.
//
// The browser renders the thinking block, but its payload has no field for the
// text: a save drops the thinking the server's own draft recorded. The stored
// transcript is the server's fact, so the thinking is copied back onto the
// tool card it belongs to, and a rebuilt conversation can hand it to the
// provider (F-02).

import (
	"strings"

	aihist "saopanel/internal/ai/history"
)

// storedThinking maps a tool card to the thinking that came before it.
//
// The server's draft writes the thinking on the assistant bubble that precedes
// the card; a browser's save may also have left it on the card itself, since
// that is the only place its payload can carry it.
func storedThinking(items []aihist.Item) map[string]string {
	out := map[string]string{}
	pending := ""
	for _, item := range items {
		switch item.Role {
		case "assistant":
			if reasoning := strings.TrimSpace(item.Reasoning); reasoning != "" {
				pending = reasoning
			}
		case "tool":
			id := strings.TrimSpace(item.CardID)
			if id == "" {
				continue
			}
			if reasoning := strings.TrimSpace(item.Reasoning); reasoning != "" {
				out[id] = reasoning
			}
			if pending != "" {
				out[id] = pending
				pending = ""
			}
		}
	}
	return out
}

// restoreThinking puts the stored thinking back on the browser's transcript.
//
// The copy lands on the tool card the thinking belongs to, so the rebuilt
// assistant message carries it with its tool calls. A transcript that already
// carries the text (the browser's own thinking block) is left alone.
func restoreThinking(stored, incoming []aihist.Item) []aihist.Item {
	thinking := storedThinking(stored)
	if len(thinking) == 0 {
		return incoming
	}
	for i := range incoming {
		if incoming[i].Role != "tool" {
			continue
		}
		id := strings.TrimSpace(incoming[i].CardID)
		text, ok := thinking[id]
		if !ok || text == "" || strings.TrimSpace(incoming[i].Reasoning) != "" {
			continue
		}
		if !carriesThinking(incoming, text) {
			incoming[i].Reasoning = text
		}
	}
	return incoming
}

// carriesThinking reports whether the transcript already holds the text, as
// the browser's own thinking block does.
func carriesThinking(items []aihist.Item, text string) bool {
	for _, item := range items {
		if strings.TrimSpace(item.Reasoning) == text || strings.TrimSpace(item.Text) == text {
			return true
		}
	}
	return false
}
