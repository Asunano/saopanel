package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	aihist "saopanel/internal/ai/history"
	"saopanel/internal/ai/skills"
	aitools "saopanel/internal/ai/tools"
	"saopanel/internal/core/approval"
	"saopanel/internal/core/registry"
	"saopanel/pkg/tool"
)

func newA4Module(t *testing.T) (*Module, *registry.Registry) {
	t.Helper()
	db, w := openHarnessStore(t, t.TempDir())
	hist, err := aihist.New(aihist.Options{DB: db.SQL(), Writer: w})
	if err != nil {
		t.Fatal(err)
	}
	m := New(Deps{History: hist})
	reg := registry.New()
	if err := m.Register(reg); err != nil {
		t.Fatal(err)
	}
	return m, reg
}

func callJSON(t *testing.T, h http.Handler, method, path, body string) (int, map[string]any) {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	raw, _ := io.ReadAll(rec.Result().Body)
	var out map[string]any
	_ = json.Unmarshal(raw, &out)
	return rec.Code, out
}

func TestA4MemoryToolsAndSkills(t *testing.T) {
	m, reg := newA4Module(t)
	if _, _, ok := reg.FindTool("docs.write"); !ok {
		t.Fatal("docs.write not registered")
	}
	_, toolDef, ok := reg.FindTool("plan.update")
	if !ok || toolDef.Risk != tool.RiskWrite {
		t.Fatalf("plan.update risk = %s", toolDef.Risk)
	}
	h := m.HTTP()
	// deploy and backup are prompt-only after P7: neither owns a panel tool, so
	// switching them on or off must not change the visible list.
	if got := m.toolFilter([]aitools.Tool{{Name: "docker.ps"}}); len(got) != 1 {
		t.Fatalf("a tool no scenario owns was hidden: %+v", got)
	}
	if got := m.toolFilter([]aitools.Tool{{Name: "monitor.history"}}); len(got) != 1 {
		t.Fatalf("diagnose tool hidden while diagnose is on: %+v", got)
	}

	status, out := callJSON(t, h, http.MethodPost, "/docs",
		`{"title":"升级站点","goal":"验证 PHP 8.3","status":"active"}`)
	if status != http.StatusCreated {
		t.Fatalf("create = %d %v", status, out)
	}
	doc, _ := out["document"].(map[string]any)
	id, _ := doc["id"].(string)
	if id == "" {
		t.Fatalf("created doc = %v", out)
	}
	status, out = callJSON(t, h, http.MethodPatch, "/docs/"+id,
		`{"status":"blocked","blockers":"等待窗口"}`)
	if status != http.StatusOK || out["document"] == nil {
		t.Fatalf("patch = %d %v", status, out)
	}

	status, out = callJSON(t, h, http.MethodGet, "/skills", "")
	if status != http.StatusOK {
		t.Fatalf("skills = %d %v", status, out)
	}
	list, _ := out["skills"].([]any)
	if len(list) != len(skills.Definitions()) {
		t.Fatalf("skills count = %d", len(list))
	}
	assertSkillToolNames(t, list)
	status, out = callJSON(t, h, http.MethodPut, "/skills",
		`{"skills":[{"id":"diagnose","enabled":false}]}`)
	if status != http.StatusOK {
		t.Fatalf("skills put = %d %v", status, out)
	}
	if got := m.toolFilter([]aitools.Tool{{Name: "monitor.history"}}); len(got) != 0 {
		t.Fatalf("diagnose tool visible while diagnose is off: %+v", got)
	}
}

// assertSkillToolNames checks that the page shows concrete tool names, not
// globs: an operator must be able to see which permissions a scenario needs.
func assertSkillToolNames(t *testing.T, list []any) {
	t.Helper()
	tools := map[string]bool{}
	for _, entry := range list {
		skill, _ := entry.(map[string]any)
		names, _ := skill["tools"].([]any)
		for _, name := range names {
			tools[fmt.Sprint(name)] = true
		}
	}
	for _, want := range []string{"site.create", "files.extract", "database.backup"} {
		if !tools[want] {
			t.Fatalf("skills page does not list %s: %v", want, tools)
		}
	}
}

func TestA4StatsAutomationAndMCP(t *testing.T) {
	m, _ := newA4Module(t)
	h := m.HTTP()
	status, out := callJSON(t, h, http.MethodGet, "/stats?range=24h", "")
	if status != http.StatusOK {
		t.Fatalf("stats = %d %v", status, out)
	}
	status, out = callJSON(t, h, http.MethodGet, "/automation", "")
	if status != http.StatusOK {
		t.Fatalf("automation get = %d %v", status, out)
	}
	status, out = callJSON(t, h, http.MethodPut, "/automation",
		`{"enabled":true,"hour":9,"minute":0,"channel_ids":[]}`)
	if status != http.StatusOK {
		t.Fatalf("automation put = %d %v", status, out)
	}
	status, out = callJSON(t, h, http.MethodPost, "/automation/run", "")
	if status != http.StatusOK || out["doc_id"] == "" {
		t.Fatalf("automation run = %d %v", status, out)
	}

	status, out = callJSON(t, h, http.MethodPost, "/mcp",
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`)
	if status != http.StatusOK || out["result"] == nil {
		t.Fatalf("mcp = %d %v", status, out)
	}
}

func TestA4StoreAdminGate(t *testing.T) {
	m, _ := newA4Module(t)
	req := httptest.NewRequest(http.MethodGet, "/docs", nil)
	ctx := approvalRole(req.Context(), "viewer")
	req = req.WithContext(ctx)
	rec := httptest.NewRecorder()
	m.HTTP().ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("viewer status = %d", rec.Code)
	}
}

func approvalRole(ctx context.Context, role string) context.Context {
	return approval.WithRole(ctx, role)
}
