package mcp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	aitools "saopanel/internal/ai/tools"
	"saopanel/internal/core/approval"
	"saopanel/internal/core/invoke"
	"saopanel/internal/core/registry"
	"saopanel/internal/core/store"
	"saopanel/internal/store/writer"
	"saopanel/pkg/tool"
)

type demoModule struct {
	wrote     int
	destroyed int
}

func (*demoModule) Name() string                      { return "demo" }
func (*demoModule) Meta() registry.Meta               { return registry.Meta{Title: "Demo"} }
func (*demoModule) Depends() []string                 { return nil }
func (*demoModule) Register(*registry.Registry) error { return nil }
func (*demoModule) Start(context.Context) error       { return nil }
func (*demoModule) Stop(context.Context) error        { return nil }
func (m *demoModule) Tools() []tool.Tool {
	return []tool.Tool{
		{Name: "demo.read", Risk: tool.RiskRead,
			Call: func(context.Context, json.RawMessage) (any, error) {
				return map[string]any{"ok": true}, nil
			}},
		{Name: "demo.write", Risk: tool.RiskWrite,
			Call: func(context.Context, json.RawMessage) (any, error) {
				m.wrote++
				return map[string]any{"wrote": true}, nil
			}},
		{Name: "demo.destroy", Risk: tool.RiskDestructive,
			Call: func(context.Context, json.RawMessage) (any, error) {
				m.destroyed++
				return map[string]any{"destroyed": true}, nil
			}},
	}
}

func testServer(t *testing.T) (*Server, *demoModule, *approval.Service) {
	t.Helper()
	ctx := context.Background()
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "mcp.db"))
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
	reg := registry.New()
	mod := &demoModule{}
	if err := reg.Register(mod); err != nil {
		t.Fatal(err)
	}
	appr, err := approval.New(approval.Options{DB: db.SQL(), Writer: w})
	if err != nil {
		t.Fatal(err)
	}
	srv := &Server{
		Registry: reg, Approvals: appr,
		Dispatcher: invoke.NewDispatcher(reg, nil, appr, nil),
		Tools: func() ([]aitools.Tool, error) {
			return aitools.List(reg, nil)
		},
	}
	return srv, mod, appr
}

func post(t *testing.T, h http.Handler, body string) (int, map[string]any, string) {
	return postAs(t, h, body, approval.Principal{Actor: "alice", Role: "admin"})
}

func postAs(t *testing.T, h http.Handler, body string,
	p approval.Principal) (int, map[string]any, string) {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(body))
	if p.Actor != "" || p.Role != "" {
		req = req.WithContext(approval.WithPrincipal(req.Context(), p))
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	raw := rec.Body.String()
	var out map[string]any
	_ = json.Unmarshal([]byte(raw), &out)
	return rec.Code, out, raw
}

func TestInitializeAndToolsList(t *testing.T) {
	srv, _, _ := testServer(t)
	status, out, raw := post(t, srv, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`)
	if status != 200 || out["result"] == nil || !strings.Contains(raw, "protocolVersion") {
		t.Fatalf("initialize = %d %s", status, raw)
	}
	status, out, raw = post(t, srv, `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`)
	if status != 200 || !strings.Contains(raw, "demo.read") || !strings.Contains(raw, "demo.write") {
		t.Fatalf("tools/list = %d %s", status, raw)
	}
}

func TestReadRunsAndWriteReturnsApproval(t *testing.T) {
	srv, mod, appr := testServer(t)
	status, _, raw := post(t, srv, `{"jsonrpc":"2.0","id":3,"method":"tools/call",
		"params":{"name":"demo.read","arguments":{}}}`)
	if status != 200 || !strings.Contains(raw, `\"ok\":true`) {
		t.Fatalf("read = %d %s", status, raw)
	}

	args := `{"value":"x"}`
	status, out, raw := post(t, srv,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"demo.write","arguments":`+args+`}}`)
	if status != http.StatusAccepted {
		t.Fatalf("write status = %d %s", status, raw)
	}
	result, _ := out["result"].(map[string]any)
	id, _ := result["approval_id"].(string)
	if id == "" {
		t.Fatalf("write approval = %s", raw)
	}
	// The session actor owns the approval it just minted: this is the ordinary
	// admin flow D1 must keep working (202 now, 200 after approval).
	list, err := appr.List(context.Background(), 10)
	if err != nil || len(list) != 1 || list[0].Actor != "alice" {
		t.Fatalf("admin session approval = %+v err=%v", list, err)
	}
	status, _, raw = post(t, srv,
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"demo.write","arguments":`+
			args+`,"approval":"`+id+`"}}`)
	if status != http.StatusAccepted || !strings.Contains(raw, `"pending"`) {
		t.Fatalf("pending retry = %d %s", status, raw)
	}
	if _, err := appr.Approve(context.Background(), id, "admin"); err != nil {
		t.Fatal(err)
	}
	status, _, raw = post(t, srv,
		`{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"demo.write","arguments":`+
			args+`,"approval":"`+id+`"}}`)
	if status != 200 || mod.wrote != 1 || !strings.Contains(raw, `\"wrote\":true`) {
		t.Fatalf("approved write = %d wrote=%d %s", status, mod.wrote, raw)
	}
}

func TestViewerKeyReadsButCannotWrite(t *testing.T) {
	srv, mod, appr := testServer(t)
	viewer := approval.Principal{Actor: "key:viewer", Role: "viewer", APIKey: true}

	status, _, raw := postAs(t, srv, `{"jsonrpc":"2.0","id":0,"method":"tools/list"}`, viewer)
	if status != http.StatusOK || !strings.Contains(raw, "demo.read") ||
		strings.Contains(raw, "demo.write") || strings.Contains(raw, "demo.destroy") {
		t.Fatalf("viewer tools/list = %d %s", status, raw)
	}

	status, _, raw = postAs(t, srv, `{"jsonrpc":"2.0","id":1,"method":"tools/call",
		"params":{"name":"demo.read","arguments":{}}}`, viewer)
	if status != http.StatusOK || !strings.Contains(raw, `\"ok\":true`) {
		t.Fatalf("viewer read = %d %s", status, raw)
	}
	status, out, raw := postAs(t, srv, `{"jsonrpc":"2.0","id":2,"method":"tools/call",
		"params":{"name":"demo.write","arguments":{"value":"x"}}}`, viewer)
	if status != http.StatusForbidden {
		t.Fatalf("viewer write = %d %s", status, raw)
	}
	if code, _ := out["result"].(map[string]any)["code"].(string); code != "permission_denied" {
		t.Fatalf("viewer write code = %v body=%s", out, raw)
	}
	if mod.wrote != 0 {
		t.Fatalf("viewer write executed: %d", mod.wrote)
	}
	list, err := appr.List(context.Background(), 10)
	if err != nil || len(list) != 0 {
		t.Fatalf("viewer minted approvals = %d err=%v", len(list), err)
	}
}
