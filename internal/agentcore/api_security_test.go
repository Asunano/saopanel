package agentcore

// P4a-9 route tests: the fake firewall and SSH services prove what the HTTP
// layer passes on, while the handlers decide validation and response shape. The
// real-token approval tests live in api_security_approval_test.go.

import (
	"context"
	"net/http"
	"slices"
	"testing"

	"saopanel/pkg/agentapi"
	"saopanel/pkg/protocol"
)

// apiFirewallService is the fixture firewall manager: it records every request
// and returns one configured result or error.
type apiFirewallService struct {
	inspectResult  protocol.FirewallResult
	planResult     protocol.FirewallResult
	scheduleResult protocol.FirewallResult
	getResult      protocol.FirewallResult
	undoResult     protocol.FirewallResult
	err            error
	inspectCalls   int
	planReq        protocol.FirewallRequest
	scheduleReq    protocol.FirewallRequest
	getID          string
	undoID         string
	scheduleCalls  int
	undoCalls      int
}

func (f *apiFirewallService) Inspect(context.Context) (protocol.FirewallResult, error) {
	f.inspectCalls++
	return f.inspectResult, f.err
}

func (f *apiFirewallService) Plan(_ context.Context, req protocol.FirewallRequest) (protocol.FirewallResult, error) {
	f.planReq = req
	return f.planResult, f.err
}

func (f *apiFirewallService) Schedule(_ context.Context, req protocol.FirewallRequest) (protocol.FirewallResult, error) {
	f.scheduleCalls++
	f.scheduleReq = req
	return f.scheduleResult, f.err
}

func (f *apiFirewallService) Get(_ context.Context, id string) (protocol.FirewallResult, error) {
	f.getID = id
	return f.getResult, f.err
}

func (f *apiFirewallService) Undo(_ context.Context, id string) (protocol.FirewallResult, error) {
	f.undoCalls++
	f.undoID = id
	return f.undoResult, f.err
}

// apiSSHService is the fixture SSH hardening manager.
type apiSSHService struct {
	result protocol.SSHHardenResult
	err    error
	calls  []protocol.SSHHardenRequest
}

func (f *apiSSHService) Harden(_ context.Context,
	req protocol.SSHHardenRequest) (protocol.SSHHardenResult, error) {
	f.calls = append(f.calls, req)
	return f.result, f.err
}

func newSecurityHTTPTestServer(t *testing.T, services securityServices) *APIServer {
	t.Helper()
	s, _ := newTestAPIServer(t, APIOptions{})
	s.security = services
	return s
}

func securityRule() *protocol.FirewallRule {
	return &protocol.FirewallRule{ID: "0123456789abcdef", Action: "allow",
		Proto: "tcp", Port: 443, Source: "any"}
}

func securityChangeURL(id, suffix string) string {
	target := apiPathSecurityFirewallChanges + "/" + id
	if suffix != "" {
		target += "/" + suffix
	}
	return target
}

func TestAPISecurityFirewallInspect(t *testing.T) {
	fw := &apiFirewallService{inspectResult: protocol.FirewallResult{
		Available: true, Active: true, Hostname: "host", Backend: "ufw",
		Rules: []protocol.FirewallManagedRule{{Number: 1, ID: "0123456789abcdef",
			Action: "allow", Proto: "tcp", Port: 22, Source: "any"}},
	}}
	s := newSecurityHTTPTestServer(t, securityServices{firewall: fw})
	rec := apiGet(t, s, apiPathSecurityFirewall, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
	}
	out := dataAs[protocol.FirewallResult](t, envelopeOf(t, rec))
	if fw.inspectCalls != 1 || !out.Available || !out.Active || out.Backend != "ufw" ||
		len(out.Rules) != 1 || out.Rules[0].Port != 22 {
		t.Fatalf("inspect calls = %d, payload = %+v", fw.inspectCalls, out)
	}

	rec = apiDo(t, s, http.MethodPost, apiPathSecurityFirewall, apiTestToken, "")
	if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != http.MethodGet {
		t.Fatalf("POST firewall = %d, Allow %q", rec.Code, rec.Header().Get("Allow"))
	}
	wantAPIError(t, apiDo(t, s, http.MethodGet, apiPathSecurityFirewall, "", ""),
		http.StatusUnauthorized, "unauthenticated")
}

func TestAPISecurityFirewallPlan(t *testing.T) {
	fw := &apiFirewallService{planResult: protocol.FirewallResult{
		Available: true, Active: true, Hostname: "host", Backend: "ufw",
		Plan: &protocol.FirewallPlan{Hostname: "host", Backend: "ufw",
			Rule: *securityRule(), GuardPorts: []int{22}},
	}}
	s := newSecurityHTTPTestServer(t, securityServices{firewall: fw})
	body := jsonBytes(t, protocol.FirewallRequest{Rule: securityRule(), GuardPorts: []int{22}})
	rec := apiWriteBody(t, s, http.MethodPost, apiPathSecurityFirewallPlan, apiTestToken, body, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
	}
	if fw.planReq.Op != protocol.FirewallOpPlan || fw.planReq.Rule == nil ||
		fw.planReq.Rule.Port != 443 || !slices.Equal(fw.planReq.GuardPorts, []int{22}) {
		t.Fatalf("plan request = %+v", fw.planReq)
	}
	out := dataAs[protocol.FirewallResult](t, envelopeOf(t, rec))
	if out.Plan == nil || out.Plan.Hostname != "host" || out.Plan.Rule.Port != 443 {
		t.Fatalf("plan payload = %+v", out)
	}

	// The plan is a dry-run: it needs no approval token, which this server
	// proves because it has one and the request carries none.
	rec = apiGet(t, s, apiPathSecurityFirewallPlan, nil)
	if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != http.MethodPost {
		t.Fatalf("GET plan = %d, Allow %q", rec.Code, rec.Header().Get("Allow"))
	}
	unknown := []byte(`{"rule":{"id":"0123456789abcdef","action":"allow","proto":"tcp",` +
		`"port":443,"source":"any"},"bogus":1}`)
	wantAPIError(t, apiWriteBody(t, s, http.MethodPost, apiPathSecurityFirewallPlan,
		apiTestToken, unknown, nil), http.StatusUnprocessableEntity, codeArgsInvalid)
}

func TestAPISecurityFirewallSchedule(t *testing.T) {
	fw := &apiFirewallService{scheduleResult: protocol.FirewallResult{
		Available: true, Active: true, Hostname: "host", Backend: "ufw",
		Change: &protocol.FirewallChange{ID: "fedcba9876543210",
			Status: protocol.FirewallStatusPending, Rule: *securityRule()},
	}}
	s := newSecurityHTTPTestServer(t, securityServices{firewall: fw})
	body := jsonBytes(t, protocol.FirewallRequest{Rule: securityRule(), GuardPorts: []int{22}})
	rec := apiWriteBody(t, s, http.MethodPost, apiPathSecurityFirewallChanges, apiTestToken, body, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
	}
	if fw.scheduleCalls != 1 || fw.scheduleReq.Op != protocol.FirewallOpSchedule ||
		fw.scheduleReq.Rule == nil || fw.scheduleReq.Rule.ID != "0123456789abcdef" {
		t.Fatalf("schedule calls = %d, request = %+v", fw.scheduleCalls, fw.scheduleReq)
	}
	out := dataAs[protocol.FirewallResult](t, envelopeOf(t, rec))
	if out.Change == nil || out.Change.ID != "fedcba9876543210" ||
		out.Change.Status != protocol.FirewallStatusPending {
		t.Fatalf("schedule payload = %+v", out)
	}
	rec = apiGet(t, s, apiPathSecurityFirewallChanges, nil)
	if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != http.MethodPost {
		t.Fatalf("GET changes = %d, Allow %q", rec.Code, rec.Header().Get("Allow"))
	}
}

func TestAPISecurityFirewallGet(t *testing.T) {
	fw := &apiFirewallService{getResult: protocol.FirewallResult{
		Available: true, Hostname: "host",
		Change: &protocol.FirewallChange{ID: "fedcba9876543210",
			Status: protocol.FirewallStatusApplied, Rule: *securityRule()},
	}}
	s := newSecurityHTTPTestServer(t, securityServices{firewall: fw})
	rec := apiGet(t, s, securityChangeURL("fedcba9876543210", ""), nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
	}
	if fw.getID != "fedcba9876543210" {
		t.Fatalf("get id = %q", fw.getID)
	}
	out := dataAs[protocol.FirewallResult](t, envelopeOf(t, rec))
	if out.Change == nil || out.Change.Status != protocol.FirewallStatusApplied {
		t.Fatalf("get payload = %+v", out)
	}

	rec = apiDo(t, s, http.MethodPost, securityChangeURL("fedcba9876543210", ""), apiTestToken, "")
	if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != http.MethodGet {
		t.Fatalf("POST change = %d, Allow %q", rec.Code, rec.Header().Get("Allow"))
	}
}

func TestAPISecurityFirewallUndo(t *testing.T) {
	fw := &apiFirewallService{undoResult: protocol.FirewallResult{
		Available: true, Hostname: "host",
		Change: &protocol.FirewallChange{ID: "fedcba9876543210",
			Status: protocol.FirewallStatusCancelled, Rule: *securityRule()},
	}}
	s := newSecurityHTTPTestServer(t, securityServices{firewall: fw})
	// Undo needs no approval token: this server enforces approval for writes
	// (DisableApproval is set, but the route also stays outside runWrite).
	rec := apiDo(t, s, http.MethodPost, securityChangeURL("fedcba9876543210", "undo"), apiTestToken, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
	}
	if fw.undoCalls != 1 || fw.undoID != "fedcba9876543210" {
		t.Fatalf("undo calls = %d, id = %q", fw.undoCalls, fw.undoID)
	}
	out := dataAs[protocol.FirewallResult](t, envelopeOf(t, rec))
	if out.Change == nil || out.Change.Status != protocol.FirewallStatusCancelled {
		t.Fatalf("undo payload = %+v", out)
	}

	rec = apiGet(t, s, securityChangeURL("fedcba9876543210", "undo"), nil)
	if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != http.MethodPost {
		t.Fatalf("GET undo = %d, Allow %q", rec.Code, rec.Header().Get("Allow"))
	}
}

func TestAPISecuritySSHDryRun(t *testing.T) {
	ssh := &apiSSHService{result: protocol.SSHHardenResult{
		Available: true, DryRun: true, Hostname: "host", ConfigPath: "/etc/ssh/sshd_config",
		TargetPorts: []int{22, 2222}, Changed: true,
	}}
	s := newSecurityHTTPTestServer(t, securityServices{ssh: ssh})
	body := jsonBytes(t, protocol.SSHHardenRequest{DryRun: true, Port: 2222, AdminUser: "deploy"})
	rec := apiWriteBody(t, s, http.MethodPost, apiPathSecuritySSH, apiTestToken, body, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
	}
	if len(ssh.calls) != 1 || !ssh.calls[0].DryRun || ssh.calls[0].Port != 2222 ||
		ssh.calls[0].AdminUser != "deploy" {
		t.Fatalf("harden calls = %+v", ssh.calls)
	}
	out := dataAs[protocol.SSHHardenResult](t, envelopeOf(t, rec))
	if !out.DryRun || !out.Available || len(out.TargetPorts) != 2 {
		t.Fatalf("dry-run payload = %+v", out)
	}
	rec = apiGet(t, s, apiPathSecuritySSH, nil)
	if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != http.MethodPost {
		t.Fatalf("GET ssh = %d, Allow %q", rec.Code, rec.Header().Get("Allow"))
	}
}

func TestAPISecurityUnavailable(t *testing.T) {
	s := newSecurityHTTPTestServer(t, securityServices{})
	cases := []struct {
		method, path string
	}{
		{http.MethodGet, apiPathSecurityFirewall},
		{http.MethodPost, apiPathSecurityFirewallPlan},
		{http.MethodPost, apiPathSecurityFirewallChanges},
		{http.MethodGet, securityChangeURL("fedcba9876543210", "")},
		{http.MethodPost, securityChangeURL("fedcba9876543210", "undo")},
		{http.MethodPost, apiPathSecuritySSH},
	}
	for _, tc := range cases {
		rec := apiDo(t, s, tc.method, tc.path, apiTestToken, "")
		wantAPIError(t, rec, http.StatusServiceUnavailable, codeSecurityUnavailable)
	}
}

func TestAPISecurityMethodsAndUnknownPaths(t *testing.T) {
	s := newSecurityHTTPTestServer(t, securityServices{
		firewall: &apiFirewallService{}, ssh: &apiSSHService{},
	})
	for _, path := range []string{
		"/v1/security", "/v1/security/", "/v1/security/bogus",
		apiPathSecurityFirewall + "/", apiPathSecurityFirewallPlan + "/",
		apiPathSecurityFirewallChanges + "/", apiPathSecuritySSH + "/",
		securityChangeURL("fedcba9876543210", "undo/extra"),
		securityChangeURL("", "undo"),
	} {
		wantAPIError(t, apiGet(t, s, path, nil), http.StatusNotFound, "not_found")
	}
	// Authentication runs before routing: an unknown security path is still 401.
	wantAPIError(t, apiDo(t, s, http.MethodGet, "/v1/security/bogus", "", ""),
		http.StatusUnauthorized, "unauthenticated")
}

func TestAPISecurityErrorMapping(t *testing.T) {
	cases := []struct {
		code   string
		status int
	}{
		{protocol.CodeFirewallRuleInvalid, http.StatusUnprocessableEntity},
		{protocol.CodeFirewallConfirmInvalid, http.StatusUnprocessableEntity},
		{protocol.CodeFirewallPlanExpired, http.StatusUnprocessableEntity},
		{protocol.CodeSSHConfigInvalid, http.StatusUnprocessableEntity},
		{protocol.CodeSSHUserInvalid, http.StatusUnprocessableEntity},
		{protocol.CodeSSHPortInvalid, http.StatusUnprocessableEntity},
		{protocol.CodeSSHIncludePortUnsupported, http.StatusUnprocessableEntity},
		{protocol.CodeSSHPublicKeyInvalid, http.StatusUnprocessableEntity},
		{protocol.CodeFirewallRuleExists, http.StatusConflict},
		{protocol.CodeFirewallBusy, http.StatusConflict},
		{protocol.CodeFirewallCancelClosed, http.StatusConflict},
		{protocol.CodeFirewallNotUndoable, http.StatusConflict},
		{protocol.CodeSSHNoChanges, http.StatusConflict},
		{protocol.CodeSSHPublicKeyMissing, http.StatusConflict},
		{protocol.CodeSSHBusy, http.StatusConflict},
		{protocol.CodeFirewallChangeNotFound, http.StatusNotFound},
		{protocol.CodeFirewallUnavailable, http.StatusServiceUnavailable},
		{protocol.CodeFirewallUFWMissing, http.StatusServiceUnavailable},
		{protocol.CodeFirewallInactive, http.StatusServiceUnavailable},
		{protocol.CodeFirewallBackendUnsupported, http.StatusServiceUnavailable},
		{protocol.CodeSSHUnavailable, http.StatusServiceUnavailable},
		{protocol.CodeSSHConfigMissing, http.StatusServiceUnavailable},
		{protocol.CodeSSHSshdMissing, http.StatusServiceUnavailable},
		{protocol.CodeSSHSystemdMissing, http.StatusServiceUnavailable},
		{protocol.CodeSSHUnitMissing, http.StatusServiceUnavailable},
		{codeSecurityUnavailable, http.StatusServiceUnavailable},
		{codeSecurityTimeout, http.StatusGatewayTimeout},
		{protocol.CodeFirewallApplyFailed, http.StatusBadGateway},
		{protocol.CodeFirewallGuardFailed, http.StatusBadGateway},
		{protocol.CodeFirewallRollbackFailed, http.StatusBadGateway},
		{protocol.CodeFirewallStateFailed, http.StatusBadGateway},
		{protocol.CodeSSHValidateFailed, http.StatusBadGateway},
		{protocol.CodeSSHReloadFailed, http.StatusBadGateway},
		{protocol.CodeSSHWriteFailed, http.StatusBadGateway},
		{protocol.CodeSSHRollbackFailed, http.StatusBadGateway},
	}
	for _, tc := range cases {
		if got := securityHTTPStatus(tc.code); got != tc.status {
			t.Fatalf("securityHTTPStatus(%q) = %d, want %d", tc.code, got, tc.status)
		}
	}
	if got := securityHTTPStatus("something_else"); got != http.StatusBadGateway {
		t.Fatalf("unknown code status = %d, want 502", got)
	}
}

func TestAPISecurityUndoHTTPStatus(t *testing.T) {
	fw := &apiFirewallService{err: &codedError{
		code: protocol.CodeFirewallChangeNotFound, msg: "防火墙变更不存在",
	}}
	s := newSecurityHTTPTestServer(t, securityServices{firewall: fw})
	wantAPIError(t, apiDo(t, s, http.MethodPost,
		securityChangeURL("fedcba9876543210", "undo"), apiTestToken, ""),
		http.StatusNotFound, protocol.CodeFirewallChangeNotFound)

	fw.err = &codedError{code: protocol.CodeFirewallNotUndoable, msg: "不能撤销"}
	wantAPIError(t, apiDo(t, s, http.MethodPost,
		securityChangeURL("fedcba9876543210", "undo"), apiTestToken, ""),
		http.StatusConflict, protocol.CodeFirewallNotUndoable)
}

func TestAPISecurityErrorPassthrough(t *testing.T) {
	ssh := &apiSSHService{err: &codedError{
		code: protocol.CodeSSHPublicKeyMissing, msg: "没有可用公钥",
	}}
	s := newSecurityHTTPTestServer(t, securityServices{ssh: ssh})
	body := jsonBytes(t, protocol.SSHHardenRequest{DryRun: true, Port: 22})
	errEnv := wantAPIError(t, apiWriteBody(t, s, http.MethodPost, apiPathSecuritySSH,
		apiTestToken, body, nil), http.StatusConflict, protocol.CodeSSHPublicKeyMissing)
	if errEnv.Message != "没有可用公钥" {
		t.Fatalf("message = %q", errEnv.Message)
	}
}

func TestAPISecurityCapabilityDomain(t *testing.T) {
	if agentapi.DomainSecurity != "security" {
		t.Fatalf("DomainSecurity = %q", agentapi.DomainSecurity)
	}
	caps, _ := fetchCapabilities(t)
	dom, ok := caps.Domains[agentapi.DomainSecurity]
	if !ok {
		t.Fatal("security domain is missing from capabilities")
	}
	want := []string{"firewall", "firewall.plan", "firewall.schedule",
		"firewall.get", "firewall.undo", "ssh"}
	if !dom.Read || !dom.Write || dom.LongTasks || dom.Approval != agentapi.ApprovalRequiredForWrite ||
		!slices.Equal(dom.Streaming, []string{}) || !slices.Equal(dom.Features, want) {
		t.Fatalf("security domain = %+v", dom)
	}
}
