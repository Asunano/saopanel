package ai

// F1: the approval continuation is a turn like any other.
//
// Two things must hold at the HTTP boundary. The approved tool result has to
// reach the server's own transcript (the browser's copy is a snapshot: an
// approval that is not persisted is lost on the next reload), and a second
// click on 批准 must be refused with 409 instead of starting a second executor
// for one nonce.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"

	aihist "saopanel/internal/ai/history"
	ailp "saopanel/internal/ai/loop"
	"saopanel/internal/core/approval"
)

// conversation reads the server's own transcript for one session.
func conversation(t *testing.T, h *harness, id string) aihist.Conversation {
	t.Helper()
	resp, err := http.Get(h.srv.URL + "/conversations/" + id)
	if err != nil {
		t.Fatalf("get conversation: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("conversation status = %d", resp.StatusCode)
	}
	var out struct {
		Conversation aihist.Conversation `json:"conversation"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatalf("decode conversation: %v", err)
	}
	return out.Conversation
}

// toolCard returns the one tool card of a transcript.
func toolCard(t *testing.T, items []aihist.Item) *aihist.Item {
	t.Helper()
	for i := range items {
		if items[i].Role == "tool" {
			return &items[i]
		}
	}
	return nil
}

// TestApprovalContinuationPersistsToolResult is F1: after the approval the
// server's transcript holds the tool card with its result, not a card frozen
// at "running". Without the runner's session lookup the continuation ran
// without a draft and the result was never written.
func TestApprovalContinuationPersistsToolResult(t *testing.T) {
	model := newModel(t, toolCall("call_1", "file.write", `{"path":"/pending","content":"a"}`),
		text("写好了"))
	h, _ := newHistoryHarness(t, model)
	// The write must land inside the harness' managed root, and the root is
	// only known once the harness exists.
	model.mu.Lock()
	model.script[0] = toolCall("call_1", "file.write",
		fmt.Sprintf(`{"path":%q,"content":"a"}`, h.dir+"/a.txt"))
	model.mu.Unlock()

	evs, _ := chatEvents(t, h, "sess_draft", "写一个文件")
	id := approvalID(t, evs)

	// Before the decision the card waits: the transcript knows the call and
	// says it is proposed, not running, so a reload offers the decision instead
	// of a spinner for work nobody is doing.
	before := conversation(t, h, "sess_draft")
	card := toolCard(t, before.Items)
	if card == nil {
		t.Fatalf("the pending card is missing: %+v", before.Items)
	}
	if card.Status != "proposed" {
		t.Fatalf("pending card = %+v", card)
	}

	status, raw := postTo(t, h.srv, "/approve", `{"approval_id":"`+id+`","decision":"approve"}`)
	if status != 200 {
		t.Fatalf("approve status = %d body = %s", status, raw)
	}
	if h.mod.ran != 1 {
		t.Fatalf("the approved write ran %d times", h.mod.ran)
	}

	after := conversation(t, h, "sess_draft")
	card = toolCard(t, after.Items)
	if card == nil {
		t.Fatalf("the approved card is gone: %+v", after.Items)
	}
	if card.Status != "ok" {
		t.Fatalf("approved card = %+v, want the tool result", card)
	}
	if !strings.Contains(card.Text, "bytes") {
		t.Fatalf("approved card text = %q, want the tool output", card.Text)
	}
}

// blockingApprovals parks inside Approve, so the approval continuation is
// still in flight (and still holds the session lock) while the test asks again.
type blockingApprovals struct {
	ailp.Approvals
	entered chan struct{}
	release chan struct{}
}

func (b *blockingApprovals) Approve(ctx context.Context, id, by string) (approval.Approval, error) {
	select {
	case b.entered <- struct{}{}:
	default:
	}
	<-b.release
	return b.Approvals.Approve(ctx, id, by)
}

// TestSecondApprovalIsRefusedWith409 is F1 on the lock: the second click on
// 批准 must be a plain 409 before the stream opens, not a second executor for
// one nonce.
func TestSecondApprovalIsRefusedWith409(t *testing.T) {
	dir := t.TempDir()
	model := newModel(t, toolCall("call_1", "file.write",
		fmt.Sprintf(`{"path":%q,"content":"a"}`, dir+"/a.txt")), text("写好了"))
	block := &blockingApprovals{entered: make(chan struct{}, 1), release: make(chan struct{})}
	// The parked decision is released even when an assertion fails: a blocked
	// request would keep the test server from closing.
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(block.release) }) }
	defer release()
	h := newHarnessFull(t, dir, model, nil, func(a ailp.Approvals) ailp.Approvals {
		block.Approvals = a
		return block
	})

	evs, _ := chatEvents(t, h, "sess_lock", "写一个文件")
	id := approvalID(t, evs)

	first := make(chan int, 1)
	go func() {
		status, _ := postTo(t, h.srv, "/approve", `{"approval_id":"`+id+`","decision":"approve"}`)
		first <- status
	}()
	// The decision is recorded but not yet applied: the session still waits on
	// this approval, so the second request must find it and be refused.
	<-block.entered

	status, body := postTo(t, h.srv, "/approve", `{"approval_id":"`+id+`","decision":"approve"}`)
	if status != http.StatusConflict {
		t.Fatalf("second approve status = %d body = %s", status, body)
	}
	if !strings.Contains(body, ailp.CodeTurnInProgress) {
		t.Fatalf("second approve body = %s", body)
	}

	release()
	if got := <-first; got != 200 {
		t.Fatalf("first approve status = %d", got)
	}
	if h.mod.ran != 1 {
		t.Fatalf("the approved write ran %d times", h.mod.ran)
	}
}
