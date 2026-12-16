package api

// P8-4b2 force takeover HTTP contract: an interactive administrator repeats the
// node id, the panel uses its own configured identity as the new holder, the
// response is the lease, and the repository's audit event names the principal.
// The negative cases pin the gates: non-admin, missing/wrong confirmation,
// invalid JSON and an unknown node.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"saopanel/internal/core/audit"
	"saopanel/internal/core/nodehub"
)

type apiAuditRecorder struct {
	mu     sync.Mutex
	events []audit.Event
}

func (r *apiAuditRecorder) Emit(_ context.Context, ev audit.Event) {
	r.mu.Lock()
	r.events = append(r.events, ev)
	r.mu.Unlock()
}

func (r *apiAuditRecorder) list() []audit.Event {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]audit.Event(nil), r.events...)
}

func forceLease(t *testing.T, h http.Handler, cookie *http.Cookie, id, body string) *httptest.ResponseRecorder {
	t.Helper()
	return doJSON(t, h, http.MethodPost, "/api/nodes/"+id+"/writer-lease/force", body, cookie, "")
}

func TestNodeWriterLeaseForceMovesLeaseAndAudits(t *testing.T) {
	h, _, reg, db := newNodesAPI(t)
	admin := rbacLoginCookie(t, h, "admin", "saopanel2026")
	createNodes(t, h, admin, "n1")
	ctx := context.Background()
	previous, err := reg.AcquireWriterLease(ctx, "n1", "panel-b", 90*time.Second)
	if err != nil {
		t.Fatalf("seed lease: %v", err)
	}

	recorder := &apiAuditRecorder{}
	audit.SetSink(recorder)
	t.Cleanup(func() { audit.SetSink(audit.NewLogSink(nil)) })

	rec := forceLease(t, h, admin, "n1", `{"confirm":"n1"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("force = %d: %s", rec.Code, rec.Body.String())
	}
	var body nodeWriterLeaseForceResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	assertForcedLease(t, body.Lease, previous)

	var holder string
	var epoch int64
	if err := db.SQL().QueryRow(
		`SELECT holder_panel_id, epoch FROM node_writer_leases WHERE node_id = 'n1'`).
		Scan(&holder, &epoch); err != nil {
		t.Fatal(err)
	}
	if holder != "panel-test" || epoch != previous.Epoch+1 {
		t.Fatalf("stored lease = %q/%d", holder, epoch)
	}

	// GET /api/nodes carries the new holder so a card can render it without a
	// second request.
	view := findNodeView(t, listNodes(t, h, admin).Nodes, "n1")
	if view.WriterLease == nil || view.WriterLease.HolderPanelID != "panel-test" ||
		view.WriterLease.Epoch != previous.Epoch+1 || view.WriterLease.Expired {
		t.Fatalf("listed writer_lease = %+v", view.WriterLease)
	}
	assertForceAudit(t, recorder, previous)
}

// assertForcedLease pins the response body: this panel holds the lease with the
// next epoch and a fresh full TTL.
func assertForcedLease(t *testing.T, lease nodeWriterLeaseJSON, previous nodehub.WriterLease) {
	t.Helper()
	if lease.NodeID != "n1" || lease.HolderPanelID != "panel-test" ||
		lease.Epoch != previous.Epoch+1 {
		t.Fatalf("lease = %+v, want panel-test epoch %d", lease, previous.Epoch+1)
	}
	expires, err := time.Parse(time.RFC3339, lease.ExpiresAt)
	if err != nil || expires.Before(time.Now().Add(60*time.Second)) {
		t.Fatalf("expires_at = %q (%v), want about 90s out", lease.ExpiresAt, err)
	}
}

// assertForceAudit is the security fact: the repository records the
// authenticated username, not an agent-supplied string.
func assertForceAudit(t *testing.T, recorder *apiAuditRecorder, previous nodehub.WriterLease) {
	t.Helper()
	assertForceLeaseAudit(t, recorder.list(), previous.Epoch+1)
}

// assertForceLeaseAudit pins the single audit event of a forced takeover: the
// principal, the node and both holders. Kept out of the test body so the
// contract test stays inside the line budget.
func assertForceLeaseAudit(t *testing.T, events []audit.Event, epoch int64) {
	t.Helper()
	if len(events) != 1 {
		t.Fatalf("audit events = %d, want 1", len(events))
	}
	ev := events[0]
	if ev.Event != "node.writer_lease_force" || ev.Module != "nodehub" || ev.Actor != "admin" {
		t.Fatalf("audit header = %q/%q/%q", ev.Event, ev.Module, ev.Actor)
	}
	if ev.Extra["node_id"] != "n1" || ev.Extra["holder_panel_id"] != "panel-test" ||
		ev.Extra["previous_holder"] != "panel-b" || ev.Extra["epoch"] != epoch {
		t.Fatalf("audit extra = %+v", ev.Extra)
	}
}

// findNodeView returns the view of id or fails.
func findNodeView(t *testing.T, views []nodehub.NodeView, id string) nodehub.NodeView {
	t.Helper()
	for _, v := range views {
		if v.ID == id {
			return v
		}
	}
	t.Fatalf("node %q missing from list", id)
	return nodehub.NodeView{}
}

func TestNodeWriterLeaseForceRejectsBadConfirmation(t *testing.T) {
	h, _, _, _ := newNodesAPI(t)
	admin := rbacLoginCookie(t, h, "admin", "saopanel2026")
	createNodes(t, h, admin, "n1")

	cases := []struct{ name, body, code string }{
		{"missing", `{}`, "confirm_required"},
		{"empty", `{"confirm":"  "}`, "confirm_required"},
		{"other node", `{"confirm":"n2"}`, "confirm_mismatch"},
		{"invalid json", `not json`, "invalid_json"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := forceLease(t, h, admin, "n1", tc.body)
			if rec.Code != http.StatusUnprocessableEntity {
				t.Fatalf("status = %d, want 422: %s", rec.Code, rec.Body.String())
			}
			if code := decodedErrorCode(t, rec); code != tc.code {
				t.Fatalf("code = %q, want %q", code, tc.code)
			}
		})
	}
}

func TestNodeWriterLeaseForceGatesAndUnknownNode(t *testing.T) {
	h, _, _, _ := newNodesAPI(t)
	admin := rbacLoginCookie(t, h, "admin", "saopanel2026")
	createNodes(t, h, admin, "n1")
	operator := rbacLoginCookie(t, h, "alice", "Operator#12345")

	if rec := forceLease(t, h, nil, "n1", `{"confirm":"n1"}`); rec.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous force = %d, want 401", rec.Code)
	}
	rec := forceLease(t, h, operator, "n1", `{"confirm":"n1"}`)
	if rec.Code != http.StatusForbidden || decodedErrorCode(t, rec) != "admin_required" {
		t.Fatalf("operator force = %d: %s", rec.Code, rec.Body.String())
	}

	rec = forceLease(t, h, admin, "ghost", `{"confirm":"ghost"}`)
	if rec.Code != http.StatusNotFound || decodedErrorCode(t, rec) != "node_not_found" {
		t.Fatalf("unknown node force = %d: %s", rec.Code, rec.Body.String())
	}
}

// TestNodeWriterLeaseForceRequiresCSRF pins the double-submit pair on this
// route: an admin cookie alone is not enough for a takeover.
func TestNodeWriterLeaseForceRequiresCSRF(t *testing.T) {
	h, _, _, _ := newNodesAPI(t)
	admin := rbacLoginCookie(t, h, "admin", "saopanel2026")
	createNodes(t, h, admin, "n1")

	req := httptest.NewRequest(http.MethodPost,
		"/api/nodes/n1/writer-lease/force", strings.NewReader(`{"confirm":"n1"}`))
	req.AddCookie(admin)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden || decodedErrorCode(t, rec) != "csrf_invalid" {
		t.Fatalf("force without CSRF = %d: %s", rec.Code, rec.Body.String())
	}
}
