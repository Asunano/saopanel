package ai

// What the recorded decision is still worth when everything after it breaks:
// the upstream 500s, the provider is disabled, or the provider is switched. The
// commit signal and the tool results must survive all three.

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"saopanel/internal/ai/provider"
)

func TestHTTPUpstreamFailureAfterCommitKeepsDecision(t *testing.T) {
	dir := t.TempDir()
	model := newModel(t, toolCall("call_1", "file.write",
		fmt.Sprintf(`{"path":%q,"content":"a"}`, dir+"/a.txt")))
	model.failFrom = 1 // the request after the approved write is HTTP 500
	h := newHarnessFull(t, dir, model, nil, nil)
	evs, _ := chatEvents(t, h, "", "write then fail")
	sid := doneSession(t, evs)
	id := approvalID(t, evs)

	status, raw := postTo(t, h.srv, "/approve", `{"approval_id":"`+id+`","decision":"approve"}`)
	if status != 200 {
		t.Fatalf("approve status = %d body = %s", status, raw)
	}
	ep, _ := terminal(t, raw)
	em := eventData(t, ep)
	if em["approval_committed"] != true || em["decision"] != "approved" {
		t.Fatalf("downstream failure lost the commit signal: %s", ep.Data)
	}
	if _, present := em["pending_approval"]; present {
		t.Fatalf("committed failure still carries pending: %s", ep.Data)
	}
	if n := eventCount(events(t, raw), "tool_result"); n != 1 {
		t.Fatalf("approved write has no real result: %s", raw)
	}
	if h.mod.ran != 1 {
		t.Fatalf("write ran %d times", h.mod.ran)
	}

	// A retry is an ordinary new request; it must not be treated as a repeat of
	// the consumed approval.
	_, raw = postTo(t, h.srv, "/chat", `{"message":"retry","session_id":"`+sid+`"}`)
	ep, _ = terminal(t, raw)
	if code := eventData(t, ep)["code"]; code == "approval_already_decided" {
		t.Fatalf("retry reused the approval: %s", ep.Data)
	}
}

func TestHTTPProviderDisabledAfterApprovalKeepsCommit(t *testing.T) {
	dir := t.TempDir()
	model := newModel(t, multiToolCall("file.write",
		fmt.Sprintf(`{"path":%q,"content":"a"}`, dir+"/a.txt"), "call_", 2))
	h := newHarnessFull(t, dir, model, nil, nil)
	evs, _ := chatEvents(t, h, "", "write then disable")
	id := approvalID(t, evs)

	ctx := context.Background()
	list, err := h.prov.List(ctx)
	if err != nil || len(list) != 1 {
		t.Fatalf("providers = %+v err=%v", list, err)
	}
	off := false
	if _, err := h.prov.Save(ctx, provider.Save{Kind: provider.KindOpenAI,
		BaseURL: model.URL + "/v1", Model: "fake", Enabled: &off}); err != nil {
		t.Fatalf("disable: %v", err)
	}

	status, raw := postTo(t, h.srv, "/approve", `{"approval_id":"`+id+`","decision":"approve"}`)
	if status != 200 {
		t.Fatalf("status = %d body = %s", status, raw)
	}
	ep, _ := terminal(t, raw)
	em := eventData(t, ep)
	if em["approval_committed"] != true || em["decision"] != "approved" {
		t.Fatalf("pick failure lost commit: %s", ep.Data)
	}
	if _, present := em["pending_approval"]; present {
		t.Fatalf("pick failure kept pending: %s", ep.Data)
	}
	if h.mod.ran != 1 {
		t.Fatalf("approved write ran %d times", h.mod.ran)
	}
	// resolveModel failed after the first result. The second call must still get
	// a coded tool result or the assistant message keeps orphan tool_calls.
	sess, ok := h.store.Get(doneSession(t, evs))
	if !ok {
		t.Fatal("session is gone")
	}
	var ids []string
	for _, m := range sess.Messages {
		if m.Role == "tool" {
			ids = append(ids, m.ToolCallID)
		}
	}
	if strings.Join(ids, " ") != "call_0 call_1" {
		t.Fatalf("tool result ids = %v\n%s", ids, h.logs.String())
	}
	last := sess.Messages[len(sess.Messages)-1]
	if last.ToolCallID != "call_1" || !strings.Contains(last.Content, "provider_not_configured") {
		t.Fatalf("remaining call result = %s", last.Content)
	}
}

func TestHTTPProviderSwitchDuringApprovalUsesNewModel(t *testing.T) {
	dir := t.TempDir()
	model := newModel(t,
		toolCall("call_1", "file.write", fmt.Sprintf(`{"path":%q,"content":"a"}`, dir+"/a.txt")),
		toolCall("call_2", "file.write", fmt.Sprintf(`{"path":%q,"content":"b"}`, dir+"/b.txt")),
		text("done"))
	h := newHarnessFull(t, dir, model, nil, nil)
	evs, _ := chatEvents(t, h, "", "switch during approval")
	sid := doneSession(t, evs)
	id := approvalID(t, evs)

	ctx := context.Background()
	list, err := h.prov.List(ctx)
	if err != nil || len(list) != 1 {
		t.Fatalf("providers = %+v err=%v", list, err)
	}
	off := false
	if _, err := h.prov.Save(ctx, provider.Save{Kind: provider.KindOpenAI,
		BaseURL: model.URL + "/v1", Model: "fake", Enabled: &off}); err != nil {
		t.Fatalf("disable A: %v", err)
	}
	if _, err := h.prov.Save(ctx, provider.Save{Kind: provider.KindOpenAI,
		BaseURL: model.URL + "/v1", Model: "fake-b", Key: testKey}); err != nil {
		t.Fatalf("save B: %v", err)
	}

	status, raw := postTo(t, h.srv, "/approve", `{"approval_id":"`+id+`","decision":"approve"}`)
	if status != 200 {
		t.Fatalf("approve status = %d body = %s", status, raw)
	}
	dm := eventData(t, find(t, events(t, raw), "done"))
	if dm["model"] != "fake-b" || dm["provider_id"] == "" {
		t.Fatalf("resume done model = %v", dm)
	}
	if dm["pending_approval"] == "" {
		t.Fatalf("second write did not wait for approval: %s", raw)
	}
	second := dm["pending_approval"].(string)

	status, raw = postTo(t, h.srv, "/approve", `{"approval_id":"`+second+`","decision":"approve"}`)
	if status != 200 {
		t.Fatalf("second approve status = %d body = %s", status, raw)
	}
	dm = eventData(t, find(t, events(t, raw), "done"))
	if dm["model"] != "fake-b" {
		t.Fatalf("final done model = %v, want fake-b", dm["model"])
	}
	if sid == "" {
		t.Fatal("no session id")
	}
}
