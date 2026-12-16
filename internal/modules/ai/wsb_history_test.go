package ai

// The rebuilt history: what the model sees after a session is rebuilt from the
// durable transcript store.

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	aihist "saopanel/internal/ai/history"
	ailp "saopanel/internal/ai/loop"
	"saopanel/internal/ai/provider"
	"saopanel/internal/core/approval"
	"saopanel/internal/core/invoke"
	"saopanel/internal/core/policy"
	"saopanel/internal/core/registry"
	"saopanel/internal/core/sse"
)

// newHistoryHarness is newHarness with the durable transcript store wired, so a
// test can assert what the model sees after a session is rebuilt.
func newHistoryHarness(t *testing.T, model *fakeModel) (*harness, *aihist.Store) {
	t.Helper()
	dir := t.TempDir()
	db, w := openHarnessStore(t, dir)
	ctx := context.Background()

	reg := registry.New()
	mod := &writeModule{path: dir + "/demo.txt"}
	if err := reg.Register(mod); err != nil {
		t.Fatalf("register: %v", err)
	}
	pol := policy.New(policy.Options{Extra: []policy.Grant{
		{Path: dir, Mode: "rw", Zone: string(policy.ZoneManaged), Source: "user"},
	}})
	appr, err := approval.New(approval.Options{DB: db.SQL(), Writer: w})
	if err != nil {
		t.Fatalf("approval.New: %v", err)
	}
	prov, err := provider.New(provider.Options{DB: db.SQL(), Writer: w,
		KeyPath: filepath.Join(dir, "ai", "master.key")})
	if err != nil {
		t.Fatalf("provider.New: %v", err)
	}
	if _, err := prov.Save(ctx, provider.Save{
		Kind: provider.KindOpenAI, BaseURL: model.URL + "/v1", Model: "fake", Key: testKey,
	}); err != nil {
		t.Fatalf("provider.Save: %v", err)
	}
	hist, err := aihist.New(aihist.Options{DB: db.SQL(), Writer: w})
	if err != nil {
		t.Fatalf("history.New: %v", err)
	}
	st := ailp.NewStore(ailp.DefaultTTL)
	runner, err := ailp.New(ailp.Options{
		Providers: prov, Registry: reg, Policy: pol,
		Invoker:   invoke.NewDispatcher(reg, slog.Default(), appr, pol),
		Approvals: appr, Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Store: st, Limits: ailp.DefaultLimits(),
	})
	if err != nil {
		t.Fatalf("loop.New: %v", err)
	}
	logs := &bytes.Buffer{}
	m := New(Deps{Providers: prov, History: hist, Policy: pol, Streams: sse.NewHub(),
		Logger: slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})),
		Loop:   runner})
	h := &harness{module: m, model: model, mod: mod, prov: prov, store: st, logs: logs, dir: dir}
	h.srv = httptest.NewServer(m.HTTP())
	t.Cleanup(h.srv.Close)
	return h, hist
}

// TestChatRebuildsToolHistoryFromServerTranscript is T-2: the rebuilt session
// must show the model the tool exchange it already ran, and the draft must keep
// the stored tool card.
func TestChatRebuildsToolHistoryFromServerTranscript(t *testing.T) {
	model := newModel(t, text("根据记录，80 端口是 nginx"))
	h, hist := newHistoryHarness(t, model)
	ctx := context.Background()
	seed := aihist.Conversation{
		Summary: aihist.Summary{ID: "sess_hist", Title: "巡检", Model: "claude-x", Provider: "p1"},
		Items: []aihist.Item{
			{ID: 1, Role: "user", Text: "检查 nginx"},
			{ID: 2, Role: "tool", CardID: "card_ab12cd34_1", CallID: "call_1", Name: "files.read",
				Args: `{"path":"/etc/nginx/nginx.conf"}`, Text: "listen 80", Status: "ok"},
			{ID: 3, Role: "assistant", Text: "80 端口是 nginx"},
		},
	}
	if err := hist.Save(ctx, seed); err != nil {
		t.Fatal(err)
	}

	evs, _ := chatEvents(t, h, "sess_hist", "继续")
	if e := eventCount(evs, "error"); e != 0 {
		t.Fatalf("turn produced %d errors: %s", e, h.logs.String())
	}

	req := model.lastBody()
	for _, want := range []string{`"tool_calls"`, `"tool_call_id":"call_1"`,
		`"file_read"`, "listen 80", "检查 nginx"} {
		if !strings.Contains(req, want) {
			t.Fatalf("rebuilt history is missing %q: %s", want, req)
		}
	}

	conv, err := hist.Get(ctx, "sess_hist")
	if err != nil {
		t.Fatal(err)
	}
	if len(conv.Items) != 5 {
		t.Fatalf("draft items = %d, want the stored three plus the new exchange: %+v",
			len(conv.Items), conv.Items)
	}
	if conv.Items[1].CardID != "card_ab12cd34_1" || conv.Items[1].Text != "listen 80" {
		t.Fatalf("the draft dropped the stored tool card: %+v", conv.Items[1])
	}
	if conv.Items[3].Role != "user" || conv.Items[3].Text != "继续" {
		t.Fatalf("new user bubble = %+v", conv.Items[3])
	}
	if conv.Model != "claude-x" || conv.Provider != "p1" {
		t.Fatalf("draft flush blanked model/provider: %q/%q", conv.Model, conv.Provider)
	}
}

// TestHistoryMessagesRebuildsToolCalls covers the pure rebuild: finished cards
// become an assistant tool_calls message plus tool results, unfinished ones are
// skipped, and the budget keeps the newest groups.
func TestHistoryMessagesRebuildsToolCalls(t *testing.T) {
	items := []aihist.Item{
		{ID: 1, Role: "user", Text: "q1"},
		{ID: 2, Role: "tool", CardID: "c1", CallID: "call_1", Name: "files.read",
			Args: `{"path":"x"}`, Text: "r1", Status: "ok"},
		{ID: 3, Role: "assistant", Text: "a1"},
		{ID: 4, Role: "tool", CardID: "c2", CallID: "call_2", Name: "files.read",
			Args: `{"path":"y"}`, Text: "", Status: "running"},
		{ID: 5, Role: "user", Text: "q2"},
	}
	msgs := historyMessages(items, 48, 64<<10)
	if len(msgs) != 5 {
		t.Fatalf("messages = %d, want q1 + tool exchange + a1 + q2: %+v", len(msgs), msgs)
	}
	if msgs[1].Role != "assistant" || len(msgs[1].ToolCalls) != 1 {
		t.Fatalf("tool exchange missing: %+v", msgs[1])
	}
	if got := msgs[1].ToolCalls[0]; got.ID != "call_1" || got.Function.Name != "files_read" ||
		got.Function.Arguments != `{"path":"x"}` {
		t.Fatalf("tool call = %+v", got)
	}
	if msgs[2].Role != "tool" || msgs[2].ToolCallID != "call_1" ||
		!strings.Contains(msgs[2].Content, "r1") {
		t.Fatalf("tool result = %+v", msgs[2])
	}
	for _, m := range msgs {
		if m.ToolCallID == "call_2" {
			t.Fatal("an unfinished card was replayed as a tool result")
		}
	}
	if trimmed := historyMessages(items, 2, 64<<10); len(trimmed) != 2 ||
		trimmed[0].Content != "a1" || trimmed[1].Content != "q2" {
		t.Fatalf("message budget ignored: %+v", trimmed)
	}
	if trimmed := historyMessages(items, 48, 3); len(trimmed) != 1 || trimmed[0].Content != "q2" {
		t.Fatalf("character budget ignored: %+v", trimmed)
	}
	// A truncated preview is not JSON, so it is echoed as an empty object.
	broken := historyMessages([]aihist.Item{{ID: 1, Role: "tool", CardID: "c", CallID: "call_9",
		Name: "files.read", Args: `{"path":"/tmp/…`, ArgsTruncated: true, Text: "x", Status: "ok"}}, 8, 1<<10)
	if got := broken[0].ToolCalls[0].Function.Arguments; got != "{}" {
		t.Fatalf("truncated args echoed as %q", got)
	}
}
