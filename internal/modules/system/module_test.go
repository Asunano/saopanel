package system

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"saopanel/internal/core/approval"
	"saopanel/pkg/protocol"
	"saopanel/pkg/tool"
)

type fakeCaller struct {
	tool   string
	args   json.RawMessage
	result any
	err    error
	calls  int
}

func (f *fakeCaller) Call(_ context.Context, name string, args json.RawMessage) (string, json.RawMessage, error) {
	f.calls++
	f.tool, f.args = name, args
	if f.err != nil {
		return "node", nil, f.err
	}
	raw, err := json.Marshal(f.result)
	return "node", raw, err
}

func adminRequest(method, target string, body string) *http.Request {
	var r *http.Request
	if body == "" {
		r = httptest.NewRequest(method, target, nil)
	} else {
		r = httptest.NewRequest(method, target, strings.NewReader(body))
	}
	ctx := approval.WithRole(r.Context(), "admin")
	return r.WithContext(ctx)
}

func TestToolsContract(t *testing.T) {
	m := New()
	tools := m.Tools()
	want := map[string]tool.Risk{
		"system.info":         tool.RiskRead,
		"system.services":     tool.RiskRead,
		"system.service":      tool.RiskWrite,
		"system.processes":    tool.RiskRead,
		"system.process_kill": tool.RiskDestructive,
	}
	if len(tools) != len(want) {
		t.Fatalf("tools = %d", len(tools))
	}
	for _, tl := range tools {
		if want[tl.Name] != tl.Risk {
			t.Fatalf("%s risk = %v", tl.Name, tl.Risk)
		}
	}
}

func TestServicesHTTPCallsFixedAgentTool(t *testing.T) {
	fake := &fakeCaller{result: protocol.SystemServicesResult{
		Services: []protocol.SystemService{{Name: "nginx.service", Active: "active"}},
		Count:    1, Total: 1, Systemd: true,
	}}
	m := New()
	m.SetAgent(fake)
	rec := httptest.NewRecorder()
	m.HTTP().ServeHTTP(rec, adminRequest(http.MethodGet, "/services?state=active&limit=50", ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	if fake.tool != protocol.SystemServicesTool || fake.calls != 1 {
		t.Fatalf("tool = %q calls=%d", fake.tool, fake.calls)
	}
	var got protocol.SystemServicesResult
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || got.Count != 1 {
		t.Fatalf("body = %s err=%v", rec.Body.String(), err)
	}
}

func TestPanelUnitRequiresTypedConfirm(t *testing.T) {
	fake := &fakeCaller{}
	m := New()
	m.SetAgent(fake)
	rec := httptest.NewRecorder()
	m.HTTP().ServeHTTP(rec, adminRequest(http.MethodPost, "/services/saopanel.service/restart", ""))
	if rec.Code != http.StatusUnprocessableEntity ||
		!strings.Contains(rec.Body.String(), protocol.CodeUnitConfirm) {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	if fake.calls != 0 {
		t.Fatal("agent was called without confirmation")
	}
}

func TestServiceActionForwardsConfirm(t *testing.T) {
	fake := &fakeCaller{result: protocol.SystemServiceResult{
		Unit: "saopanel.service", Action: "restart", OK: true,
	}}
	m := New()
	m.SetAgent(fake)
	rec := httptest.NewRecorder()
	req := adminRequest(http.MethodPost, "/services/saopanel.service/restart",
		`{"confirm":"saopanel.service"}`)
	m.HTTP().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	var reqBody protocol.SystemServiceRequest
	if err := json.Unmarshal(fake.args, &reqBody); err != nil {
		t.Fatal(err)
	}
	if reqBody.Confirm != "saopanel.service" || fake.tool != protocol.SystemServiceTool {
		t.Fatalf("args = %+v tool=%s", reqBody, fake.tool)
	}
}

func TestProcessKillRequiresMatchingConfirm(t *testing.T) {
	fake := &fakeCaller{}
	m := New()
	m.SetAgent(fake)
	rec := httptest.NewRecorder()
	m.HTTP().ServeHTTP(rec, adminRequest(http.MethodDelete, "/processes/42?confirm=41", ""))
	if rec.Code != http.StatusUnprocessableEntity ||
		!strings.Contains(rec.Body.String(), protocol.CodeProcessConfirm) {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	if fake.calls != 0 {
		t.Fatal("agent was called with a bad confirmation")
	}
}

func TestProcessKillForwards(t *testing.T) {
	fake := &fakeCaller{result: protocol.SystemProcessKillResult{
		PID: 42, Signal: "SIGTERM", Terminated: true,
	}}
	m := New()
	m.SetAgent(fake)
	rec := httptest.NewRecorder()
	m.HTTP().ServeHTTP(rec, adminRequest(http.MethodDelete, "/processes/42?confirm=42", ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	var got protocol.SystemProcessKillResult
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || !got.Terminated {
		t.Fatalf("body = %s err=%v", rec.Body.String(), err)
	}
}

func TestNonAdminCannotCallManagement(t *testing.T) {
	fake := &fakeCaller{}
	m := New()
	m.SetAgent(fake)
	req := httptest.NewRequest(http.MethodGet, "/services", nil)
	req = req.WithContext(approval.WithRole(req.Context(), "viewer"))
	rec := httptest.NewRecorder()
	m.HTTP().ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden || fake.calls != 0 {
		t.Fatalf("status = %d calls=%d", rec.Code, fake.calls)
	}
}
