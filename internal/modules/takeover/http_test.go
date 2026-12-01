package takeover

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"saopanel/internal/core/approval"
	"saopanel/internal/core/registry"
	"saopanel/pkg/protocol"
)

type fakeTakeoverAgent struct {
	tool   string
	args   json.RawMessage
	result any
	err    error
}

func (f *fakeTakeoverAgent) Call(_ context.Context, name string, args json.RawMessage) (string, json.RawMessage, error) {
	f.tool, f.args = name, append(json.RawMessage(nil), args...)
	if f.err != nil {
		return "node-1", nil, f.err
	}
	raw, err := json.Marshal(f.result)
	return "node-1", raw, err
}

func takeoverRequest(method, path, body string, admin bool) *http.Request {
	var req *http.Request
	if body == "" {
		req = httptest.NewRequest(method, path, nil)
	} else {
		req = httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
	}
	if admin {
		req = req.WithContext(approval.WithRole(req.Context(), "admin"))
	}
	return req
}

func serveTakeover(m *Module, req *http.Request) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	m.HTTP().ServeHTTP(rec, req)
	return rec
}

// The takeover page is a real route: the sidebar reads Path and Component
// from the registry, so an empty component would leave a placeholder page.
func TestTakeoverRegistersRoute(t *testing.T) {
	m := New()
	routes := m.Routes()
	if len(routes) != 1 || routes[0].Path != "/takeover" || routes[0].Component != "takeover" ||
		routes[0].Kind != registry.RouteBuiltin || routes[0].Title != "接管" {
		t.Fatalf("routes = %+v", routes)
	}
	reg := registry.New()
	if err := reg.Register(m); err != nil {
		t.Fatal(err)
	}
	var menu *registry.Menu
	for _, item := range reg.AllMenus() {
		if item.Name == Name {
			copied := item
			menu = &copied
		}
	}
	if menu == nil {
		t.Fatal("takeover is not in the menu roster")
	}
	if menu.Path != "/takeover" || menu.Component != "takeover" || menu.Title != "接管" || !menu.Enabled {
		t.Fatalf("menu = %+v", menu)
	}
	if _, ok := reg.HTTPHandlers()[Name]; !ok {
		t.Fatal("the takeover API handler was not registered")
	}
}

func TestTakeoverHTTPRequiresAdmin(t *testing.T) {
	m := New()
	for _, tc := range []struct{ method, path, body string }{
		{http.MethodGet, "/runtimes", ""},
		{http.MethodGet, "/nginx", ""},
		{http.MethodPost, "/nginx?dry_run=1", ""},
		{http.MethodPost, "/nginx", `{"plan_token":"x","confirm":"host"}`},
	} {
		rec := serveTakeover(m, takeoverRequest(tc.method, tc.path, tc.body, false))
		if rec.Code != http.StatusForbidden ||
			!strings.Contains(rec.Body.String(), protocol.CodeTakeoverAdminRequired) {
			t.Fatalf("%s %s = %d %s", tc.method, tc.path, rec.Code, rec.Body.String())
		}
	}
}

func TestTakeoverRuntimeDetectHTTP(t *testing.T) {
	agent := &fakeTakeoverAgent{result: protocol.RuntimeDetectResult{
		Systemd: false, SystemdCode: protocol.CodeSystemdUnavailable,
		Runtimes: []protocol.RuntimeStatus{{Name: "nginx", Available: true, Version: "nginx/1.24"}},
	}}
	m := New()
	m.SetAgent(agent)
	rec := serveTakeover(m, takeoverRequest(http.MethodGet, "/runtimes", "", true))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), protocol.CodeSystemdUnavailable) {
		t.Fatalf("runtimes = %d %s", rec.Code, rec.Body.String())
	}
	if agent.tool != protocol.RuntimeDetectTool {
		t.Fatalf("tool = %q", agent.tool)
	}
}

func TestTakeoverNginxDryRunAndApplyHTTP(t *testing.T) {
	agent := &fakeTakeoverAgent{result: protocol.NginxAdoptResult{
		Hostname: "test-host", State: "pending", Changed: true, PlanToken: "aabb",
	}}
	m := New()
	m.SetAgent(agent)
	rec := serveTakeover(m, takeoverRequest(http.MethodGet, "/nginx", "", true))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET nginx = %d %s", rec.Code, rec.Body.String())
	}
	var preview protocol.NginxAdoptRequest
	if err := json.Unmarshal(agent.args, &preview); err != nil || !preview.DryRun {
		t.Fatalf("GET nginx args = %s err=%v", agent.args, err)
	}
	rec = serveTakeover(m, takeoverRequest(http.MethodPost, "/nginx?dry_run=1", "", true))
	if rec.Code != http.StatusOK {
		t.Fatalf("dry-run = %d %s", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(agent.args, &preview); err != nil || !preview.DryRun {
		t.Fatalf("POST dry-run args = %s err=%v", agent.args, err)
	}
	rec = serveTakeover(m, takeoverRequest(http.MethodPost, "/nginx",
		`{"plan_token":"aabb","confirm":"test-host"}`, true))
	if rec.Code != http.StatusOK {
		t.Fatalf("apply = %d %s", rec.Code, rec.Body.String())
	}
	var req protocol.NginxAdoptRequest
	if err := json.Unmarshal(agent.args, &req); err != nil {
		t.Fatal(err)
	}
	if req.DryRun || req.PlanToken != "aabb" || req.Confirm != "test-host" {
		t.Fatalf("apply args = %+v", req)
	}
}

func TestTakeoverNginxRequestValidation(t *testing.T) {
	agent := &fakeTakeoverAgent{result: protocol.NginxAdoptResult{Hostname: "test-host"}}
	m := New()
	m.SetAgent(agent)
	for _, tc := range []struct{ path, body string }{
		{"/nginx?dry_run=maybe", ""},
		{"/nginx", `{}`},
		{"/nginx", `{"plan_token":"x","confirm":"host","shell":"sh"}`},
		{"/nginx", `{"plan_token":"x"}`},
	} {
		rec := serveTakeover(m, takeoverRequest(http.MethodPost, tc.path, tc.body, true))
		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("%s %s = %d %s", tc.path, tc.body, rec.Code, rec.Body.String())
		}
	}
}

func TestTakeoverAgentErrorsAndMissingAgent(t *testing.T) {
	cases := map[string]int{
		protocol.CodeNginxBusy:              http.StatusConflict,
		protocol.CodeTakeoverPlanInvalid:    http.StatusConflict,
		protocol.CodeTakeoverConfirmInvalid: http.StatusUnprocessableEntity,
		protocol.CodeNginxUnavailable:       http.StatusServiceUnavailable,
		protocol.CodeTakeoverNotRoot:        http.StatusServiceUnavailable,
		protocol.CodeNginxTestFailed:        http.StatusBadGateway,
		protocol.CodeNginxRollbackFailed:    http.StatusBadGateway,
	}
	for code, status := range cases {
		m := New()
		m.SetAgent(&fakeTakeoverAgent{err: &agentError{code: code}})
		rec := serveTakeover(m, takeoverRequest(http.MethodGet, "/nginx", "", true))
		if rec.Code != status || !strings.Contains(rec.Body.String(), code) {
			t.Fatalf("%s = %d %s", code, rec.Code, rec.Body.String())
		}
	}
	for _, tc := range []struct{ method, path, body string }{
		{http.MethodGet, "/runtimes", ""},
		{http.MethodGet, "/nginx", ""},
		{http.MethodPost, "/nginx?dry_run=1", ""},
		{http.MethodPost, "/nginx", `{"plan_token":"x","confirm":"host"}`},
	} {
		m := New()
		rec := serveTakeover(m, takeoverRequest(tc.method, tc.path, tc.body, true))
		if rec.Code != http.StatusServiceUnavailable ||
			!strings.Contains(rec.Body.String(), protocol.CodeTakeoverAgentUnavailable) {
			t.Fatalf("missing agent %s %s = %d %s", tc.method, tc.path, rec.Code, rec.Body.String())
		}
	}
}

type agentError struct{ code string }

func (e *agentError) Error() string { return "agent failed" }
func (e *agentError) Code() string  { return e.code }
