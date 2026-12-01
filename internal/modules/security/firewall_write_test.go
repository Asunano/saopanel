package security

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"saopanel/internal/core/audit"
	"saopanel/internal/firewall"
	"saopanel/pkg/protocol"
)

func TestFirewallHTTPRequiresAdmin(t *testing.T) {
	m := testModule(t)
	cases := []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/firewall/rules"},
		{http.MethodPost, "/firewall/rules?dry_run=1"},
		{http.MethodGet, "/firewall/changes/" + testFirewallChangeID},
		{http.MethodPost, "/firewall/changes/" + testFirewallChangeID + "/undo"},
	}
	for _, tc := range cases {
		rec := httptest.NewRecorder()
		m.HTTP().ServeHTTP(rec, httptest.NewRequest(tc.method, tc.path, nil))
		if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), CodeAdminRequired) {
			t.Fatalf("%s %s = %d %s", tc.method, tc.path, rec.Code, rec.Body.String())
		}
	}
}

func TestFirewallHTTPInspect(t *testing.T) {
	m := testModule(t)
	agent := &fakeFirewallAgent{}
	m.SetAgent(agent)
	rec := httptest.NewRecorder()
	m.HTTP().ServeHTTP(rec, adminRequest(http.MethodGet, "/firewall/rules"))
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	var got protocol.FirewallResult
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if !got.Available || got.Hostname != "test-host" || got.Backend != "ufw" ||
		len(got.Rules) != 1 || got.Rules[0].ID != "abcdefabcdefabcd" {
		t.Fatalf("result = %+v", got)
	}
	if len(agent.requests) != 1 || agent.requests[0].Op != protocol.FirewallOpInspect {
		t.Fatalf("requests = %+v", agent.requests)
	}
}

func TestFirewallHTTPDryRunDoesNotNeedConfirm(t *testing.T) {
	m := testModule(t)
	agent := &fakeFirewallAgent{}
	m.SetAgent(agent)
	body := `{"action":"allow","proto":"tcp","port":443,"source":"any"}`
	rec := httptest.NewRecorder()
	m.HTTP().ServeHTTP(rec, postAdmin("/firewall/rules?dry_run=1", body))
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	var got protocol.FirewallResult
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Plan == nil || !firewall.ValidID(got.Plan.Rule.ID) || got.Plan.PlanToken == "" {
		t.Fatalf("plan = %+v", got.Plan)
	}
	if len(agent.requests) != 1 || agent.requests[0].Op != protocol.FirewallOpPlan {
		t.Fatalf("requests = %+v", agent.requests)
	}
	req := agent.requests[0]
	if req.Rule == nil || req.Rule.ID != got.Plan.Rule.ID ||
		len(req.GuardPorts) == 0 || req.GuardPorts[0] != 8080 {
		t.Fatalf("agent request = %+v", req)
	}
}

func TestFirewallHTTPScheduleRequiresTypedHostname(t *testing.T) {
	m := testModule(t)
	agent := &fakeFirewallAgent{}
	m.SetAgent(agent)
	token := firewallPreviewToken(t, m)
	body := `{"confirm":"wrong-host","plan_token":"` + token +
		`","action":"deny","proto":"udp","port":53,"source":"any"}`
	rec := httptest.NewRecorder()
	m.HTTP().ServeHTTP(rec, postAdmin("/firewall/rules", body))
	if rec.Code != http.StatusUnprocessableEntity ||
		!strings.Contains(rec.Body.String(), protocol.CodeFirewallConfirmInvalid) {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	if len(agent.requests) != 2 || agent.requests[1].Op != protocol.FirewallOpPlan {
		t.Fatalf("wrong confirm reached schedule: %+v", agent.requests)
	}
}

func TestFirewallHTTPScheduleHappyPath(t *testing.T) {
	m := testModule(t)
	agent := &fakeFirewallAgent{}
	m.SetAgent(agent)
	preview := firewallPreview(t, m, `{"action":"deny","proto":"udp","port":53,"source":"any"}`)
	body := `{"confirm":"test-host","plan_token":"` + preview.Plan.PlanToken +
		`","action":"deny","proto":"udp","port":53,"source":"any"}`
	rec := httptest.NewRecorder()
	m.HTTP().ServeHTTP(rec, postAdmin("/firewall/rules", body))
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	var got protocol.FirewallResult
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Change == nil || got.Change.Status != protocol.FirewallStatusPending ||
		got.Change.ID != testFirewallChangeID {
		t.Fatalf("change = %+v", got.Change)
	}
	if got.Change.Rule.ID != preview.Plan.Rule.ID {
		t.Fatalf("schedule changed rule id: plan=%s schedule=%s",
			preview.Plan.Rule.ID, got.Change.Rule.ID)
	}
	if len(agent.requests) != 3 ||
		agent.requests[1].Op != protocol.FirewallOpPlan ||
		agent.requests[2].Op != protocol.FirewallOpSchedule {
		t.Fatalf("requests = %+v", agent.requests)
	}
	if agent.requests[0].Rule == nil || agent.requests[1].Rule == nil ||
		agent.requests[2].Rule == nil ||
		agent.requests[0].Rule.ID != agent.requests[1].Rule.ID ||
		agent.requests[0].Rule.ID != agent.requests[2].Rule.ID {
		t.Fatalf("plan/apply ids differ: %+v", agent.requests)
	}
	rec = httptest.NewRecorder()
	m.HTTP().ServeHTTP(rec, postAdmin("/firewall/rules", body))
	if rec.Code != http.StatusConflict ||
		!strings.Contains(rec.Body.String(), protocol.CodeFirewallPlanExpired) {
		t.Fatalf("reused token status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestFirewallHTTPScheduleNeedsPlanToken(t *testing.T) {
	m := testModule(t)
	agent := &fakeFirewallAgent{}
	m.SetAgent(agent)
	body := `{"confirm":"test-host","action":"deny","proto":"udp","port":53,"source":"any"}`
	rec := httptest.NewRecorder()
	m.HTTP().ServeHTTP(rec, postAdmin("/firewall/rules", body))
	if rec.Code != http.StatusConflict ||
		!strings.Contains(rec.Body.String(), protocol.CodeFirewallPlanExpired) {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	if len(agent.requests) != 0 {
		t.Fatalf("missing plan token reached agent: %+v", agent.requests)
	}
}

func TestFirewallHTTPUnknownFieldsAndBadDryRun(t *testing.T) {
	m := testModule(t)
	agent := &fakeFirewallAgent{}
	m.SetAgent(agent)
	body := `{"action":"allow","proto":"tcp","port":443,"source":"any","shell":"sh"}`
	rec := httptest.NewRecorder()
	m.HTTP().ServeHTTP(rec, postAdmin("/firewall/rules?dry_run=1", body))
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), CodeRequestInvalid) {
		t.Fatalf("unknown field status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	m.HTTP().ServeHTTP(rec, postAdmin("/firewall/rules?dry_run=maybe", body))
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), CodeRequestInvalid) {
		t.Fatalf("bad dry_run status=%d body=%s", rec.Code, rec.Body.String())
	}
	if len(agent.requests) != 0 {
		t.Fatalf("invalid requests reached agent: %+v", agent.requests)
	}
}

func TestFirewallHTTPChangeAndUndo(t *testing.T) {
	m := testModule(t)
	agent := &fakeFirewallAgent{}
	m.SetAgent(agent)
	rec := httptest.NewRecorder()
	m.HTTP().ServeHTTP(rec, adminRequest(http.MethodGet,
		"/firewall/changes/"+testFirewallChangeID))
	if rec.Code != http.StatusOK {
		t.Fatalf("get status=%d body=%s", rec.Code, rec.Body.String())
	}
	var got protocol.FirewallResult
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Change == nil || got.Change.Status != protocol.FirewallStatusApplied {
		t.Fatalf("get change = %+v", got.Change)
	}
	rec = httptest.NewRecorder()
	m.HTTP().ServeHTTP(rec, postAdmin(
		"/firewall/changes/"+testFirewallChangeID+"/undo", ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("undo status=%d body=%s", rec.Code, rec.Body.String())
	}
	if len(agent.requests) != 2 ||
		agent.requests[0].Op != protocol.FirewallOpGet ||
		agent.requests[1].Op != protocol.FirewallOpUndo {
		t.Fatalf("requests = %+v", agent.requests)
	}
}

func TestFirewallHTTPRejectsInvalidChangeIDBeforeAgent(t *testing.T) {
	m := testModule(t)
	agent := &fakeFirewallAgent{}
	m.SetAgent(agent)
	for _, path := range []string{
		"/firewall/changes/not-hex",
		"/firewall/changes/0123456789ABCDEF",
	} {
		rec := httptest.NewRecorder()
		m.HTTP().ServeHTTP(rec, adminRequest(http.MethodGet, path))
		if rec.Code != http.StatusUnprocessableEntity ||
			!strings.Contains(rec.Body.String(), protocol.CodeFirewallRuleInvalid) {
			t.Fatalf("%s status=%d body=%s", path, rec.Code, rec.Body.String())
		}
	}
	if len(agent.requests) != 0 {
		t.Fatalf("invalid change id reached agent: %+v", agent.requests)
	}
}

func TestFirewallHTTPEnvironmentErrorsAndMissingAgent(t *testing.T) {
	m := testModule(t)
	body := `{"action":"allow","proto":"tcp","port":443,"source":"any"}`
	rec := httptest.NewRecorder()
	m.HTTP().ServeHTTP(rec, postAdmin("/firewall/rules?dry_run=1", body))
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), CodeAgentUnavailable) {
		t.Fatalf("missing agent status=%d body=%s", rec.Code, rec.Body.String())
	}
	agent := &fakeFirewallAgent{fn: func(protocol.FirewallRequest) (protocol.FirewallResult, error) {
		return protocol.FirewallResult{}, coded(protocol.CodeFirewallUFWMissing, "ufw missing")
	}}
	m.SetAgent(agent)
	rec = httptest.NewRecorder()
	m.HTTP().ServeHTTP(rec, postAdmin("/firewall/rules?dry_run=1", body))
	if rec.Code != http.StatusServiceUnavailable ||
		!strings.Contains(rec.Body.String(), protocol.CodeFirewallUFWMissing) {
		t.Fatalf("ufw missing status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestFirewallHTTPStatusMapping(t *testing.T) {
	cases := map[string]int{
		protocol.CodeFirewallUFWMissing:         http.StatusServiceUnavailable,
		protocol.CodeFirewallInactive:           http.StatusServiceUnavailable,
		protocol.CodeFirewallBackendUnsupported: http.StatusServiceUnavailable,
		protocol.CodeFirewallBusy:               http.StatusConflict,
		protocol.CodeFirewallCancelClosed:       http.StatusConflict,
		protocol.CodeFirewallPlanExpired:        http.StatusConflict,
		protocol.CodeFirewallChangeNotFound:     http.StatusNotFound,
		protocol.CodeFirewallConfirmInvalid:     http.StatusUnprocessableEntity,
		protocol.CodeFirewallRuleExists:         http.StatusUnprocessableEntity,
		protocol.CodeFirewallGuardFailed:        http.StatusBadGateway,
		protocol.CodeFirewallStateFailed:        http.StatusInternalServerError,
	}
	for code, want := range cases {
		if got := firewallHTTPStatus(code); got != want {
			t.Fatalf("%s = %d, want %d", code, got, want)
		}
	}
}

func firewallPreview(t *testing.T, m *Module, fields string) protocol.FirewallResult {
	t.Helper()
	rec := httptest.NewRecorder()
	m.HTTP().ServeHTTP(rec, postAdmin("/firewall/rules?dry_run=1", fields))
	if rec.Code != http.StatusOK {
		t.Fatalf("preview status=%d body=%s", rec.Code, rec.Body.String())
	}
	var got protocol.FirewallResult
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Plan == nil || got.Plan.PlanToken == "" {
		t.Fatalf("preview = %+v", got)
	}
	return got
}

func firewallPreviewToken(t *testing.T, m *Module) string {
	t.Helper()
	preview := firewallPreview(t, m, `{"action":"deny","proto":"udp","port":53,"source":"any"}`)
	return preview.Plan.PlanToken
}

func TestFirewallAuditNamesAndNoCommand(t *testing.T) {
	sink := &captureAudit{}
	audit.SetSink(sink)
	defer audit.SetSink(nil)
	m := testModule(t)
	m.SetAgent(&fakeFirewallAgent{})
	body := `{"action":"allow","proto":"tcp","port":443,"source":"any"}`
	rec := httptest.NewRecorder()
	m.HTTP().ServeHTTP(rec, postAdmin("/firewall/rules?dry_run=1", body))
	if rec.Code != http.StatusOK {
		t.Fatalf("preview status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	m.HTTP().ServeHTTP(rec, adminRequest(http.MethodGet,
		"/firewall/changes/"+testFirewallChangeID))
	if rec.Code != http.StatusOK {
		t.Fatalf("change status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	m.HTTP().ServeHTTP(rec, postAdmin(
		"/firewall/changes/"+testFirewallChangeID+"/undo", ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("undo status=%d body=%s", rec.Code, rec.Body.String())
	}
	events := map[string]bool{}
	for _, ev := range sink.events {
		events[ev.Event] = true
		if _, ok := ev.Extra["command"]; ok {
			t.Fatalf("audit leaked a command: %+v", ev)
		}
	}
	for _, want := range []string{
		"security.firewall.preview", "security.firewall.apply", "security.firewall.cancel",
	} {
		if !events[want] {
			t.Fatalf("missing audit event %s in %+v", want, events)
		}
	}
}

func TestFirewallAuditObservesRollbackAndFailureOnce(t *testing.T) {
	sink := &captureAudit{}
	audit.SetSink(sink)
	defer audit.SetSink(nil)
	m := testModule(t)
	change := &protocol.FirewallChange{
		ID: testFirewallChangeID, Rule: firewallRuleForTests(),
		Status: protocol.FirewallStatusRolledBack, RolledBack: true,
		ReasonCode: protocol.CodeFirewallGuardFailed,
	}
	m.observeFirewallChange(context.Background(), "admin", change, "test-host")
	m.observeFirewallChange(context.Background(), "admin", change, "test-host")
	change.Status = protocol.FirewallStatusFailed
	change.RolledBack = false
	change.ReasonCode = protocol.CodeFirewallRollbackFailed
	m.observeFirewallChange(context.Background(), "admin", change, "test-host")
	if len(sink.events) != 2 {
		t.Fatalf("events = %+v", sink.events)
	}
	if sink.events[0].Event != "security.firewall.auto_rollback" ||
		sink.events[1].Event != "security.firewall.failed" {
		t.Fatalf("events = %+v", sink.events)
	}
}
