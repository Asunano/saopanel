package agentcore

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"saopanel/pkg/approvaltoken"
	"saopanel/pkg/protocol"
)

// apiSystemBackend records the validated request the handler passed on and
// answers with the fixture rows. A non-nil err is returned by every method, so
// one table can pin the protocol-code to HTTP-status mapping.
type apiSystemBackend struct {
	services     []protocol.SystemService
	processes    []protocol.SystemProcess
	killResult   protocol.SystemProcessKillResult
	err          error
	servicesReq  *protocol.SystemServicesRequest
	serviceReq   *protocol.SystemServiceRequest
	processesReq *protocol.SystemProcessesRequest
	killReq      *protocol.SystemProcessKillRequest
}

func (f *apiSystemBackend) Services(_ context.Context, req protocol.SystemServicesRequest) (protocol.SystemServicesResult, error) {
	f.servicesReq = &req
	if f.err != nil {
		return protocol.SystemServicesResult{}, f.err
	}
	rows := make([]protocol.SystemService, 0, len(f.services))
	for _, row := range f.services {
		if req.Query == "" || strings.Contains(row.Name, req.Query) {
			rows = append(rows, row)
		}
	}
	total := len(rows)
	truncated := total > req.Limit
	if truncated {
		rows = rows[:req.Limit]
	}
	return protocol.SystemServicesResult{
		Services: rows, Count: len(rows), Total: total, Truncated: truncated,
		Systemd: true, State: req.State, Query: req.Query,
	}, nil
}

func (f *apiSystemBackend) Service(_ context.Context, req protocol.SystemServiceRequest) (protocol.SystemServiceResult, error) {
	f.serviceReq = &req
	if f.err != nil {
		return protocol.SystemServiceResult{}, f.err
	}
	return protocol.SystemServiceResult{Unit: req.Unit, Action: req.Action, OK: true}, nil
}

func (f *apiSystemBackend) Processes(_ context.Context, req protocol.SystemProcessesRequest) (protocol.SystemProcessesResult, error) {
	f.processesReq = &req
	if f.err != nil {
		return protocol.SystemProcessesResult{}, f.err
	}
	rows := f.processes
	if req.Limit > 0 && len(rows) > req.Limit {
		rows = rows[:req.Limit]
	}
	return protocol.SystemProcessesResult{
		Processes: rows, Count: len(rows), Total: len(f.processes), Truncated: len(rows) < len(f.processes),
		Sort: req.Sort, Query: req.Query,
	}, nil
}

func (f *apiSystemBackend) Kill(_ context.Context, req protocol.SystemProcessKillRequest) (protocol.SystemProcessKillResult, error) {
	f.killReq = &req
	if f.err != nil {
		return protocol.SystemProcessKillResult{}, f.err
	}
	out := f.killResult
	if out.PID == 0 {
		out.PID = req.PID
	}
	return out, nil
}

func newSystemTestServer(t *testing.T, backend serviceBackend) *APIServer {
	t.Helper()
	s, _ := newTestAPIServer(t, APIOptions{})
	s.system = &agentService{backend: backend}
	return s
}

func TestAPISystemServicesList(t *testing.T) {
	backend := &apiSystemBackend{services: []protocol.SystemService{
		{Name: "ssh.service", Active: "active", Enabled: "enabled"},
		{Name: "sshd.service", Active: "active", Enabled: "enabled"},
		{Name: "nginx.service", Active: "inactive", Enabled: "disabled"},
	}}
	s := newSystemTestServer(t, backend)
	rec := apiGet(t, s, apiPathServices, url.Values{
		"query": {"ssh"}, "state": {"active"}, "limit": {"1"},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
	}
	if backend.servicesReq == nil || backend.servicesReq.Query != "ssh" ||
		backend.servicesReq.State != "active" || backend.servicesReq.Limit != 1 {
		t.Fatalf("backend request = %+v", backend.servicesReq)
	}
	out := dataAs[protocol.SystemServicesResult](t, envelopeOf(t, rec))
	if out.Count != 1 || out.Total != 2 || !out.Truncated || len(out.Services) != 1 ||
		out.Services[0].Name != "ssh.service" {
		t.Fatalf("result = %+v", out)
	}

	wantAPIError(t, apiGet(t, s, apiPathServices+"?limit=abc", nil),
		http.StatusUnprocessableEntity, protocol.CodeSystemRequest)
	wantAPIError(t, apiGet(t, s, apiPathServices+"?state=bogus", nil),
		http.StatusUnprocessableEntity, protocol.CodeSystemRequest)
}

func TestAPISystemServiceDetail(t *testing.T) {
	backend := &apiSystemBackend{services: []protocol.SystemService{
		{Name: "ssh.service"}, {Name: "sshd.service"}, {Name: "nginx.service"},
	}}
	s := newSystemTestServer(t, backend)
	rec := apiGet(t, s, apiPathServices+"/sshd.service", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
	}
	row := dataAs[protocol.SystemService](t, envelopeOf(t, rec))
	if row.Name != "sshd.service" {
		t.Fatalf("row = %+v", row)
	}
	if backend.servicesReq == nil || backend.servicesReq.Query != "sshd.service" ||
		backend.servicesReq.Limit != systemServiceDetailLimit {
		t.Fatalf("backend request = %+v", backend.servicesReq)
	}

	// A substring hit is not the requested unit: the route requires an exact
	// name match, so "ssh.serv" is a 404 even though the list contains it.
	wantAPIError(t, apiGet(t, s, apiPathServices+"/ssh.serv", nil),
		http.StatusNotFound, serviceNotFoundCode)
	wantAPIError(t, apiGet(t, s, apiPathServices+"/missing.service", nil),
		http.StatusNotFound, serviceNotFoundCode)
}

func TestAPISystemServiceActions(t *testing.T) {
	backend := &apiSystemBackend{}
	s := newSystemTestServer(t, backend)

	rec := apiWriteBody(t, s, http.MethodPost, apiPathServices+"/nginx.service/start",
		apiTestToken, nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("start status = %d (%s)", rec.Code, rec.Body)
	}
	out := dataAs[protocol.SystemServiceResult](t, envelopeOf(t, rec))
	if !out.OK || out.Unit != "nginx.service" || out.Action != "start" {
		t.Fatalf("result = %+v", out)
	}
	if backend.serviceReq == nil || backend.serviceReq.Unit != "nginx.service" ||
		backend.serviceReq.Action != "start" {
		t.Fatalf("backend request = %+v", backend.serviceReq)
	}

	// stop on a critical unit is refused before systemctl runs.
	wantAPIError(t, apiWriteBody(t, s, http.MethodPost,
		apiPathServices+"/ssh.service/stop", apiTestToken, nil, nil),
		http.StatusForbidden, protocol.CodeUnitProtected)

	// The panel's own service needs the full unit name as confirm.
	wantAPIError(t, apiWriteBody(t, s, http.MethodPost,
		apiPathServices+"/saopanel.service/stop", apiTestToken, nil, nil),
		http.StatusUnprocessableEntity, protocol.CodeUnitConfirm)
	body := jsonBytes(t, map[string]string{"confirm": "saopanel.service"})
	rec = apiWriteBody(t, s, http.MethodPost, apiPathServices+"/saopanel.service/stop",
		apiTestToken, body, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("confirmed stop status = %d (%s)", rec.Code, rec.Body)
	}

	wantAPIError(t, apiWriteBody(t, s, http.MethodPost,
		apiPathServices+"/nginx.service/bogus", apiTestToken, nil, nil),
		http.StatusUnprocessableEntity, protocol.CodeServiceAction)
	wantAPIError(t, apiWriteBody(t, s, http.MethodPost,
		apiPathServices+"/nginx.service/start", apiTestToken, []byte("{"), nil),
		http.StatusUnprocessableEntity, protocol.CodeSystemRequest)
	wantAPIError(t, apiDo(t, s, http.MethodGet,
		apiPathServices+"/nginx.service/start", apiTestToken, ""),
		http.StatusMethodNotAllowed, "method_not_allowed")
}

func TestAPISystemProcesses(t *testing.T) {
	backend := &apiSystemBackend{processes: []protocol.SystemProcess{
		{PID: 10, Cmdline: "nginx: master"},
		{PID: 11, Cmdline: "nginx: worker"},
		{PID: 12, Cmdline: "sshd"},
	}}
	s := newSystemTestServer(t, backend)
	rec := apiGet(t, s, apiPathProcesses, url.Values{
		"query": {"nginx"}, "sort": {"cpu"}, "limit": {"1"},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
	}
	if backend.processesReq == nil || backend.processesReq.Query != "nginx" ||
		backend.processesReq.Sort != "cpu" || backend.processesReq.Limit != 1 {
		t.Fatalf("backend request = %+v", backend.processesReq)
	}
	out := dataAs[protocol.SystemProcessesResult](t, envelopeOf(t, rec))
	if out.Count != 1 || out.Total != 3 || !out.Truncated || out.Processes[0].PID != 10 {
		t.Fatalf("result = %+v", out)
	}

	wantAPIError(t, apiGet(t, s, apiPathProcesses+"?sort=bogus", nil),
		http.StatusUnprocessableEntity, protocol.CodeSystemRequest)
}

func TestAPISystemProcessKill(t *testing.T) {
	backend := &apiSystemBackend{
		killResult: protocol.SystemProcessKillResult{Signal: "SIGTERM", Terminated: true},
	}
	s := newSystemTestServer(t, backend)
	rec := apiWriteBody(t, s, http.MethodDelete, apiPathProcesses+"/42?confirm=42",
		apiTestToken, nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
	}
	out := dataAs[protocol.SystemProcessKillResult](t, envelopeOf(t, rec))
	if out.PID != 42 || !out.Terminated {
		t.Fatalf("result = %+v", out)
	}
	if backend.killReq == nil || backend.killReq.PID != 42 || backend.killReq.Confirm != "42" {
		t.Fatalf("backend request = %+v", backend.killReq)
	}

	wantAPIError(t, apiWriteBody(t, s, http.MethodDelete, apiPathProcesses+"/42",
		apiTestToken, nil, nil), http.StatusUnprocessableEntity, protocol.CodeProcessConfirm)
	wantAPIError(t, apiWriteBody(t, s, http.MethodDelete, apiPathProcesses+"/42?confirm=41",
		apiTestToken, nil, nil), http.StatusUnprocessableEntity, protocol.CodeProcessConfirm)
	wantAPIError(t, apiWriteBody(t, s, http.MethodDelete, apiPathProcesses+"/1?confirm=1",
		apiTestToken, nil, nil), http.StatusForbidden, protocol.CodeProcessProtected)
	wantAPIError(t, apiWriteBody(t, s, http.MethodDelete, apiPathProcesses+"/abc?confirm=abc",
		apiTestToken, nil, nil), http.StatusUnprocessableEntity, protocol.CodeProcessInvalid)
	wantAPIError(t, apiDo(t, s, http.MethodPost, apiPathProcesses+"/42", apiTestToken, ""),
		http.StatusMethodNotAllowed, "method_not_allowed")
}

func TestAPISystemApprovalWiring(t *testing.T) {
	if toolRisk(protocol.SystemServiceTool) != apiApprovalRiskWrite {
		t.Fatalf("system.service risk = %q, want write", toolRisk(protocol.SystemServiceTool))
	}
	if toolRisk(apiToolSystemProcessKill) != apiApprovalRiskDestructive {
		t.Fatalf("system.process.kill risk = %q, want destructive",
			toolRisk(apiToolSystemProcessKill))
	}
	if writeToolMethod[protocol.SystemServiceTool] != http.MethodPost {
		t.Fatalf("system.service method = %q", writeToolMethod[protocol.SystemServiceTool])
	}
	if writeToolMethod[apiToolSystemProcessKill] != http.MethodDelete {
		t.Fatalf("system.process.kill method = %q", writeToolMethod[apiToolSystemProcessKill])
	}

	// A server whose gate is neither disabled nor configured must fail closed.
	s := newSystemTestServer(t, &apiSystemBackend{})
	s.approval = nil
	wantAPIError(t, apiWriteBody(t, s, http.MethodPost,
		apiPathServices+"/nginx.service/start", apiTestToken, nil, nil),
		http.StatusServiceUnavailable, codeApprovalUnavailable)
	wantAPIError(t, apiWriteBody(t, s, http.MethodDelete, apiPathProcesses+"/42?confirm=42",
		apiTestToken, nil, nil), http.StatusServiceUnavailable, codeApprovalUnavailable)
}

func TestAPISystemErrorsAndReadiness(t *testing.T) {
	// Reads on a server with no backend fail closed.
	for _, path := range []string{apiPathServices, apiPathProcesses, apiPathServices + "/ssh.service"} {
		s := newSystemTestServer(t, nil)
		wantAPIError(t, apiGet(t, s, path, nil),
			http.StatusServiceUnavailable, protocol.CodeSystemUnavailable)
	}

	s := newSystemTestServer(t, &apiSystemBackend{})
	wantAPIError(t, apiDo(t, s, http.MethodGet, apiPathServices, "", ""),
		http.StatusUnauthorized, "unauthenticated")
	wantAPIError(t, apiDo(t, s, http.MethodPut, apiPathServices, apiTestToken, ""),
		http.StatusMethodNotAllowed, "method_not_allowed")
	wantAPIError(t, apiDo(t, s, http.MethodPost, apiPathProcesses, apiTestToken, ""),
		http.StatusMethodNotAllowed, "method_not_allowed")
	wantAPIError(t, apiDo(t, s, http.MethodGet, apiPathProcesses+"/42", apiTestToken, ""),
		http.StatusMethodNotAllowed, "method_not_allowed")
	wantAPIError(t, apiGet(t, s, apiPathServices+"/a/b/c", nil),
		http.StatusNotFound, "not_found")

	cases := []struct {
		code   string
		status int
	}{
		{protocol.CodeSystemRequest, http.StatusUnprocessableEntity},
		{protocol.CodeUnitInvalid, http.StatusUnprocessableEntity},
		{protocol.CodeUnitProtected, http.StatusForbidden},
		{protocol.CodeProcessProtected, http.StatusForbidden},
		{protocol.CodeProcessNotFound, http.StatusNotFound},
		{protocol.CodeServiceFailed, http.StatusConflict},
		{protocol.CodeSystemdUnavailable, http.StatusServiceUnavailable},
		{protocol.CodeSystemUnavailable, http.StatusServiceUnavailable},
		{protocol.CodeSystemError, http.StatusServiceUnavailable},
	}
	for _, tc := range cases {
		t.Run(tc.code, func(t *testing.T) {
			s := newSystemTestServer(t, &apiSystemBackend{err: protocol.SystemCoded(tc.code, "boom")})
			wantAPIError(t, apiGet(t, s, apiPathServices, nil), tc.status, tc.code)
		})
	}
}

// TestAPISystemKillApproval is the one real-token test of this surface: a
// destructive token authorises the kill, a write token cannot (risk mismatch),
// and a kill without the query confirm is rejected before the token is spent.
func TestAPISystemKillApproval(t *testing.T) {
	fx := newApprovalFixture(t)
	fx.s.system = &agentService{backend: &apiSystemBackend{
		killResult: protocol.SystemProcessKillResult{Signal: "SIGTERM", Terminated: true},
	}}
	target := apiPathProcesses + "/42?confirm=42"
	destructive := func(c *approvaltoken.Claims) { c.Risk = apiApprovalRiskDestructive }
	token := fx.mint(t, apiToolSystemProcessKill, http.MethodDelete, target, nil, destructive)

	rec := fx.do(t, http.MethodDelete, target, nil, token)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
	}
	if row := fx.lastConsumed(t); row.tool != apiToolSystemProcessKill {
		t.Fatalf("consumed tool = %q", row.tool)
	}

	// A token minted for write risk is the wrong class for a kill.
	writeToken := fx.mint(t, apiToolSystemProcessKill, http.MethodDelete, target, nil, nil)
	wantAPIError(t, fx.do(t, http.MethodDelete, target, nil, writeToken),
		http.StatusForbidden, codeApprovalRiskMismatch)

	// Missing confirm is a malformed request, not a spent approval.
	noConfirm := apiPathProcesses + "/43"
	noConfirmToken := fx.mint(t, apiToolSystemProcessKill, http.MethodDelete, noConfirm, nil, destructive)
	wantAPIError(t, fx.do(t, http.MethodDelete, noConfirm, nil, noConfirmToken),
		http.StatusUnprocessableEntity, codeArgsInvalid)
	if n := fx.consumedCount(t); n != 1 {
		t.Fatalf("consumed rows = %d, want 1", n)
	}
}
