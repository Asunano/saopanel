package ai

// Server-side draft transcript for one live turn.
//
// The browser's transcript is not the source of truth while a model is
// answering: a reload, a network blip or a dead tab must not erase the text the
// server already produced. The SSE adapter feeds every delta/tool event here,
// and the draft is upserted into ai_conversations with status=streaming. A
// finished turn overwrites it with done; a canceled stream leaves interrupted.

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"sync"
	"time"

	"saopanel/internal/ai/client"
	aihist "saopanel/internal/ai/history"
)

type turnDraft struct {
	m       *Module
	session string
	mu      sync.Mutex
	items   []aihist.Item
	nextID  int
	// assistant points at the bubble deltas append to; -1 after a tool card so
	// the next prose starts a new bubble, matching ChatThread's grouping.
	assistant int
	lastSave  time.Time
	status    string
	finished  bool
	// model, provider and accessMode are carried over from the stored
	// conversation so a draft flush never blanks columns the sidebar and the
	// next turn read; they are read once, lazily (F-07).
	model, provider, accessMode string
	seeded                      bool
}

func (m *Module) newTurnDraftFromItems(session string, items []aihist.Item) *turnDraft {
	d := &turnDraft{m: m, session: session, status: "streaming", assistant: -1}
	// A transcript saved before the epoch fix can hold two cards with one id.
	// Renumbering them here repairs the conversation instead of re-saving the
	// collision (the browser's next PUT would be refused as invalid).
	seen := make(map[string]bool, len(items))
	for _, item := range items {
		d.nextID++
		item.ID = d.nextID
		if item.Role == "tool" && item.CardID != "" {
			if seen[item.CardID] {
				renamed := uniqueCardID(item.CardID, seen)
				if d.m != nil {
					d.m.log().Warn("ai transcript duplicate card id repaired",
						"session", session, "card_id", item.CardID, "renamed", renamed)
				}
				item.CardID = renamed
			}
			seen[item.CardID] = true
		}
		d.items = append(d.items, item)
	}
	return d
}

func (m *Module) newTurnDraft(session string, history []client.Message, user string) *turnDraft {
	d := &turnDraft{m: m, session: session, status: "streaming", assistant: -1}
	for _, msg := range history {
		if (msg.Role != "user" && msg.Role != "assistant") || strings.TrimSpace(msg.Content) == "" {
			continue
		}
		d.nextID++
		d.items = append(d.items, aihist.Item{ID: d.nextID, Role: msg.Role, Text: msg.Content})
	}
	d.appendUser(user)
	return d
}

// appendUser adds the message that opened this turn. A trailing identical user
// bubble means the previous turn was interrupted after it was saved and the
// client resent it: the draft must show one bubble, not two.
func (d *turnDraft) appendUser(text string) {
	text = strings.TrimSpace(text)
	if text == "" {
		return
	}
	if n := len(d.items); n > 0 {
		last := d.items[n-1]
		if last.Role == "user" && strings.TrimSpace(last.Text) == text {
			return
		}
	}
	d.nextID++
	d.items = append(d.items, aihist.Item{ID: d.nextID, Role: "user", Text: text})
}

// draftFromStore seeds a draft from the saved transcript. The browser's copy is
// prose only and capped at 24 messages, so using it as the seed truncated every
// stored tool card on the first flush of a new turn (F-08). A missing store or
// an unknown session is not an error: the caller falls back.
func (m *Module) draftFromStore(session string) *turnDraft {
	if m.deps.History == nil || session == "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	conv, err := m.deps.History.Get(ctx, session)
	if err != nil || len(conv.Items) == 0 {
		return nil
	}
	d := m.newTurnDraftFromItems(session, conv.Items)
	d.model, d.provider, d.accessMode, d.seeded = conv.Model, conv.Provider, conv.AccessMode, true
	return d
}

func payloadFields(payload any) map[string]any {
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil
	}
	var fields map[string]any
	if json.Unmarshal(raw, &fields) != nil {
		return nil
	}
	return fields
}

func textField(fields map[string]any, key string) string {
	if fields == nil {
		return ""
	}
	value, _ := fields[key].(string)
	return value
}

func numberField(fields map[string]any, key string) int {
	if fields == nil {
		return 0
	}
	number, _ := fields[key].(float64)
	return int(number)
}

func boolField(fields map[string]any, key string) bool {
	if fields == nil {
		return false
	}
	value, _ := fields[key].(bool)
	return value
}

func (d *turnDraft) observe(event string, payload any) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.finished {
		return
	}
	fields := payloadFields(payload)
	switch event {
	case "delta":
		d.observeDelta(fields)
	case "reasoning":
		d.observeReasoning(fields)
	case "tool_call":
		d.observeToolCall(fields)
	case "tool_result":
		d.observeToolResult(fields)
	case "approval_required":
		d.observeApproval(fields)
	case "error":
		d.status = "error"
		d.flushLocked()
		d.finished = true
		return
	case "done":
		if d.status != "error" {
			d.status = "done"
		}
		d.flushLocked()
		d.finished = true
		return
	default:
		return
	}
	d.maybeFlush()
}

// observeDelta appends prose to the current assistant bubble, opening one when
// the last event was a tool card or the draft starts empty.
func (d *turnDraft) observeDelta(fields map[string]any) {
	text := textField(fields, "text")
	if text == "" {
		return
	}
	if d.assistant < 0 || d.assistant >= len(d.items) || d.items[d.assistant].Role != "assistant" {
		d.nextID++
		d.items = append(d.items, aihist.Item{ID: d.nextID, Role: "assistant", Text: ""})
		d.assistant = len(d.items) - 1
	}
	d.items[d.assistant].Text += text
}

func (d *turnDraft) observeToolCall(fields map[string]any) {
	cardID := textField(fields, "card_id")
	callID := textField(fields, "id")
	name := textField(fields, "name")
	if cardID != "" && d.hasCard(cardID) {
		// One id, two cards: a result would land on whichever card the matcher
		// saw first, which is exactly how a host.info card ended up showing an
		// appstore.catalog result. Renumber the newcomer and say so.
		unique := d.uniqueCardID(cardID)
		if d.m != nil {
			d.m.log().Warn("ai transcript duplicate card id", "session", d.session,
				"card_id", cardID, "renamed", unique, "call_id", callID, "tool", name)
		}
		cardID = unique
	}
	d.nextID++
	d.assistant = -1
	d.items = append(d.items, aihist.Item{
		ID:            d.nextID,
		Role:          "tool",
		CardID:        cardID,
		CallID:        callID,
		Name:          name,
		Args:          textField(fields, "args"),
		ArgsBytes:     numberField(fields, "args_bytes"),
		ArgsTruncated: boolField(fields, "args_truncated"),
		Risk:          textField(fields, "risk"),
		Status:        "running",
	})
}

func (d *turnDraft) hasCard(cardID string) bool {
	for i := range d.items {
		if d.items[i].Role == "tool" && d.items[i].CardID == cardID {
			return true
		}
	}
	return false
}

// uniqueCardID returns the first free "<id>_dupN" name, starting at 2.
func (d *turnDraft) uniqueCardID(base string) string {
	used := make(map[string]bool, len(d.items))
	for i := range d.items {
		used[d.items[i].CardID] = true
	}
	return uniqueCardID(base, used)
}

// uniqueCardID picks the first "<base>_dupN" name that used does not hold.
func uniqueCardID(base string, used map[string]bool) string {
	for n := 2; ; n++ {
		candidate := base + "_dup" + strconv.Itoa(n)
		if !used[candidate] {
			return candidate
		}
	}
}

// observeToolResult finds the card a result belongs to and records the terminal
// status. A card id is only unique inside one conversation, and an old
// transcript may still hold duplicates from before the epoch fix: the last card
// that is still running/proposed wins, so a finished card from an earlier turn
// can never absorb a new result (TR-1). The call id is the fallback for a card
// that was renumbered to break a duplicate.
func (d *turnDraft) observeToolResult(fields map[string]any) {
	cardID := textField(fields, "card_id")
	callID := textField(fields, "id")
	summary := textField(fields, "summary")
	ok := boolField(fields, "ok")
	idx := d.openCard(cardID, callID)
	if idx < 0 {
		if d.m != nil {
			d.m.log().Warn("ai transcript result has no card", "session", d.session,
				"card_id", cardID, "call_id", callID)
		}
		return
	}
	item := &d.items[idx]
	item.Text = summary
	item.Status = toolResultStatus(ok, summary)
}

// openCard is the backwards search described on observeToolResult.
func (d *turnDraft) openCard(cardID, callID string) int {
	if cardID != "" {
		for i := len(d.items) - 1; i >= 0; i-- {
			item := &d.items[i]
			if item.Role == "tool" && item.CardID == cardID && cardOpen(item.Status) {
				return i
			}
		}
	}
	if callID == "" {
		return -1
	}
	for i := len(d.items) - 1; i >= 0; i-- {
		item := &d.items[i]
		if item.Role == "tool" && item.CallID == callID && cardOpen(item.Status) {
			return i
		}
	}
	// Legacy frames carry no card id; the call id is then the only key, and the
	// newest match is still the best guess.
	for i := len(d.items) - 1; i >= 0; i-- {
		item := &d.items[i]
		if item.Role == "tool" && item.CallID == callID {
			return i
		}
	}
	return -1
}

func cardOpen(status string) bool {
	return status == "running" || status == "proposed"
}

func toolResultStatus(ok bool, summary string) string {
	switch {
	case ok:
		return "ok"
	case strings.Contains(strings.ToLower(summary), "denied"):
		return "denied"
	default:
		return "failed"
	}
}

func (d *turnDraft) maybeFlush() {
	if time.Since(d.lastSave) >= 500*time.Millisecond {
		d.flushLocked()
	}
}

// finish is called once the SSE handler returns. A canceled request (refresh,
// tab close, network drop) leaves an interrupted draft the UI can reopen.
func (d *turnDraft) finish(status string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.finished {
		return
	}
	if d.status == "streaming" || d.status == "" {
		d.status = status
	}
	if status == "interrupted" {
		d.settleUnfinishedLocked()
	}
	d.flushLocked()
	d.finished = true
}

func (d *turnDraft) flushLocked() {
	if d.m == nil || d.m.deps.History == nil || d.session == "" || len(d.items) == 0 {
		return
	}
	items := make([]aihist.Item, len(d.items))
	copy(items, d.items)
	title := deriveTitle(items)
	if title == "" {
		title = "新对话"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if !d.seeded {
		// Read the stored model/provider once and carry them through: the
		// history upsert replaces both columns with whatever this draft sends,
		// so an empty value here erases what the browser saved (F-07). A
		// transient read failure is retried on the next flush instead of
		// blanking the columns for good.
		if conv, err := d.m.deps.History.Get(ctx, d.session); err == nil {
			d.model, d.provider, d.seeded = conv.Model, conv.Provider, true
			if d.accessMode == "" {
				d.accessMode = conv.AccessMode
			}
		} else if errors.Is(err, aihist.ErrNotFound) {
			d.seeded = true
		}
	}
	conv := aihist.Conversation{
		Summary: aihist.Summary{
			ID:         d.session,
			Title:      title,
			Preview:    derivePreview(items),
			Status:     d.status,
			Model:      d.model,
			Provider:   d.provider,
			AccessMode: d.accessMode,
		},
		Items: items,
	}
	if err := d.m.deps.History.Save(ctx, conv); err != nil {
		d.m.log().Warn("ai draft save failed", "session", d.session, "err", err)
	}
	d.lastSave = time.Now()
}
