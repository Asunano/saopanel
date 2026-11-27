package ai

// A test harness that is the real thing in miniature: SQLite, the single
// writer, the approval service, the invoke dispatcher and the loop. Only the
// model is fake, because streaming parsing is tested in internal/ai/client.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"saopanel/internal/ai/loop"
	"saopanel/internal/ai/provider"
	"saopanel/internal/core/approval"
	"saopanel/internal/core/invoke"
	"saopanel/internal/core/policy"
	"saopanel/internal/core/registry"
	"saopanel/internal/core/sse"
	"saopanel/internal/core/store"
	"saopanel/internal/store/writer"
	"saopanel/pkg/tool"
)

const testKey = "sk-live-ABCDEFGHIJKLMNOP5678"

// fakeModel is a scripted upstream: each request pops the next response, and
// the last one repeats.
type fakeModel struct {
	*httptest.Server
	mu       sync.Mutex
	script   []string
	hits     int
	bodies   []string
	requests []map[string]any
	// failFrom makes every hit at or after this index return HTTP 500; zero
	// keeps the scripted SSE behaviour.
	failFrom int
}

func newModel(t *testing.T, script ...string) *fakeModel {
	t.Helper()
	f := &fakeModel{script: script}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		idx := f.hits
		f.hits++
		f.bodies = append(f.bodies, string(body))
		var parsed map[string]any
		_ = json.Unmarshal(body, &parsed)
		f.requests = append(f.requests, parsed)
		reply := f.script[len(f.script)-1]
		if idx < len(f.script) {
			reply = f.script[idx]
		}
		f.mu.Unlock()
		if f.failFrom > 0 && idx >= f.failFrom {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, reply)
	}))
	t.Cleanup(f.Close)
	return f
}

func (f *fakeModel) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.hits
}

func (f *fakeModel) lastBody() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.bodies) == 0 {
		return ""
	}
	return f.bodies[len(f.bodies)-1]
}

// text frames a plain answer.
func text(s string) string {
	return fmt.Sprintf("data: {\"choices\":[{\"delta\":{\"content\":%q}}]}\n\n"+
		"data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":10,\"completion_tokens\":2,\"total_tokens\":12}}\n\n"+
		"data: [DONE]\n\n", s)
}

// toolCall frames one function call.
func toolCall(id, name, args string) string {
	return fmt.Sprintf("data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":%q,"+
		"\"function\":{\"name\":%q,\"arguments\":%q}}]}}]}\n\n"+
		"data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"tool_calls\"}]}\n\n"+
		"data: [DONE]\n\n", id, name, args)
}

func multiRead(idPrefix string, n int) string {
	return multiToolCall("file.read", `{"path":"x"}`, idPrefix, n)
}

// multiToolCall scripts one assistant response with n calls of the same tool.
func multiToolCall(name, args, idPrefix string, n int) string {
	var b strings.Builder
	for i := 0; i < n; i++ {
		fmt.Fprintf(&b, `data: {"choices":[{"delta":{"tool_calls":[{"index":%d,"id":"%s%d",`+
			`"function":{"name":%q,"arguments":%q}}]}}]}`+"\n\n", i, idPrefix, i, name, args)
	}
	b.WriteString(`data: {"choices":[{"delta":{},"finish_reason":"tool_calls"}]}` + "\n\n")
	b.WriteString("data: [DONE]\n\n")
	return b.String()
}

// writeModule is a stand-in for the file module: one read tool, one write tool
// that really appends to a file, and a declared managed ring.
type writeModule struct {
	path string
	ran  int
}

func (m *writeModule) Name() string                      { return "file" }
func (m *writeModule) Meta() registry.Meta               { return registry.Meta{Title: "文件"} }
func (m *writeModule) Depends() []string                 { return nil }
func (m *writeModule) Register(*registry.Registry) error { return nil }
func (m *writeModule) Start(context.Context) error       { return nil }
func (m *writeModule) Stop(context.Context) error        { return nil }
func (m *writeModule) Resources() tool.Resources {
	return tool.Resources{Roots: []string{policy.PlaceholderManaged}}
}

func (m *writeModule) Tools() []tool.Tool {
	return []tool.Tool{
		{Name: "file.read", Title: "读文件", Desc: "读取文件内容", Risk: tool.RiskRead,
			PathParams: []string{"path"}, Schema: json.RawMessage(`{"type":"object","required":["path"],"properties":{"path":{"type":"string"},"max_bytes":{"type":"integer"}}}`),
			Validate: func(json.RawMessage) error { return nil },
			Call: func(_ context.Context, raw json.RawMessage) (any, error) {
				return map[string]any{"path": m.path, "content": "old"}, nil
			}},
		{Name: "file.write", Title: "写文件", Desc: "写入文件内容", Risk: tool.RiskWrite,
			PathParams: []string{"path"}, Schema: json.RawMessage(`{"type":"object","required":["path","content"],"properties":{"path":{"type":"string"},"content":{"type":"string"}}}`),
			Validate: func(json.RawMessage) error { return nil },
			Call: func(_ context.Context, raw json.RawMessage) (any, error) {
				var a struct{ Path, Content string }
				_ = json.Unmarshal(raw, &a)
				m.ran++
				return map[string]any{"path": a.Path, "bytes": len(a.Content)}, nil
			}},
	}
}

type harness struct {
	module *Module
	model  *fakeModel
	mod    *writeModule
	prov   *provider.Service
	store  *loop.Store
	logs   *bytes.Buffer
	dir    string
	srv    *httptest.Server
	limits loop.Limits
}

func newHarness(t *testing.T, model *fakeModel, tweak func(*loop.Limits)) *harness {
	t.Helper()
	return newHarnessAt(t, t.TempDir(), model, tweak)
}

// newHarnessAt uses a caller-provided dir, so a test can script a path that
// points inside the sandbox it is about to assert on.
func newHarnessAt(t *testing.T, dir string, model *fakeModel, tweak func(*loop.Limits)) *harness {
	t.Helper()
	return newHarnessFull(t, dir, model, tweak, nil)
}

// openHarnessStore opens the harness database and its single writer, and stops
// both when the test ends. The handles stay valid until cleanup, so the approval
// and provider services below are built on the same database the test asserts on.
func openHarnessStore(t *testing.T, dir string) (*store.DB, *writer.Writer) {
	t.Helper()
	db, err := store.Open(context.Background(), dir+"/test.db")
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	w, err := writer.Open(db.SQL(), writer.Options{})
	if err != nil {
		t.Fatalf("writer.Open: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	w.Start(ctx)
	t.Cleanup(func() { cancel(); w.Close(); db.Close() })
	return db, w
}

// newHarnessFull lets a test wrap the approval service while keeping the real
// store, loop, policy and HTTP module in the path.
func newHarnessFull(t *testing.T, dir string, model *fakeModel, tweak func(*loop.Limits),
	wrap func(loop.Approvals) loop.Approvals) *harness {
	t.Helper()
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
	prov, err := provider.New(provider.Options{DB: db.SQL(), Writer: w, KeyPath: filepath.Join(dir, "ai", "master.key")})
	if err != nil {
		t.Fatalf("provider.New: %v", err)
	}
	if _, err := prov.Save(ctx, provider.Save{
		Kind: provider.KindOpenAI, BaseURL: model.URL + "/v1", Model: "fake", Key: testKey,
	}); err != nil {
		t.Fatalf("provider.Save: %v", err)
	}
	limits := loop.DefaultLimits()
	if tweak != nil {
		tweak(&limits)
	}
	st := loop.NewStore(loop.DefaultTTL)
	var approvals loop.Approvals = appr
	if wrap != nil {
		approvals = wrap(approvals)
	}
	runner, err := loop.New(loop.Options{
		Providers: prov, Registry: reg, Policy: pol,
		Invoker:   invoke.NewDispatcher(reg, slog.Default(), appr, pol),
		Approvals: approvals, Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Store: st, Limits: limits,
	})
	if err != nil {
		t.Fatalf("loop.New: %v", err)
	}
	logs := &bytes.Buffer{}
	m := New(Deps{Providers: prov, Policy: pol, Streams: sse.NewHub(),
		Logger: slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})),
		Loop:   runner})
	h := &harness{module: m, model: model, mod: mod, prov: prov, store: st, logs: logs, dir: dir, limits: limits}
	h.srv = httptest.NewServer(m.HTTP())
	t.Cleanup(h.srv.Close)
	return h
}

func (h *harness) post(t *testing.T, path, body string) (int, string) {
	t.Helper()
	resp, err := http.Post(h.srv.URL+path, "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatalf("post %s: %v", path, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	return resp.StatusCode, string(raw)
}

type event struct {
	Name string
	Data string
}

func events(t *testing.T, body string) []event {
	t.Helper()
	var out []event
	var name string
	for _, line := range strings.Split(body, "\n") {
		switch {
		case strings.HasPrefix(line, "event: "):
			name = strings.TrimPrefix(line, "event: ")
		case strings.HasPrefix(line, "data: "):
			out = append(out, event{Name: name, Data: strings.TrimPrefix(line, "data: ")})
		}
	}
	return out
}

func find(t *testing.T, evs []event, name string) event {
	t.Helper()
	for _, e := range evs {
		if e.Name == name {
			return e
		}
	}
	t.Fatalf("no %s event in %+v", name, evs)
	return event{}
}

func decodeInto(t *testing.T, ev event, dst any) {
	t.Helper()
	if err := json.Unmarshal([]byte(ev.Data), dst); err != nil {
		t.Fatalf("%s payload %q: %v", ev.Name, ev.Data, err)
	}
}

// newServerFor builds a bare module server (no loop, no database).
func newServerFor(t *testing.T, m *Module) *httptest.Server {
	t.Helper()
	// The streaming handlers need a hub; production always supplies one. Tests
	// that build a bare module get a real hub instead of a nil dereference.
	if m.deps.Streams == nil {
		m.deps.Streams = sse.NewHub()
	}
	srv := httptest.NewServer(m.HTTP())
	t.Cleanup(srv.Close)
	return srv
}

func postTo(t *testing.T, srv *httptest.Server, path, body string) (int, string) {
	t.Helper()
	resp, err := http.Post(srv.URL+path, "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatalf("post %s: %v", path, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(raw)
}
