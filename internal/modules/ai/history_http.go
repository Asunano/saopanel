package ai

// HTTP face of the durable transcript store. Execution state stays in the
// loop; these handlers only list, reopen and remove the bubbles the browser
// showed. A missing store is a 503, never a panic: history is an enhancement,
// not a precondition for chatting.

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"saopanel/internal/ai/approvalargs"
	aihist "saopanel/internal/ai/history"
	ailp "saopanel/internal/ai/loop"
)

const (
	maxHistoryItems = 200
	maxHistoryBytes = 768 << 10
	maxTitleRunes   = 48
	maxPreviewRunes = 96
)

func (m *Module) handleConversationsList(w http.ResponseWriter, r *http.Request) {
	if !m.historyReady(w) {
		return
	}
	limit := 30
	if raw := r.URL.Query().Get("limit"); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil {
			limit = n
		}
	}
	list, err := m.deps.History.List(r.Context(), limit)
	if err != nil {
		m.log().Warn("ai history list failed", "err", err)
		writeJSONError(w, http.StatusInternalServerError, "history_list_failed", "读取历史对话失败")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"conversations": list})
}

// conversationDetail is the stored transcript plus the execution state a
// reload needs. The embedded Conversation keeps the response shape and adds
// one field; execution state lives in the loop, never in the history table.
type conversationDetail struct {
	aihist.Conversation
	// PendingApproval is present only while the conversation is waiting on a
	// human decision that can still be made. It carries no nonce.
	PendingApproval *pendingApprovalView `json:"pending_approval,omitempty"`
}

// pendingApprovalView is the approval a reopened conversation can act on.
type pendingApprovalView struct {
	ApprovalID string `json:"approval_id"`
	Tool       string `json:"tool"`
	Args       string `json:"args"`
	CardID     string `json:"card_id,omitempty"`
	CallID     string `json:"call_id,omitempty"`
	ExpiresAt  int64  `json:"expires_at"`
}

// pendingApproval asks the loop (through its read-only interface) whether the
// session still waits for a human. A decided or expired row is omitted: the
// history page must not re-enable an approval button that cannot work.
func (m *Module) pendingApproval(ctx context.Context, session string) *pendingApprovalView {
	reader, ok := m.deps.Loop.(interface {
		PendingForSession(ctx context.Context, sessionID string) (ailp.PendingInfo, bool)
	})
	if !ok || session == "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	p, ok := reader.PendingForSession(ctx, session)
	if !ok {
		return nil
	}
	return &pendingApprovalView{
		ApprovalID: p.ApprovalID, Tool: p.Tool, Args: approvalargs.Text(p.Args),
		CardID: p.CardID, CallID: p.CallID, ExpiresAt: p.ExpiresAt,
	}
}

func (m *Module) handleConversationGet(w http.ResponseWriter, r *http.Request) {
	if !m.historyReady(w) {
		return
	}
	conv, err := m.deps.History.Get(r.Context(), r.PathValue("id"))
	if errors.Is(err, aihist.ErrNotFound) {
		writeJSONError(w, http.StatusNotFound, "history_not_found", "历史对话不存在")
		return
	}
	if err != nil {
		m.log().Warn("ai history get failed", "err", err)
		writeJSONError(w, http.StatusInternalServerError, "history_get_failed", "读取历史对话失败")
		return
	}
	detail := conversationDetail{Conversation: conv}
	detail.PendingApproval = m.pendingApproval(r.Context(), conv.ID)
	writeJSON(w, http.StatusOK, map[string]any{"conversation": detail})
}

// conversationSaveRequest is the browser's transcript. Title and preview are
// optional: the server derives them from the first/last useful bubble when
// they are blank, so an older client can still save.
type conversationSaveRequest struct {
	Title    string `json:"title"`
	Preview  string `json:"preview"`
	Model    string `json:"model"`
	Provider string `json:"provider"`
	// AccessMode is the conversation's mode (read|workspace|full). Empty keeps
	// the stored column, like model/provider.
	AccessMode string        `json:"access_mode,omitempty"`
	Items      []aihist.Item `json:"items"`
	// BaseUpdatedAt is the updated_at the browser read before editing. When it
	// is present the save is conditional: a row another tab already replaced
	// answers 409 instead of being overwritten. Omitting it keeps the old
	// unconditional save, so older clients still work.
	BaseUpdatedAt *int64 `json:"base_updated_at,omitempty"`
}

// mergeStoredTranscript carries the server's stored thinking and old access
// mode into the browser save. A missing row keeps the workspace default.
func (m *Module) mergeStoredTranscript(ctx context.Context, id string, items []aihist.Item) ([]aihist.Item, string) {
	stored, err := m.storedConversation(ctx, id)
	oldMode := "workspace"
	if err == nil && strings.TrimSpace(stored.AccessMode) != "" {
		oldMode = strings.ToLower(strings.TrimSpace(stored.AccessMode))
	}
	return restoreThinking(stored.Items, items), oldMode
}

func (m *Module) handleConversationSave(w http.ResponseWriter, r *http.Request) {
	if !m.historyReady(w) {
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeJSONError(w, http.StatusUnprocessableEntity, "args_invalid", "conversation id is required")
		return
	}
	var body conversationSaveRequest
	if !decode(w, r, &body) {
		return
	}
	newMode, ok := saveAccessMode(w, body.AccessMode)
	if !ok {
		return
	}
	items, err := normalizeHistoryItems(body.Items)
	if err != nil {
		// A transcript that cannot be paired later must not reach the database:
		// a duplicated card id is what let one card absorb another call's
		// result, so the browser is told to fix its list instead (TR-1).
		writeJSONError(w, http.StatusUnprocessableEntity, "transcript_invalid", err.Error())
		return
	}
	// The browser's payload has no field for the thinking, so the stored
	// transcript is the server's fact: the thinking the server's own draft
	// recorded is copied back onto the card it belongs to, or a rebuilt
	// conversation would hand the provider a tool call without its
	// reasoning_content (F-02).
	items, oldMode := m.mergeStoredTranscript(r.Context(), id, items)
	raw, err := json.Marshal(items)
	if err != nil {
		writeJSONError(w, http.StatusUnprocessableEntity, "args_invalid", "transcript is not serializable")
		return
	}
	if len(raw) > maxHistoryBytes {
		writeJSONError(w, http.StatusRequestEntityTooLarge, "history_too_large",
			"这段对话太长，保留最近的内容后再保存")
		return
	}
	conv := aihist.Conversation{
		Summary: conversationSummary(id, body, items),
		Items:   items,
	}
	if !m.persistConversation(w, r, conv, body.BaseUpdatedAt) {
		return
	}
	m.noteModeChange(r, id, oldMode, newMode)
	// Return the stored row so the client can adopt the server-derived title
	// and timestamps without another list round-trip.
	finalConv, err := m.deps.History.Get(r.Context(), id)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"conversation": conv})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"conversation": finalConv})
}

// persistConversation writes the row, optionally guarded by the base version
// the browser read. It owns the two failure responses (409 for a stale base,
// 500 for a broken write) and reports whether the caller may continue.
func (m *Module) persistConversation(w http.ResponseWriter, r *http.Request,
	conv aihist.Conversation, base *int64) bool {
	var err error
	if base != nil {
		err = m.deps.History.SaveIfUnchanged(r.Context(), conv, *base)
	} else {
		err = m.deps.History.Save(r.Context(), conv)
	}
	if errors.Is(err, aihist.ErrConflict) {
		// Answer with the version that won so the browser can rebase its edit
		// without another round-trip.
		current, readErr := m.deps.History.UpdatedAt(r.Context(), conv.ID)
		if readErr != nil {
			current = 0
		}
		writeJSON(w, http.StatusConflict, map[string]any{
			"error": map[string]string{
				"code": "conversation_conflict",
				"msg":  "这段对话已被另一个页面保存，请刷新后再改",
			},
			"updated_at": current,
		})
		return false
	}
	if err != nil {
		m.log().Warn("ai history save failed", "id", conv.ID, "err", err)
		writeJSONError(w, http.StatusInternalServerError, "history_save_failed", "保存历史对话失败")
		return false
	}
	return true
}

// storedConversation reads the row the server has for one conversation. A
// missing conversation is reported so the caller can fall back to the request
// payload, while still knowing the old mode was the default.
func (m *Module) storedConversation(ctx context.Context, id string) (aihist.Conversation, error) {
	if m.deps.History == nil || id == "" {
		return aihist.Conversation{}, aihist.ErrNotFound
	}
	return m.deps.History.Get(ctx, id)
}

// conversationSummary fills the stored row's summary: the browser may leave the
// title and the preview blank, and the server derives them from the first/last
// useful bubble so an older client can still save.
func conversationSummary(id string, body conversationSaveRequest, items []aihist.Item) aihist.Summary {
	title := truncateRunes(strings.TrimSpace(body.Title), maxTitleRunes)
	if title == "" {
		title = deriveTitle(items)
	}
	preview := truncateRunes(strings.TrimSpace(body.Preview), maxPreviewRunes)
	if preview == "" {
		preview = derivePreview(items)
	}
	return aihist.Summary{
		ID:         id,
		Title:      title,
		Preview:    preview,
		Model:      strings.TrimSpace(body.Model),
		Provider:   strings.TrimSpace(body.Provider),
		AccessMode: strings.ToLower(strings.TrimSpace(body.AccessMode)),
	}
}

func (m *Module) handleConversationDelete(w http.ResponseWriter, r *http.Request) {
	if !m.historyReady(w) {
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	// P9-6: a conversation owns its attachments. Delete them with the transcript;
	// a node that cannot be reached is audited and retried by the TTL sweep, but
	// it must not keep the conversation alive.
	if removed := m.deleteSessionAttachments(r.Context(), id); removed > 0 {
		m.log().Info("ai conversation attachments removed", "session", id, "count", removed)
	}
	if err := m.deps.History.Delete(r.Context(), id); err != nil {
		m.log().Warn("ai history delete failed", "id", r.PathValue("id"), "err", err)
		writeJSONError(w, http.StatusInternalServerError, "history_delete_failed", "删除历史对话失败")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (m *Module) historyReady(w http.ResponseWriter) bool {
	if m.deps.History == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "ai_history_unavailable",
			"历史对话还没有接线")
		return false
	}
	return true
}

func normalizeHistoryItems(items []aihist.Item) ([]aihist.Item, error) {
	if len(items) == 0 {
		return nil, errors.New("items is required")
	}
	if len(items) > maxHistoryItems {
		return nil, errors.New("too many transcript items")
	}
	out := make([]aihist.Item, 0, len(items))
	// A card id is the browser's only key for pairing a tool result with its
	// card. Two cards sharing one id means a result can be written into the
	// wrong one, which is the transcript corruption this endpoint used to
	// persist verbatim (TR-1).
	seen := make(map[string]bool, len(items))
	for _, item := range items {
		switch item.Role {
		case "user", "assistant", "tool", "reasoning":
		default:
			return nil, errors.New("transcript item has an unknown role")
		}
		if utf8.RuneCountInString(item.Text) > 64<<10 {
			return nil, errors.New("transcript item is too large")
		}
		// P9-6: at most eight chips, which is also the chat request's bound.
		if len(item.Attachments) > 8 {
			item.Attachments = item.Attachments[:8]
		}
		// A tool card without a name or a call id cannot be replayed as a
		// provider tool exchange, and it cannot be matched by a result.
		if item.Role == "tool" {
			if strings.TrimSpace(item.Name) == "" || strings.TrimSpace(item.CallID) == "" {
				return nil, errors.New("tool card requires a name and a call id")
			}
		}
		if cardID := strings.TrimSpace(item.CardID); cardID != "" {
			if seen[cardID] {
				return nil, errors.New("duplicate card id in transcript: " + cardID)
			}
			seen[cardID] = true
		}
		// Tool cards are the only items that need a name; a user/assistant
		// bubble without text is noise and is dropped before storage. A bubble
		// that carries only the model's thinking is not noise: the provider
		// needs that text back with the tool calls (F-02).
		if item.Role != "tool" && strings.TrimSpace(item.Text) == "" &&
			strings.TrimSpace(item.Reasoning) == "" {
			continue
		}
		out = append(out, item)
	}
	if len(out) == 0 {
		return nil, errors.New("items is required")
	}
	return out, nil
}

func deriveTitle(items []aihist.Item) string {
	for _, item := range items {
		if item.Role == "user" && strings.TrimSpace(item.Text) != "" {
			return truncateRunes(collapseSpace(item.Text), maxTitleRunes)
		}
	}
	return "新对话"
}

func derivePreview(items []aihist.Item) string {
	for i := len(items) - 1; i >= 0; i-- {
		item := items[i]
		if item.Role != "user" && item.Role != "assistant" {
			continue
		}
		if text := collapseSpace(item.Text); text != "" {
			return truncateRunes(text, maxPreviewRunes)
		}
	}
	return ""
}

func collapseSpace(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

func truncateRunes(s string, max int) string {
	if max <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max]) + "…"
}
