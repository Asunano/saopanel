package ai

// Closing the cards an interrupted stream left open.
//
// The stored transcript is what a reload renders, so it must never claim work
// that nobody is doing: a canceled turn (refresh, tab close, network drop)
// leaves running cards behind, and a proposed card is only truthful while the
// approval behind it can still be decided. The finish path settles both here so
// transcript.go stays about recording events.

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	ailp "saopanel/internal/ai/loop"
)

// observeApproval marks the card a human has to decide as proposed. Without
// it the stored card stays "running" while the turn is suspended, so a reload
// shows a spinning card for a write nobody is executing.
func (d *turnDraft) observeApproval(fields map[string]any) {
	idx := d.cardIndex(textField(fields, "card_id"), textField(fields, "call_id"))
	if idx < 0 {
		return
	}
	if d.items[idx].Status == "running" {
		d.items[idx].Status = "proposed"
	}
}

// cardIndex finds the newest tool card matching a card id, then a call id. It
// ignores the status: an approval belongs to the card the call announced.
func (d *turnDraft) cardIndex(cardID, callID string) int {
	if cardID != "" {
		for i := len(d.items) - 1; i >= 0; i-- {
			if item := &d.items[i]; item.Role == "tool" && item.CardID == cardID {
				return i
			}
		}
	}
	if callID == "" {
		return -1
	}
	for i := len(d.items) - 1; i >= 0; i-- {
		if item := &d.items[i]; item.Role == "tool" && item.CallID == callID {
			return i
		}
	}
	return -1
}

// pendingSessionReader is the loop's read-only view of the approval one
// conversation is waiting on. It is an optional interface so a module built
// without an orchestrator (tests, a disabled layer) still works.
type pendingSessionReader interface {
	PendingForSession(ctx context.Context, sessionID string) (ailp.PendingInfo, bool)
}

// settleUnfinishedLocked closes the cards an interrupted stream left open,
// because the transcript is what a reload shows and a running card claims work
// nobody is doing. A proposed card whose approval is still live is kept: that
// decision is the whole reason the turn stopped. Everything else becomes a
// failed card with the reason in its text, and the prose already received is
// left alone.
func (d *turnDraft) settleUnfinishedLocked() {
	live := d.livePendingLocked()
	for i := range d.items {
		item := &d.items[i]
		if item.Role != "tool" {
			continue
		}
		switch item.Status {
		case "running":
			item.Status = "failed"
			if strings.TrimSpace(item.Text) == "" {
				item.Text = transcriptErrorText("interrupted",
					"会话已中断，未收到这次工具调用的结果")
			}
		case "proposed":
			if live != nil && (live.CardID == item.CardID || live.CallID == item.CallID) {
				continue
			}
			item.Status = "failed"
			if strings.TrimSpace(item.Text) == "" {
				item.Text = transcriptErrorText("approval_expired",
					"审批已失效或被其它请求处理，写操作没有执行")
			}
		}
	}
}

// livePendingLocked asks the loop whether this conversation still has an open
// approval. A missing orchestrator, an unknown session or an expired row means
// no card may stay proposed.
func (d *turnDraft) livePendingLocked() *ailp.PendingInfo {
	if d.m == nil || d.m.deps.Loop == nil || d.session == "" {
		return nil
	}
	reader, ok := d.m.deps.Loop.(pendingSessionReader)
	if !ok {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	pending, ok := reader.PendingForSession(ctx, d.session)
	if !ok {
		return nil
	}
	return &pending
}

// transcriptErrorText renders a card failure the same way the loop's tool
// results do, so the UI can fold and colour it without a special case.
func transcriptErrorText(code, msg string) string {
	body, err := json.Marshal(map[string]string{"error": code, "message": msg})
	if err != nil {
		return "error " + code + ": " + msg
	}
	return string(body)
}
