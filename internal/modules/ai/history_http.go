package ai

// HTTP face of the durable transcript store. Execution state stays in the
// loop; these handlers only list, reopen and remove the bubbles the browser
// showed. A missing store is a 503, never a panic: history is an enhancement,
// not a precondition for chatting.

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	aihist "saopanel/internal/ai/history"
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
	writeJSON(w, http.StatusOK, map[string]any{"conversation": conv})
}

// conversationSaveRequest is the browser's transcript. Title and preview are
// optional: the server derives them from the first/last useful bubble when
// they are blank, so an older client can still save.
type conversationSaveRequest struct {
	Title    string        `json:"title"`
	Preview  string        `json:"preview"`
	Model    string        `json:"model"`
	Provider string        `json:"provider"`
	Items    []aihist.Item `json:"items"`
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
	items, err := normalizeHistoryItems(body.Items)
	if err != nil {
		writeJSONError(w, http.StatusUnprocessableEntity, "args_invalid", err.Error())
		return
	}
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
	title := truncateRunes(strings.TrimSpace(body.Title), maxTitleRunes)
	if title == "" {
		title = deriveTitle(items)
	}
	preview := truncateRunes(strings.TrimSpace(body.Preview), maxPreviewRunes)
	if preview == "" {
		preview = derivePreview(items)
	}
	conv := aihist.Conversation{
		Summary: aihist.Summary{
			ID:       id,
			Title:    title,
			Preview:  preview,
			Model:    strings.TrimSpace(body.Model),
			Provider: strings.TrimSpace(body.Provider),
		},
		Items: items,
	}
	if err := m.deps.History.Save(r.Context(), conv); err != nil {
		m.log().Warn("ai history save failed", "id", id, "err", err)
		writeJSONError(w, http.StatusInternalServerError, "history_save_failed", "保存历史对话失败")
		return
	}
	// Return the stored row so the client can adopt the server-derived title
	// and timestamps without another list round-trip.
	stored, err := m.deps.History.Get(r.Context(), id)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"conversation": conv})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"conversation": stored})
}

func (m *Module) handleConversationDelete(w http.ResponseWriter, r *http.Request) {
	if !m.historyReady(w) {
		return
	}
	if err := m.deps.History.Delete(r.Context(), r.PathValue("id")); err != nil {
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
	for _, item := range items {
		switch item.Role {
		case "user", "assistant", "tool", "reasoning":
		default:
			return nil, errors.New("transcript item has an unknown role")
		}
		if utf8.RuneCountInString(item.Text) > 64<<10 {
			return nil, errors.New("transcript item is too large")
		}
		// Tool cards are the only items that need a name; a user/assistant
		// bubble without text is noise and is dropped before storage.
		if item.Role != "tool" && strings.TrimSpace(item.Text) == "" {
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
