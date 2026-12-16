package ai

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	aihist "saopanel/internal/ai/history"
	ailp "saopanel/internal/ai/loop"
	"saopanel/internal/core/store"
	"saopanel/internal/store/writer"
)

func draftTestModule(t *testing.T) (*Module, *aihist.Store) {
	t.Helper()
	ctx := context.Background()
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "draft.db"))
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
	hs, err := aihist.New(aihist.Options{DB: db.SQL(), Writer: w, Now: time.Now})
	if err != nil {
		t.Fatal(err)
	}
	return &Module{deps: Deps{History: hs}}, hs
}

func TestTurnDraftPersistsDeltaAndTerminalStatus(t *testing.T) {
	m, hs := draftTestModule(t)
	d := m.newTurnDraft("sess_draft", nil, "检查 nginx")
	d.observe("delta", map[string]any{"text": "80 端口由 "})
	d.observe("delta", map[string]any{"text": "nginx 监听。"})
	d.observe("done", map[string]any{"session_id": "sess_draft"})
	d.finish("done")

	ctx := context.Background()
	conv, err := hs.Get(ctx, "sess_draft")
	if err != nil {
		t.Fatal(err)
	}
	if conv.Status != "done" || len(conv.Items) != 2 {
		t.Fatalf("status/items = %q/%d, want done/2", conv.Status, len(conv.Items))
	}
	if conv.Items[1].Role != "assistant" || conv.Items[1].Text != "80 端口由 nginx 监听。" {
		t.Fatalf("assistant item = %+v", conv.Items[1])
	}
}

func TestTurnDraftMarksCanceledStreamInterrupted(t *testing.T) {
	m, hs := draftTestModule(t)
	d := m.newTurnDraft("sess_cut", nil, "继续")
	d.observe("delta", map[string]any{"text": "已经生成的内容"})
	d.finish("interrupted")
	ctx := context.Background()
	conv, err := hs.Get(ctx, "sess_cut")
	if err != nil {
		t.Fatal(err)
	}
	if conv.Status != "interrupted" {
		t.Fatalf("status = %q", conv.Status)
	}
	if len(conv.Items) != 2 || conv.Items[1].Text == "" {
		t.Fatalf("partial items lost: %+v", conv.Items)
	}
}

// fakeTurnLoop is the module's orchestrator seam for transcript tests: no
// model, only the read-only pending approval the draft consults.
type fakeTurnLoop struct {
	pending *ailp.PendingInfo
}

func (*fakeTurnLoop) Turn(context.Context, string, ailp.TurnInput, ailp.Emitter) (ailp.TurnResult, error) {
	return ailp.TurnResult{}, nil
}

func (*fakeTurnLoop) Resume(context.Context, string, string, string, ailp.Emitter) (ailp.TurnResult, error) {
	return ailp.TurnResult{}, nil
}

func (f *fakeTurnLoop) PendingForSession(context.Context, string) (ailp.PendingInfo, bool) {
	if f.pending == nil {
		return ailp.PendingInfo{}, false
	}
	return *f.pending, true
}

// TestTurnDraftInterruptedClosesRunningCard: a canceled stream must not leave
// a spinning card in the stored transcript. The text already received stays;
// the card gets a coded failure reason instead.
func TestTurnDraftInterruptedClosesRunningCard(t *testing.T) {
	m, hs := draftTestModule(t)
	d := m.newTurnDraftFromItems("sess_cut_tool", []aihist.Item{
		{ID: 1, Role: "user", Text: "看看端口"},
		{ID: 2, Role: "tool", CardID: "card_1", CallID: "call_1", Name: "sec.ports",
			Args: "{}", Status: "running", Text: "已经收到的一行输出"},
	})
	d.finish("interrupted")

	conv, err := hs.Get(context.Background(), "sess_cut_tool")
	if err != nil {
		t.Fatal(err)
	}
	if conv.Status != "interrupted" {
		t.Fatalf("status = %q", conv.Status)
	}
	for _, item := range conv.Items {
		if item.Role == "tool" && item.Status == "running" {
			t.Fatalf("a running card survived the interruption: %+v", item)
		}
	}
	card := conv.Items[1]
	if card.Status != "failed" || card.Text != "已经收到的一行输出" {
		t.Fatalf("card = %+v", card)
	}
}

// TestTurnDraftInterruptedKeepsOnlyLiveProposedCard: a card waiting for a human
// stays proposed while the approval is still live; a proposed card whose
// approval is gone becomes failed with the reason. Other running cards close.
func TestTurnDraftInterruptedKeepsOnlyLiveProposedCard(t *testing.T) {
	m, hs := draftTestModule(t)
	m.deps.Loop = &fakeTurnLoop{pending: &ailp.PendingInfo{
		ApprovalID: "ap_1", Tool: "file.write", CallID: "call_2", CardID: "card_2",
		ExpiresAt: time.Now().Add(time.Minute).UnixMilli(),
	}}
	d := m.newTurnDraftFromItems("sess_cut_approval", []aihist.Item{
		{ID: 1, Role: "user", Text: "写文件"},
		{ID: 2, Role: "tool", CardID: "card_1", CallID: "call_1", Name: "host.info",
			Args: "{}", Status: "running"},
		{ID: 3, Role: "tool", CardID: "card_2", CallID: "call_2", Name: "file.write",
			Args: `{"path":"x"}`, Status: "proposed"},
		{ID: 4, Role: "tool", CardID: "card_3", CallID: "call_3", Name: "file.write",
			Args: `{"path":"y"}`, Status: "proposed"},
	})
	d.finish("interrupted")

	conv, err := hs.Get(context.Background(), "sess_cut_approval")
	if err != nil {
		t.Fatal(err)
	}
	if conv.Items[1].Status != "failed" {
		t.Fatalf("running card = %+v", conv.Items[1])
	}
	if conv.Items[2].Status != "proposed" {
		t.Fatalf("live proposed card = %+v", conv.Items[2])
	}
	if conv.Items[3].Status != "failed" || conv.Items[3].Text == "" {
		t.Fatalf("dead proposed card = %+v", conv.Items[3])
	}
}

// TestTurnDraftApprovalMarksCardProposed: the approval frame moves the card it
// gates from running to proposed, which is the state a reload renders.
func TestTurnDraftApprovalMarksCardProposed(t *testing.T) {
	m, _ := draftTestModule(t)
	d := m.newTurnDraft("sess_ask", nil, "把文件改掉")
	d.observe("tool_call", map[string]any{
		"id": "call_1", "card_id": "card_1", "name": "file.write", "args": `{"path":"x"}`,
	})
	d.observe("approval_required", map[string]any{
		"approval_id": "ap_1", "call_id": "call_1", "card_id": "card_1", "tool": "file.write",
	})
	if len(d.items) != 2 || d.items[1].Status != "proposed" {
		t.Fatalf("items = %+v", d.items)
	}
}
