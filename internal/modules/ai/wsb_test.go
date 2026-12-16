package ai

// Regression tests for the conversation-scoped fixes (WS-B): transcript card
// pairing, the draft that seeds from the server instead of the browser, the
// per-session execution lock, the rebuilt tool history and the loop breaker.
//
// This file holds the draft and transcript half; the session lock and the loop
// breaker are in wsb_session_test.go, the rebuilt history in
// wsb_history_test.go.

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"saopanel/internal/ai/client"
	aihist "saopanel/internal/ai/history"
)

func quietModule() *Module {
	return &Module{deps: Deps{Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}}
}

// TestTurnDraftResultFillsTheLastOpenCard is TR-1: two cards share one id, the
// first is finished; a result for the second must not overwrite the first.
func TestTurnDraftResultFillsTheLastOpenCard(t *testing.T) {
	m := quietModule()
	d := m.newTurnDraftFromItems("sess_dup", []aihist.Item{
		{ID: 1, Role: "tool", CardID: "card_1", CallID: "call_1", Name: "host.info",
			Args: "{}", Text: "old host info", Status: "ok"},
		{ID: 2, Role: "tool", CardID: "card_1", CallID: "call_2", Name: "appstore.catalog",
			Args: "{}", Status: "running"},
	})
	d.observe("tool_result", map[string]any{"id": "call_2", "card_id": "card_1",
		"name": "appstore.catalog", "ok": true, "summary": "items: mariadb"})

	if d.items[0].Text != "old host info" || d.items[0].Status != "ok" {
		t.Fatalf("the finished card absorbed the new result: %+v", d.items[0])
	}
	if d.items[1].Text != "items: mariadb" || d.items[1].Status != "ok" {
		t.Fatalf("the running card did not get its result: %+v", d.items[1])
	}
}

// TestTurnDraftRenumbersDuplicateCardID: a second card with an id already in
// the transcript is renamed and logged, and the result still finds it by call
// id.
func TestTurnDraftRenumbersDuplicateCardID(t *testing.T) {
	m := quietModule()
	d := m.newTurnDraftFromItems("sess_dup2", []aihist.Item{
		{ID: 1, Role: "tool", CardID: "card_1", CallID: "call_1", Name: "host.info",
			Text: "old", Status: "ok"},
	})
	d.observe("tool_call", map[string]any{"id": "call_9", "card_id": "card_1",
		"name": "appstore.catalog", "args": "{}", "risk": "read"})
	if len(d.items) != 2 {
		t.Fatalf("items = %d", len(d.items))
	}
	if got := d.items[1].CardID; got != "card_1_dup2" {
		t.Fatalf("duplicate card id kept as %q, want card_1_dup2", got)
	}
	d.observe("tool_call", map[string]any{"id": "call_10", "card_id": "card_1",
		"name": "appstore.catalog", "args": "{}", "risk": "read"})
	if got := d.items[2].CardID; got != "card_1_dup3" {
		t.Fatalf("third duplicate kept as %q, want card_1_dup3", got)
	}

	d.observe("tool_result", map[string]any{"id": "call_9", "card_id": "card_1",
		"name": "appstore.catalog", "ok": true, "summary": "items"})
	if d.items[0].Text != "old" || d.items[0].Status != "ok" {
		t.Fatalf("the old card was rewritten: %+v", d.items[0])
	}
	if d.items[1].Text != "items" || d.items[1].Status != "ok" {
		t.Fatalf("the renumbered card did not get its result: %+v", d.items[1])
	}
}

// TestTurnDraftFlushKeepsStoredModelAndProvider is F-07: a draft flush must not
// blank the two columns the sidebar renders.
func TestTurnDraftFlushKeepsStoredModelAndProvider(t *testing.T) {
	m, hs := draftTestModule(t)
	ctx := context.Background()
	seed := aihist.Conversation{
		Summary: aihist.Summary{ID: "sess_model", Title: "已有会话", Model: "claude-x", Provider: "p1"},
		Items:   []aihist.Item{{ID: 1, Role: "user", Text: "hi"}},
	}
	if err := hs.Save(ctx, seed); err != nil {
		t.Fatal(err)
	}
	d := m.chatDraft("sess_model", nil, "再来一条")
	d.finish("done")

	conv, err := hs.Get(ctx, "sess_model")
	if err != nil {
		t.Fatal(err)
	}
	if conv.Model != "claude-x" || conv.Provider != "p1" {
		t.Fatalf("draft flush blanked model/provider: %q/%q", conv.Model, conv.Provider)
	}
	if len(conv.Items) != 2 || conv.Items[1].Text != "再来一条" {
		t.Fatalf("draft items = %+v", conv.Items)
	}
}

// TestChatDraftSeedsFromStoredTranscript is F-08: a new turn keeps the tool
// cards the browser's prose-only history would have truncated.
func TestChatDraftSeedsFromStoredTranscript(t *testing.T) {
	m, hs := draftTestModule(t)
	ctx := context.Background()
	seed := aihist.Conversation{
		Summary: aihist.Summary{ID: "sess_seed"},
		Items: []aihist.Item{
			{ID: 1, Role: "user", Text: "检查 nginx"},
			{ID: 2, Role: "tool", CardID: "card_ab_1", CallID: "call_1", Name: "files.read",
				Args: `{"path":"/etc/nginx"}`, Text: "listen 80", Status: "ok"},
			{ID: 3, Role: "assistant", Text: "80 端口是 nginx"},
		},
	}
	if err := hs.Save(ctx, seed); err != nil {
		t.Fatal(err)
	}
	browser := []client.Message{{Role: "user", Content: "browser-only"}}
	d := m.chatDraft("sess_seed", browser, "继续")
	if len(d.items) != 4 {
		t.Fatalf("draft items = %d, want the stored three plus the new message: %+v", len(d.items), d.items)
	}
	if d.items[1].CardID != "card_ab_1" || d.items[1].Text != "listen 80" {
		t.Fatalf("stored tool card lost: %+v", d.items[1])
	}
	if d.items[3].Role != "user" || d.items[3].Text != "继续" {
		t.Fatalf("new user message = %+v", d.items[3])
	}
	// A resent message must not open a second bubble.
	if d2 := m.chatDraft("sess_seed", nil, "继续"); len(d2.items) != 4 {
		t.Fatalf("resent message duplicated the bubble: %+v", d2.items)
	}

	// Without a stored record the browser's copy is the only seed.
	fresh := m.chatDraft("sess_unknown", browser, "新问题")
	if len(fresh.items) != 2 || fresh.items[0].Text != "browser-only" || fresh.items[1].Text != "新问题" {
		t.Fatalf("fallback draft = %+v", fresh.items)
	}
}

// TestConversationSaveValidatesTranscript: the PUT used to store a broken
// transcript verbatim; a duplicated card id or a nameless tool card is a 422.
func TestConversationSaveValidatesTranscript(t *testing.T) {
	m, _ := draftTestModule(t)
	valid := `{"items":[{"id":1,"role":"user","text":"hi"},` +
		`{"id":2,"role":"tool","cardId":"card_1","callId":"call_1","name":"files.read",` +
		`"text":"x","status":"ok"}]}`
	if status, body := doHTTP(t, m, http.MethodPut, "/conversations/sess_ok", valid); status != 200 {
		t.Fatalf("valid transcript status = %d body = %s", status, body)
	}

	duplicate := `{"items":[` +
		`{"id":1,"role":"tool","cardId":"card_1","callId":"call_1","name":"files.read","text":"x","status":"ok"},` +
		`{"id":2,"role":"tool","cardId":"card_1","callId":"call_2","name":"files.read","text":"y","status":"ok"}]}`
	status, body := doHTTP(t, m, http.MethodPut, "/conversations/sess_dup", duplicate)
	if status != http.StatusUnprocessableEntity || !strings.Contains(body, "transcript_invalid") {
		t.Fatalf("duplicate card id: status = %d body = %s", status, body)
	}

	nameless := `{"items":[{"id":1,"role":"tool","cardId":"card_2","callId":"call_1","text":"x","status":"ok"}]}`
	status, body = doHTTP(t, m, http.MethodPut, "/conversations/sess_noname", nameless)
	if status != http.StatusUnprocessableEntity || !strings.Contains(body, "transcript_invalid") {
		t.Fatalf("nameless tool card: status = %d body = %s", status, body)
	}

	uncalled := `{"items":[{"id":1,"role":"tool","cardId":"card_3","name":"files.read","text":"x","status":"ok"}]}`
	status, body = doHTTP(t, m, http.MethodPut, "/conversations/sess_nocall", uncalled)
	if status != http.StatusUnprocessableEntity || !strings.Contains(body, "transcript_invalid") {
		t.Fatalf("tool card without a call id: status = %d body = %s", status, body)
	}
}
