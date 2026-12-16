package ai

// The two recovery endpoints: a reopened conversation must be able to see its
// live approval, and a save must be able to refuse a stale base.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	aihist "saopanel/internal/ai/history"
	ailp "saopanel/internal/ai/loop"
	"saopanel/internal/core/store"
	"saopanel/internal/store/writer"
)

// historyModule wires the conversation routes with a controllable clock, so a
// second save lands in a different millisecond than the first.
func historyModule(t *testing.T, now *time.Time, loop Loop) (*Module, *aihist.Store) {
	t.Helper()
	ctx := context.Background()
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "recovery.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	w, err := writer.Open(db.SQL(), writer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	w.Start(ctx)
	t.Cleanup(w.Close)
	hs, err := aihist.New(aihist.Options{
		DB: db.SQL(), Writer: w, Now: func() time.Time { return *now },
	})
	if err != nil {
		t.Fatal(err)
	}
	return &Module{deps: Deps{History: hs, Loop: loop}}, hs
}

func seedConversation(t *testing.T, hs *aihist.Store, id string) aihist.Conversation {
	t.Helper()
	conv := aihist.Conversation{
		Summary: aihist.Summary{ID: id, Title: "巡检"},
		Items:   []aihist.Item{{ID: 1, Role: "user", Text: "看看 nginx"}},
	}
	if err := hs.Save(context.Background(), conv); err != nil {
		t.Fatal(err)
	}
	got, err := hs.Get(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func serveHTTP(t *testing.T, m *Module, method, path, body string) (int, string) {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	rec := httptest.NewRecorder()
	m.HTTP().ServeHTTP(rec, req)
	return rec.Code, rec.Body.String()
}

// TestConversationDetailReportsLiveApproval: the history page needs the
// approval id, the call it gates and its window while the decision is still
// possible; once the loop no longer reports it, the field is omitted.
func TestConversationDetailReportsLiveApproval(t *testing.T) {
	now := time.Unix(10_000, 0)
	loop := &fakeTurnLoop{pending: nil}
	m, hs := historyModule(t, &now, loop)
	seedConversation(t, hs, "sess_pending")

	status, body := serveHTTP(t, m, http.MethodGet, "/conversations/sess_pending", "")
	if status != http.StatusOK {
		t.Fatalf("get = %d %s", status, body)
	}
	if strings.Contains(body, "pending_approval") {
		t.Fatalf("a conversation without an approval carries the field: %s", body)
	}

	expires := now.Add(5 * time.Minute).UnixMilli()
	loop.pending = &ailp.PendingInfo{
		ApprovalID: "ap_live", Tool: "file.write", Args: []byte(`{"path":"x"}`),
		CardID: "card_9", CallID: "call_9", ExpiresAt: expires,
	}
	status, body = serveHTTP(t, m, http.MethodGet, "/conversations/sess_pending", "")
	if status != http.StatusOK {
		t.Fatalf("get = %d %s", status, body)
	}
	var got struct {
		Conversation struct {
			PendingApproval *struct {
				ApprovalID string `json:"approval_id"`
				Tool       string `json:"tool"`
				Args       string `json:"args"`
				CardID     string `json:"card_id"`
				CallID     string `json:"call_id"`
				ExpiresAt  int64  `json:"expires_at"`
			} `json:"pending_approval"`
		} `json:"conversation"`
	}
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatal(err)
	}
	pa := got.Conversation.PendingApproval
	if pa == nil || pa.ApprovalID != "ap_live" || pa.Tool != "file.write" ||
		pa.Args != `{"path":"x"}` || pa.CardID != "card_9" || pa.CallID != "call_9" ||
		pa.ExpiresAt != expires {
		t.Fatalf("pending_approval = %+v body=%s", pa, body)
	}

	// The approval expired or another request decided it: the reopened page
	// must not be told there is something to approve.
	loop.pending = nil
	status, body = serveHTTP(t, m, http.MethodGet, "/conversations/sess_pending", "")
	if status != http.StatusOK || strings.Contains(body, "pending_approval") {
		t.Fatalf("after expiry = %d %s", status, body)
	}
}

// TestConversationSaveRefusesStaleBase: two saves based on the same read must
// not silently overwrite each other. The second answers 409 with the version
// that won, and an unconditional save keeps the old behaviour.
func TestConversationSaveRefusesStaleBase(t *testing.T) {
	now := time.Unix(20_000, 0)
	m, hs := historyModule(t, &now, nil)
	conv := seedConversation(t, hs, "sess_tabs")
	base := conv.UpdatedAt

	now = now.Add(time.Second)
	first := `{"title":"标签页 A","base_updated_at":` + itoa64(base) +
		`,"items":[{"id":1,"role":"user","text":"A"}]}`
	status, body := serveHTTP(t, m, http.MethodPut, "/conversations/sess_tabs", first)
	if status != http.StatusOK {
		t.Fatalf("first save = %d %s", status, body)
	}
	updated := now.UnixMilli()

	second := `{"title":"标签页 B","base_updated_at":` + itoa64(base) +
		`,"items":[{"id":1,"role":"user","text":"B"}]}`
	status, body = serveHTTP(t, m, http.MethodPut, "/conversations/sess_tabs", second)
	if status != http.StatusConflict || !strings.Contains(body, "conversation_conflict") {
		t.Fatalf("stale save = %d %s", status, body)
	}
	var conflict struct {
		UpdatedAt int64 `json:"updated_at"`
	}
	if err := json.Unmarshal([]byte(body), &conflict); err != nil {
		t.Fatal(err)
	}
	if conflict.UpdatedAt != updated {
		t.Fatalf("conflict updated_at = %d, want %d", conflict.UpdatedAt, updated)
	}
	stored, err := hs.Get(context.Background(), "sess_tabs")
	if err != nil {
		t.Fatal(err)
	}
	if stored.Title != "标签页 A" {
		t.Fatalf("the stale save overwrote the winner: %q", stored.Title)
	}

	// No base_updated_at keeps the pre-fix unconditional save.
	now = now.Add(time.Second)
	third := `{"title":"标签页 B","items":[{"id":1,"role":"user","text":"B"}]}`
	if status, body = serveHTTP(t, m, http.MethodPut, "/conversations/sess_tabs", third); status != http.StatusOK {
		t.Fatalf("unconditional save = %d %s", status, body)
	}
}

func itoa64(v int64) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// TestConversationDetailExposesRealLiveApproval runs the real loop: a write
// suspends, and the stored conversation reports the approval through the
// loop's session state (not a browser hint). Answering it removes the field.
func TestConversationDetailExposesRealLiveApproval(t *testing.T) {
	model := newModel(t, "", text("已拒绝"))
	h, _ := newHistoryHarness(t, model)
	model.mu.Lock()
	model.script[0] = toolCall("call_1", "file.write",
		fmt.Sprintf(`{"path":%q,"content":"a"}`, h.dir+"/a.txt"))
	model.mu.Unlock()

	evs, _ := chatEvents(t, h, "sess_live_ap", "写一个文件")
	id := approvalID(t, evs)

	detail := func() map[string]any {
		t.Helper()
		req, err := http.NewRequest(http.MethodGet, h.srv.URL+"/conversations/sess_live_ap", nil)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var out struct {
			Conversation map[string]any `json:"conversation"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
			t.Fatal(err)
		}
		return out.Conversation
	}

	conversation := detail()
	pa, _ := conversation["pending_approval"].(map[string]any)
	if pa == nil {
		t.Fatalf("no pending_approval on a suspended turn: %+v", conversation)
	}
	if pa["approval_id"] != id || pa["tool"] != "file.write" ||
		pa["card_id"] == "" || pa["call_id"] != "call_1" {
		t.Fatalf("pending_approval = %+v", pa)
	}
	if expires, _ := pa["expires_at"].(float64); expires <= float64(time.Now().UnixMilli()-time.Minute.Milliseconds()) {
		t.Fatalf("expires_at = %v", pa["expires_at"])
	}

	if status, raw := postTo(t, h.srv, "/approve",
		`{"approval_id":"`+id+`","decision":"deny"}`); status != 200 {
		t.Fatalf("deny = %d %s", status, raw)
	}
	if _, present := detail()["pending_approval"]; present {
		t.Fatal("a decided approval is still reported")
	}
}
