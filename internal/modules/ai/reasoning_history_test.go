package ai

// F2: the thinking a reasoner model sends must survive in the transcript and
// come back with the tool calls.
//
// DeepSeek requires the assistant's reasoning_content on the next request when
// that message also carries tool calls, so a rebuilt session that dropped the
// thinking was refused by the provider. The server's own draft keeps it in the
// assistant bubble; the browser keeps it in its own thinking block, and both
// shapes rebuild into the same message.

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"saopanel/internal/ai/client"
	aihist "saopanel/internal/ai/history"
)

// reasoningThenTool frames one thinking delta and the tool call that follows
// it, the way a reasoner model sends them in one stream.
func reasoningThenTool(thinking, id, name, args string) string {
	return fmt.Sprintf("data: {\"choices\":[{\"delta\":{\"reasoning_content\":%q}}]}\n\n"+
		"data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":%q,"+
		"\"function\":{\"name\":%q,\"arguments\":%q}}]}}]}\n\n"+
		"data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"tool_calls\"}]}\n\n"+
		"data: [DONE]\n\n", thinking, id, name, args)
}

// TestHistoryRebuildKeepsReasoningWithToolCalls is the pure rebuild: the
// bubble that carried the thinking and the tool cards that followed it must
// rebuild into one message that has both the reasoning and the calls.
func TestHistoryRebuildKeepsReasoningWithToolCalls(t *testing.T) {
	items := []aihist.Item{
		{ID: 1, Role: "user", Text: "查一下 nginx"},
		{ID: 2, Role: "assistant", Reasoning: "先看配置"},
		{ID: 3, Role: "tool", CardID: "c1", CallID: "call_1", Name: "files.read",
			Args: `{"path":"/etc/nginx/nginx.conf"}`, Text: "listen 80", Status: "ok"},
		{ID: 4, Role: "assistant", Text: "80 端口是 nginx"},
	}
	msgs := historyMessages(items, 48, 64<<10)
	var call *client.Message
	for i := range msgs {
		if len(msgs[i].ToolCalls) > 0 {
			call = &msgs[i]
		}
	}
	if call == nil {
		t.Fatalf("the tool call is gone: %+v", msgs)
	}
	if call.ReasoningContent != "先看配置" {
		t.Fatalf("rebuilt reasoning = %q", call.ReasoningContent)
	}
	if len(call.ToolCalls) != 1 || call.ToolCalls[0].ID != "call_1" {
		t.Fatalf("rebuilt calls = %+v", call.ToolCalls)
	}
	// The browser's own thinking block is the same text in another shape: it
	// must rebuild into the same message.
	browser := []aihist.Item{
		{ID: 1, Role: "user", Text: "查一下 nginx"},
		{ID: 2, Role: "reasoning", Text: "先看配置"},
		{ID: 3, Role: "tool", CardID: "c1", CallID: "call_1", Name: "files.read",
			Args: `{"path":"/etc/nginx/nginx.conf"}`, Text: "listen 80", Status: "ok"},
	}
	msgs = historyMessages(browser, 48, 64<<10)
	if len(msgs) != 3 || msgs[1].ReasoningContent != "先看配置" || len(msgs[1].ToolCalls) != 1 {
		t.Fatalf("the browser's thinking block was not restored: %+v", msgs)
	}
}

// TestDraftKeepsReasoningInTheTranscript is the server's own draft: the
// thinking of a live turn is written to the transcript, so a rebuilt session
// can hand it back to the provider.
func TestDraftKeepsReasoningInTheTranscript(t *testing.T) {
	model := newModel(t, reasoningThenTool("先看配置", "call_1", "file.read", `{"path":"x"}`),
		text("80 端口是 nginx"))
	h, hist := newHistoryHarness(t, model)
	model.mu.Lock()
	model.script[0] = reasoningThenTool("先看配置", "call_1", "file.read",
		fmt.Sprintf(`{"path":%q}`, h.dir+"/nginx.conf"))
	model.mu.Unlock()

	evs, _ := chatEvents(t, h, "sess_reason", "查一下 nginx")
	if n := eventCount(evs, "error"); n != 0 {
		t.Fatalf("the turn produced %d errors", n)
	}

	conv, err := hist.Get(context.Background(), "sess_reason")
	if err != nil {
		t.Fatal(err)
	}
	var thinking string
	for _, item := range conv.Items {
		if item.Role == "assistant" && item.Reasoning != "" {
			thinking = item.Reasoning
		}
	}
	if thinking != "先看配置" {
		t.Fatalf("the transcript lost the thinking: %+v", conv.Items)
	}
	// The rebuilt message carries the thinking with its tool calls.
	msgs := historyMessages(conv.Items, 48, 64<<10)
	var call *client.Message
	for i := range msgs {
		if len(msgs[i].ToolCalls) > 0 {
			call = &msgs[i]
		}
	}
	if call == nil {
		t.Fatalf("the rebuilt history has no tool call: %+v", msgs)
	}
	if call.ReasoningContent != "先看配置" {
		t.Fatalf("rebuilt reasoning = %q", call.ReasoningContent)
	}
	if !strings.Contains(call.ToolCalls[0].Function.Arguments, "nginx.conf") {
		t.Fatalf("rebuilt arguments = %q", call.ToolCalls[0].Function.Arguments)
	}
}

// TestBrowserSaveKeepsTheThinking is F2 on the save path: the browser's
// payload has no field for the thinking, so the server's own transcript is the
// fact, and the thinking must survive the save.
func TestBrowserSaveKeepsTheThinking(t *testing.T) {
	model := newModel(t, text("ok"))
	h, hist := newHistoryHarness(t, model)
	// The server's own draft: an assistant bubble with the thinking and the
	// tool card that followed it.
	seed := aihist.Conversation{
		Summary: aihist.Summary{ID: "sess_think", Title: "巡检", Model: "m", Provider: "p"},
		Items: []aihist.Item{
			{ID: 1, Role: "user", Text: "查一下 nginx"},
			{ID: 2, Role: "assistant", Reasoning: "先看配置"},
			{ID: 3, Role: "tool", CardID: "card_x_1", CallID: "call_1", Name: "files.read",
				Args: `{"path":"/etc/nginx/nginx.conf"}`, Text: "listen 80", Status: "ok"},
		},
	}
	if err := hist.Save(context.Background(), seed); err != nil {
		t.Fatal(err)
	}
	// The browser's save: the thinking is not in the payload, and the empty
	// bubble goes with it.
	status, body := putConversation(t, h, "sess_think",
		`{"title":"巡检","model":"m","provider":"p","items":[`+
			`{"id":1,"role":"user","text":"查一下 nginx"},`+
			`{"id":3,"role":"tool","cardId":"card_x_1","callId":"call_1","name":"files.read",`+
			`"args":"{\"path\":\"/etc/nginx/nginx.conf\"}","text":"listen 80","status":"ok"}]}`)
	if status != http.StatusOK {
		t.Fatalf("save = %d body = %s", status, body)
	}
	conv := conversation(t, h, "sess_think")
	msgs := historyMessages(conv.Items, 48, 64<<10)
	var call *client.Message
	for i := range msgs {
		if len(msgs[i].ToolCalls) > 0 {
			call = &msgs[i]
		}
	}
	if call == nil {
		t.Fatalf("the rebuilt history has no tool call: %+v", msgs)
	}
	if call.ReasoningContent != "先看配置" {
		t.Fatalf("the thinking was lost by the browser's save: %+v", conv.Items)
	}
}
