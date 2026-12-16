package agentcore

// P4a action audit tests: the process-wide sink is replaced by a recorder and
// two system actions are driven through the real handler path. (P9-2 removed the
// Redis key delete that used to supply the second action, so the second row is
// another service action.) The test is deliberately serial (no t.Parallel): the
// sink is process-wide, so a parallel test would mix its rows into this
// snapshot.

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"testing"

	"saopanel/internal/core/audit"
	"saopanel/pkg/protocol"
)

// actionAuditRecorder collects the events the sink receives. Emit must be safe
// for concurrent use because the production sink is called from every handler.
type actionAuditRecorder struct {
	mu     sync.Mutex
	events []audit.Event
}

func (r *actionAuditRecorder) Emit(_ context.Context, ev audit.Event) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, ev)
}

func (r *actionAuditRecorder) snapshot() []audit.Event {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]audit.Event(nil), r.events...)
}

// TestP4aActionAuditEmitsOnSuccess pins one row per successful action and the
// fields the trail is filtered on: event, tool, target (path) and actor. The
// actor is the identity's sub; the client id travels in Extra.
func TestP4aActionAuditEmitsOnSuccess(t *testing.T) {
	recorder := &actionAuditRecorder{}
	audit.SetSink(recorder)
	defer audit.SetSink(nil) // restore the log sink even when an assertion fails

	s, _ := newTestAPIServer(t, APIOptions{})
	s.system = &agentService{backend: &apiSystemBackend{}}

	// Two service actions: the same tool on different targets, serial so the
	// shared sink sees exactly two action rows plus two request rows.
	rec := apiWriteBody(t, s, http.MethodPost,
		apiPathServices+"/nginx.service/start", apiTestToken, nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("system action status = %d (%s)", rec.Code, rec.Body)
	}
	rec = apiWriteBody(t, s, http.MethodPost,
		apiPathServices+"/php-fpm.service/restart", apiTestToken, nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("second system action status = %d (%s)", rec.Code, rec.Body)
	}

	// Each write leaves two rows: its action row and the request-level
	// api.write row from api_request_audit.go. The action rows are what this
	// test pins; the count of 4 proves the request layer is not suppressed by
	// the handler row that already exists for the same request.
	raw := recorder.snapshot()
	if len(raw) != 4 {
		t.Fatalf("audit events = %d, want 2 action + 2 request rows (%+v)", len(raw), raw)
	}
	events := actionRows(raw)
	if len(events) != 2 {
		t.Fatalf("action rows = %d, want 2 (%+v)", len(events), events)
	}
	service, restarted := events[0], events[1]
	if service.Event != "system.service.start" || service.Tool != protocol.SystemServiceTool ||
		service.Path != "nginx.service" || service.Actor != "static" {
		t.Fatalf("system event = %+v, want system.service.start on nginx.service by static", service)
	}
	if restarted.Event != "system.service.restart" || restarted.Tool != protocol.SystemServiceTool ||
		restarted.Path != "php-fpm.service" || restarted.Actor != "static" {
		t.Fatalf("second event = %+v, want system.service.restart on php-fpm.service by static", restarted)
	}
	if service.Extra["client_id"] != "local" || restarted.Extra["client_id"] != "local" {
		t.Fatalf("client_id extra = %v / %v, want local",
			service.Extra["client_id"], restarted.Extra["client_id"])
	}
}

// TestP4aActionAuditSkipsFailedAction is the other half: a backend failure is
// answered with an error and writes no success row.
func TestP4aActionAuditSkipsFailedAction(t *testing.T) {
	recorder := &actionAuditRecorder{}
	audit.SetSink(recorder)
	defer audit.SetSink(nil)

	s, _ := newTestAPIServer(t, APIOptions{})
	s.system = &agentService{backend: &apiSystemBackend{err: context.DeadlineExceeded}}

	rec := apiWriteBody(t, s, http.MethodPost,
		apiPathServices+"/nginx.service/start", apiTestToken, nil, nil)
	if rec.Code == http.StatusOK {
		t.Fatalf("failed action answered 200 (%s)", rec.Body)
	}
	if events := recorder.snapshot(); len(events) != 0 {
		t.Fatalf("audit events = %d, want none (%+v)", len(events), events)
	}
}

// actionRows drops the P4a request-level rows: this file pins the handler rows,
// and api_request_audit.go owns the request row of the same request.
func actionRows(events []audit.Event) []audit.Event {
	out := make([]audit.Event, 0, len(events))
	for _, ev := range events {
		if ev.Event != apiAuditWriteEvent {
			out = append(out, ev)
		}
	}
	return out
}

// TestP4aActionAuditCarriesApprovalJTI is the join of the action row: a real
// approved system action must point at the approval_consumed row it spent and
// at the request that carried it, exactly like the api.write row of the same
// request. The jti travels on the internal request header only, so the response
// must not echo it.
func TestP4aActionAuditCarriesApprovalJTI(t *testing.T) {
	recorder := auditWriteRecorder(t)
	fx := newApprovalFixture(t)
	fx.s.system = &agentService{backend: &apiSystemBackend{}}

	const rid = "req_action_audit_0001"
	path := apiPathServices + "/nginx.service/start"
	token := fx.mint(t, protocol.SystemServiceTool, http.MethodPost, path, nil, nil)
	rec := apiWriteBody(t, fx.s, http.MethodPost, path, apiTestToken, nil,
		map[string]string{apiApprovalHeader: token, "X-Request-Id": rid})
	if rec.Code != http.StatusOK {
		t.Fatalf("approved action status = %d (%s)", rec.Code, rec.Body)
	}
	spent := fx.lastConsumed(t)

	events := actionRows(recorder.snapshot())
	if len(events) != 1 {
		t.Fatalf("action rows = %d, want 1 (%+v)", len(events), events)
	}
	action := events[0]
	if action.Event != "system.service.start" || action.Path != "nginx.service" {
		t.Fatalf("action row = %+v, want system.service.start on nginx.service", action)
	}
	if action.ApprovalJTI == "" {
		t.Fatal("action row carries no approval_jti for an approved write")
	}
	if action.ApprovalJTI != spent.jti {
		t.Fatalf("action row jti = %q, want the consumed %q", action.ApprovalJTI, spent.jti)
	}
	if action.RequestID != rid {
		t.Fatalf("action row request_id = %q, want %q", action.RequestID, rid)
	}
	if _, ok := action.Extra["request_id"]; ok {
		t.Fatalf("request_id duplicated in Extra: %v", action.Extra)
	}
	// The internal header is a request header: no response header, no body copy.
	if got := rec.Header().Get(apiApprovalJTIHeader); got != "" {
		t.Fatalf("response echoed the approval jti header: %q", got)
	}
	if body := rec.Body.String(); strings.Contains(body, spent.jti) {
		t.Fatalf("response body leaked the approval jti: %s", body)
	}
}

// TestP4aActionAuditEmptyJTIWithoutApproval is the other half: a write that
// spent no token leaves the jti empty, and a caller cannot fill it by sending
// the internal header itself — routeAudited deletes the client's copy before
// the handler runs. The request id still comes from the client's header.
func TestP4aActionAuditEmptyJTIWithoutApproval(t *testing.T) {
	recorder := auditWriteRecorder(t)
	s, _ := newTestAPIServer(t, APIOptions{})
	s.system = &agentService{backend: &apiSystemBackend{}}

	const rid = "req_action_audit_0002"
	rec := apiWriteBody(t, s, http.MethodPost,
		apiPathServices+"/nginx.service/start", apiTestToken, nil,
		map[string]string{apiApprovalJTIHeader: "jti_forged", "X-Request-Id": rid})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
	}

	events := actionRows(recorder.snapshot())
	if len(events) != 1 {
		t.Fatalf("action rows = %d, want 1 (%+v)", len(events), events)
	}
	action := events[0]
	if action.ApprovalJTI != "" {
		t.Fatalf("unapproved action row jti = %q, want empty", action.ApprovalJTI)
	}
	if action.RequestID != rid {
		t.Fatalf("action row request_id = %q, want %q", action.RequestID, rid)
	}
}
