package agentcore

// P4a request-level audit tests. They are serial by necessity: the audit sink is
// process-wide and every assertion below counts rows, so a concurrent write from
// another test would be attributed to this one. No test in this package calls
// t.Parallel for the same reason.

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"saopanel/internal/core/audit"
	"saopanel/pkg/agentapi"
)

// auditWriteRecorder installs the test sink and restores the log sink even when
// an assertion fails.
func auditWriteRecorder(t *testing.T) *actionAuditRecorder {
	t.Helper()
	recorder := &actionAuditRecorder{}
	audit.SetSink(recorder)
	t.Cleanup(func() { audit.SetSink(nil) })
	return recorder
}

// TestAPIRequestAuditEmitsOnSuccessfulWrite pins the request row of one
// successful POST and how it differs from the handler's action row for the same
// request. The two layers are both present and both point at the path, so the
// test proves they are distinguishable rather than duplicated: the action row
// names the resource that changed, the request row names the HTTP request.
func TestAPIRequestAuditEmitsOnSuccessfulWrite(t *testing.T) {
	recorder := auditWriteRecorder(t)
	s, _ := newTestAPIServer(t, APIOptions{})
	s.system = &agentService{backend: &apiSystemBackend{}}

	const rid = "req_request_audit_0001"
	path := apiPathServices + "/nginx.service/start"
	rec := apiWriteBody(t, s, http.MethodPost, path, apiTestToken, nil,
		map[string]string{"X-Request-Id": rid})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (%s)", rec.Code, rec.Body)
	}

	events := recorder.snapshot()
	if len(events) != 2 {
		t.Fatalf("audit events = %d, want the action row and the request row (%+v)",
			len(events), events)
	}
	action, request := events[0], events[1]
	if action.Event != "system.service.start" || action.Path != "nginx.service" {
		t.Fatalf("action row = %+v, want system.service.start on nginx.service", action)
	}
	if request.Event != apiAuditWriteEvent || request.Tool != "api.post" {
		t.Fatalf("request row = %+v, want event %q and tool api.post", request, apiAuditWriteEvent)
	}
	if request.Path != path || request.Actor != "static" {
		t.Fatalf("request row path/actor = %q/%q, want %q/static",
			request.Path, request.Actor, path)
	}
	// Two rows for one request: the action row carries the resource, the request
	// row the request. Equal paths would mean the layers collapsed into one.
	if action.Event == request.Event || action.Path == request.Path {
		t.Fatalf("rows are not distinguishable: action=%+v request=%+v", action, request)
	}

	extra := request.Extra
	if extra["method"] != http.MethodPost || extra["status"] != http.StatusOK {
		t.Fatalf("request extra method/status = %v/%v, want POST/200",
			extra["method"], extra["status"])
	}
	if extra["client_id"] != apiClientIDLocal {
		t.Fatalf("request extra client_id = %v, want %q", extra["client_id"], apiClientIDLocal)
	}
	// request_id is a field of the row, not an Extra key: NodeSink owns the
	// column and detail_json must not repeat it.
	if request.RequestID != rid {
		t.Fatalf("request row request_id = %q, want %q", request.RequestID, rid)
	}
	if _, ok := extra["request_id"]; ok {
		t.Fatalf("request_id duplicated in Extra: %v", extra)
	}
	// This server's approval gate is off, so the write spent no token: an empty
	// jti is the truth, not a missing value.
	if request.ApprovalJTI != "" {
		t.Fatalf("request row jti = %q, want empty for an unapproved write", request.ApprovalJTI)
	}
}

// TestAPIRequestAuditCarriesApprovalJTI is the join the chain exists for: the
// token consume recorded in approval_consumed and the audit row of the same
// request carry one jti. The jti travels on the request's internal header only,
// which is why the response must not echo it.
func TestAPIRequestAuditCarriesApprovalJTI(t *testing.T) {
	recorder := auditWriteRecorder(t)
	fx := newApprovalFixture(t)
	target := filepath.Join(fx.root, "www", "audited.txt")
	targetURL := contentURL(target)
	body := []byte("one")
	token := fx.mint(t, apiToolFilesWrite, http.MethodPut, targetURL, body, nil)

	const rid = "req_approval_audit_0001"
	rec := apiWriteBody(t, fx.s, http.MethodPut, targetURL, apiTestToken, body,
		map[string]string{apiApprovalHeader: token, "X-Request-Id": rid})
	if rec.Code != http.StatusOK {
		t.Fatalf("approved write status = %d (%s)", rec.Code, rec.Body)
	}
	spent := fx.lastConsumed(t)

	request, ok := requestRow(recorder.snapshot())
	if !ok {
		t.Fatalf("no request row for the approved write: %+v", recorder.snapshot())
	}
	if request.ApprovalJTI != spent.jti {
		t.Fatalf("request row jti = %q, want the consumed %q", request.ApprovalJTI, spent.jti)
	}
	if request.RequestID != rid {
		t.Fatalf("request row request_id = %q, want %q", request.RequestID, rid)
	}
	if _, ok := request.Extra["request_id"]; ok {
		t.Fatalf("request_id duplicated in Extra: %v", request.Extra)
	}
	// The internal header is a request header: no response header, no body copy.
	if got := rec.Header().Get(apiApprovalJTIHeader); got != "" {
		t.Fatalf("response echoed the approval jti header: %q", got)
	}
	if strings.Contains(rec.Body.String(), spent.jti) {
		t.Fatalf("response body leaked the approval jti: %s", rec.Body)
	}
}

// TestAPIRequestAuditIgnoresClientSuppliedJTI proves the column cannot be
// written by the caller: only consume may fill it, or a write could point at an
// approval that never happened.
func TestAPIRequestAuditIgnoresClientSuppliedJTI(t *testing.T) {
	recorder := auditWriteRecorder(t)
	s, _ := newTestAPIServer(t, APIOptions{})
	s.system = &agentService{backend: &apiSystemBackend{}}

	rec := apiWriteBody(t, s, http.MethodPost, apiPathServices+"/nginx.service/start",
		apiTestToken, nil, map[string]string{apiApprovalJTIHeader: "jti_forged"})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
	}
	request, ok := requestRow(recorder.snapshot())
	if !ok {
		t.Fatal("no request row")
	}
	if request.ApprovalJTI != "" {
		t.Fatalf("client-supplied jti reached the row: %q", request.ApprovalJTI)
	}
}

// requestRow picks the request-level write row out of a snapshot.
func requestRow(events []audit.Event) (audit.Event, bool) {
	for _, ev := range events {
		if ev.Event == apiAuditWriteEvent {
			return ev, true
		}
	}
	return audit.Event{}, false
}

// TestAPIRequestAuditSkipsReadsAndRefusals covers the negative cases: a read, a
// write method the route refuses, a write the handler refuses, and a write with
// no principal. None of them may leave a row that claims a mutation happened.
func TestAPIRequestAuditSkipsReadsAndRefusals(t *testing.T) {
	recorder := auditWriteRecorder(t)
	s, _ := newTestAPIServer(t, APIOptions{})

	// A read: successful and authenticated, but not a write.
	if rec := apiDo(t, s, http.MethodGet, apiPathInventory, apiTestToken,
		"req_read_audit_0001"); rec.Code != http.StatusOK {
		t.Fatalf("GET inventory status = %d (%s)", rec.Code, rec.Body)
	}
	// 405: the path exists, the method gate refuses the write method.
	if rec := apiDo(t, s, http.MethodPost, apiPathHealth, apiTestToken,
		"req_refused_audit_0001"); rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST health status = %d, want 405 (%s)", rec.Code, rec.Body)
	}
	// 405 on an unsupported Redis method: DELETE /v1/redis/keys names no
	// endpoint, so it is refused before any Redis command runs.
	if rec := apiDo(t, s, http.MethodDelete, apiPathRedisKeys, apiTestToken,
		"req_refused_audit_0002"); rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("DELETE redis keys status = %d, want 405 (%s)", rec.Code, rec.Body)
	}
	// 401: without the bearer the request never reaches the audited tail.
	if rec := apiDo(t, s, http.MethodPost, apiPathServices+"/nginx.service/start", "",
		"req_refused_audit_0003"); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated POST status = %d, want 401 (%s)", rec.Code, rec.Body)
	}

	if events := recorder.snapshot(); len(events) != 0 {
		t.Fatalf("audit events = %+v, want none for reads and refusals", events)
	}
}

// TestAPIRequestAuditStatusRecorder pins the status the row reports: the one the
// client received, including the implicit 200 of a handler that never called
// WriteHeader, and never a later, discarded WriteHeader.
func TestAPIRequestAuditStatusRecorder(t *testing.T) {
	rec := httptest.NewRecorder()
	w := newAPIStatusRecorder(rec)
	w.WriteHeader(http.StatusNoContent)
	if w.Status() != http.StatusNoContent || rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d (recorder %d), want 204", w.Status(), rec.Code)
	}
	w.WriteHeader(http.StatusInternalServerError) // a handler bug; the client saw 204
	if w.Status() != http.StatusNoContent {
		t.Fatalf("second WriteHeader changed status to %d", w.Status())
	}

	rec = httptest.NewRecorder()
	w = newAPIStatusRecorder(rec)
	if _, err := w.Write([]byte("ok")); err != nil {
		t.Fatal(err)
	}
	if w.Status() != http.StatusOK || rec.Code != http.StatusOK {
		t.Fatalf("implicit status = %d (recorder %d), want 200", w.Status(), rec.Code)
	}

	// A handler that wrote nothing still produced the implicit 200.
	if got := newAPIStatusRecorder(httptest.NewRecorder()).Status(); got != http.StatusOK {
		t.Fatalf("empty response status = %d, want 200", got)
	}
}

// TestAPIRequestAuditExcludesTerminalSurface proves the exclusion is the
// WebSocket route only: minting a ticket is a write and keeps its row, while
// the upgrade that spends the ticket is a session and adds none.
func TestAPIRequestAuditExcludesTerminalSurface(t *testing.T) {
	recorder := auditWriteRecorder(t)
	s, _, hs := newTerminalWSTestServer(t, &fakeTerminalBackend{})

	const rid = "req_terminal_audit_0001"
	rec := apiDo(t, s, http.MethodPost, apiPathTerminalTickets, apiTestToken, rid)
	if rec.Code != http.StatusCreated {
		t.Fatalf("ticket status = %d, want 201 (%s)", rec.Code, rec.Body)
	}
	ticket := dataAs[agentapi.TerminalTicket](t, envelopeOf(t, rec)).Ticket

	events := recorder.snapshot()
	if len(events) != 1 {
		t.Fatalf("ticket audit events = %d, want 1 (%+v)", len(events), events)
	}
	if row := events[0]; row.Event != apiAuditWriteEvent || row.Path != apiPathTerminalTickets ||
		row.Extra["status"] != http.StatusCreated || row.RequestID != rid {
		t.Fatalf("ticket row = %+v, want api.write on %s with status 201", row, apiPathTerminalTickets)
	}
	// The ticket is a secret in the WS query string; the row must not carry it.
	if strings.Contains(events[0].Path, "?") || strings.Contains(events[0].Path, ticket) {
		t.Fatalf("ticket row path leaks the query: %q", events[0].Path)
	}

	conn := dialTerminalWS(t, hs, ticket)
	conn.Close() // ends the session the upgrade opened
	if events := recorder.snapshot(); len(events) != 1 {
		t.Fatalf("WS upgrade added rows: %+v", events[1:])
	}
}

// TestAPIRequestAuditDecision is the rule in isolation, including the statuses
// the HTTP routes never produce today (3xx on a write, 101 on the WS path), so a
// later route cannot quietly widen what counts as a recorded write.
func TestAPIRequestAuditDecision(t *testing.T) {
	cases := []struct {
		name   string
		method string
		path   string
		status int
		want   bool
	}{
		{"post 200", http.MethodPost, apiPathServices + "/nginx.service/start", 200, true},
		{"put 200", http.MethodPut, apiPathFilesContent, 200, true},
		{"patch 200", http.MethodPatch, apiPathCronTasks + "/t1", 200, true},
		{"delete 200", http.MethodDelete, apiPathRedisKeys + "/k", 200, true},
		{"delete 204", http.MethodDelete, apiPathCronTasks + "/t1", 204, true},
		{"post 201 ticket", http.MethodPost, apiPathTerminalTickets, 201, true},
		{"post 302", http.MethodPost, apiPathServices + "/nginx.service/start", 302, true},
		{"get 200", http.MethodGet, apiPathInventory, 200, false},
		{"head 200", http.MethodHead, apiPathInventory, 200, false},
		{"post 405", http.MethodPost, apiPathHealth, 405, false},
		{"delete 422", http.MethodDelete, apiPathRedisKeys + "/k", 422, false},
		{"post 500", http.MethodPost, apiPathServices + "/nginx.service/start", 500, false},
		{"post terminal 101", http.MethodPost, apiPathTerminalWS, 101, false},
		{"post terminal 200", http.MethodPost, apiPathTerminalWS, 200, false},
		{"get terminal 101", http.MethodGet, apiPathTerminalWS, 101, false},
	}
	for _, tc := range cases {
		if got := apiRequestAudited(tc.method, tc.path, tc.status); got != tc.want {
			t.Errorf("%s: apiRequestAudited(%s, %s, %d) = %v, want %v",
				tc.name, tc.method, tc.path, tc.status, got, tc.want)
		}
	}
}

// TestAPIRequestAuditGeneratedRequestID proves the row's request id is the one
// the response advertises, even when the client sent no X-Request-Id and the
// agent minted it.
func TestAPIRequestAuditGeneratedRequestID(t *testing.T) {
	recorder := auditWriteRecorder(t)
	s, _ := newTestAPIServer(t, APIOptions{})
	s.system = &agentService{backend: &apiSystemBackend{}}

	rec := apiWriteBody(t, s, http.MethodPost, apiPathServices+"/nginx.service/start",
		apiTestToken, nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("service action status = %d, want 200 (%s)", rec.Code, rec.Body)
	}
	rid := rec.Header().Get("X-Request-Id")
	if !strings.HasPrefix(rid, "req_") {
		t.Fatalf("X-Request-Id = %q, want a minted req_ id", rid)
	}

	events := recorder.snapshot()
	if len(events) != 2 {
		t.Fatalf("audit events = %d, want the action row and the request row (%+v)",
			len(events), events)
	}
	request := events[len(events)-1]
	if request.Event != apiAuditWriteEvent || request.RequestID != rid {
		t.Fatalf("request row = %+v, want api.write with request_id %q", request, rid)
	}
}
