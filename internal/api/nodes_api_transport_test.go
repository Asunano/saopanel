package api

// P8-7 api_transport admin switch: desired-state write, home-only loopback,
// explicit restart flag. These tests pin the admin gate, typed confirmation,
// transport validation, the 404, the home restriction and the two neighbours
// (entry fields and the writer lease) the route must not touch.

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"saopanel/internal/core/audit"
	"saopanel/internal/core/nodehub"
	"saopanel/internal/core/store"
)

func putAPITransport(t *testing.T, h http.Handler, cookie *http.Cookie, id, body string) *httptest.ResponseRecorder {
	t.Helper()
	return doJSON(t, h, http.MethodPut, "/api/nodes/"+id+"/api-transport", body, cookie, "")
}

func TestNodeAPITransportRequiresAdminAndConfirmation(t *testing.T) {
	h, _, _, _ := newNodesAPI(t)
	admin := rbacLoginCookie(t, h, "admin", "saopanel2026")
	operator := rbacLoginCookie(t, h, "alice", "Operator#12345")
	createNodes(t, h, admin, "n1")

	if rec := putAPITransport(t, h, nil, "n1", `{"transport":"tunnel","confirm":"n1"}`); rec.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous = %d, want 401", rec.Code)
	}
	if rec := putAPITransport(t, h, operator, "n1", `{"transport":"tunnel","confirm":"n1"}`); rec.Code != http.StatusForbidden ||
		decodedErrorCode(t, rec) != "admin_required" {
		t.Fatalf("operator = %d: %s", rec.Code, rec.Body.String())
	}
	// CSRF is the existing global middleware, not a route-local check.
	req := httptest.NewRequest(http.MethodPut, "/api/nodes/n1/api-transport",
		strings.NewReader(`{"transport":"tunnel","confirm":"n1"}`))
	req.AddCookie(admin)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "csrf_invalid") {
		t.Fatalf("admin PUT without CSRF = %d: %s", rec.Code, rec.Body.String())
	}

	cases := []struct{ name, id, body, code string }{
		{"invalid json", "n1", `{`, "invalid_json"},
		{"missing transport", "n1", `{"confirm":"n1"}`, "invalid_api_transport"},
		{"unknown transport", "n1", `{"transport":"carrier-pigeon","confirm":"n1"}`, "invalid_api_transport"},
		{"missing confirm", "n1", `{"transport":"tunnel"}`, "confirm_required"},
		{"wrong confirm", "n1", `{"transport":"tunnel","confirm":"n2"}`, "confirm_mismatch"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := putAPITransport(t, h, admin, tc.id, tc.body)
			if rec.Code != http.StatusUnprocessableEntity {
				t.Fatalf("status = %d, want 422: %s", rec.Code, rec.Body.String())
			}
			if code := decodedErrorCode(t, rec); code != tc.code {
				t.Fatalf("code = %q, want %q", code, tc.code)
			}
		})
	}
	if rec := putAPITransport(t, h, admin, "ghost", `{"transport":"tunnel","confirm":"ghost"}`); rec.Code != http.StatusNotFound ||
		decodedErrorCode(t, rec) != "node_not_found" {
		t.Fatalf("unknown node = %d: %s", rec.Code, rec.Body.String())
	}
}

func TestNodeAPITransportPersistsAndKeepsNeighbours(t *testing.T) {
	h, _, _, db := newNodesAPI(t)
	admin := rbacLoginCookie(t, h, "admin", "saopanel2026")
	createNodes(t, h, admin, "n1", "n2")
	setHome(t, h, admin, "n1", http.StatusOK)
	if rec := putEntryMode(t, h, admin, "n2",
		`{"mode":"direct","public_url":"https://panel-b.example.com"}`); rec.Code != http.StatusOK {
		t.Fatalf("seed entry = %d: %s", rec.Code, rec.Body.String())
	}
	if _, err := db.SQL().Exec(
		`INSERT INTO node_writer_leases (node_id, holder_panel_id, epoch, expires_at)
		 VALUES ('n2', 'panel-test', 3, 9999999999)`); err != nil {
		t.Fatal(err)
	}

	recorder := &apiAuditRecorder{}
	audit.SetSink(recorder)
	t.Cleanup(func() { audit.SetSink(audit.NewLogSink(nil)) })

	rec := putAPITransport(t, h, admin, "n2", `{"transport":" tunnel ","confirm":" n2 "}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("tunnel = %d: %s", rec.Code, rec.Body.String())
	}
	var body nodeAPITransportResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if !body.RestartRequired {
		t.Fatal("restart_required = false; the agent listener/config is deployment input")
	}
	if body.Node.APITransport != nodehub.APITransportTunnel {
		t.Fatalf("response transport = %q", body.Node.APITransport)
	}
	assertAPITransportPersisted(t, h, admin, db, recorder)

	if rec := putAPITransport(t, h, admin, "n2", `{"transport":"mtls","confirm":"n2"}`); rec.Code != http.StatusOK {
		t.Fatalf("mtls = %d: %s", rec.Code, rec.Body.String())
	}
	if got := nodeByID(t, h, admin, "n2"); got.APITransport != nodehub.APITransportMTLS {
		t.Fatalf("mtls view = %q", got.APITransport)
	}
}

// assertAPITransportPersisted pins the write and its untouched neighbours: the
// durable row, the node view, the entry fields, the control anchor, the writer
// lease and the audit record.
func assertAPITransportPersisted(t *testing.T, h http.Handler, admin *http.Cookie, db *store.DB, recorder *apiAuditRecorder) {
	t.Helper()
	var stored string
	if err := db.SQL().QueryRow(
		`SELECT api_transport FROM nodes WHERE node_id = 'n2'`).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if stored != nodehub.APITransportTunnel {
		t.Fatalf("persisted transport = %q, want tunnel", stored)
	}
	got := nodeByID(t, h, admin, "n2")
	if got.APITransport != nodehub.APITransportTunnel ||
		got.EntryMode != nodehub.EntryModeDirect ||
		got.PublicURL != "https://panel-b.example.com" || got.ControlPanelID != "" {
		t.Fatalf("node view = %+v", got)
	}
	var leases int
	if err := db.SQL().QueryRow(
		`SELECT COUNT(1) FROM node_writer_leases WHERE node_id = 'n2'`).Scan(&leases); err != nil {
		t.Fatal(err)
	}
	if leases != 1 {
		t.Fatalf("transport switch changed %d lease row(s)", leases)
	}
	assertAPITransportAudit(t, recorder, "n2", nodehub.APITransportLoopback, nodehub.APITransportTunnel)
}

func assertAPITransportAudit(t *testing.T, recorder *apiAuditRecorder, id, previous, next string) {
	t.Helper()
	for _, ev := range recorder.list() {
		if ev.Event != "node.api_transport" {
			continue
		}
		if ev.Extra["node_id"] != id || ev.Extra["previous_transport"] != previous ||
			ev.Extra["transport"] != next {
			t.Fatalf("audit extra = %+v", ev.Extra)
		}
		if ev.Extra["restart_required"] != true {
			t.Fatalf("audit restart_required = %v", ev.Extra["restart_required"])
		}
		return
	}
	t.Fatal("no node.api_transport audit event")
}

func TestNodeAPITransportLoopbackRequiresHome(t *testing.T) {
	h, _, _, _ := newNodesAPI(t)
	admin := rbacLoginCookie(t, h, "admin", "saopanel2026")
	createNodes(t, h, admin, "n1", "n2")
	setHome(t, h, admin, "n1", http.StatusOK)

	// A remote node cannot be pointed at a loopback address that exists on the
	// panel, not on that node. The rejected write leaves the row unchanged.
	if rec := putAPITransport(t, h, admin, "n2", `{"transport":"tunnel","confirm":"n2"}`); rec.Code != http.StatusOK {
		t.Fatalf("seed tunnel = %d: %s", rec.Code, rec.Body.String())
	}
	rec := putAPITransport(t, h, admin, "n2", `{"transport":"loopback","confirm":"n2"}`)
	if rec.Code != http.StatusUnprocessableEntity || decodedErrorCode(t, rec) != "loopback_requires_home" {
		t.Fatalf("remote loopback = %d: %s", rec.Code, rec.Body.String())
	}
	if got := nodeByID(t, h, admin, "n2"); got.APITransport != nodehub.APITransportTunnel {
		t.Fatalf("rejected write changed transport to %q", got.APITransport)
	}

	// The home node may keep the panel-local fallback.
	rec = putAPITransport(t, h, admin, "n1", `{"transport":"loopback","confirm":"n1"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("home loopback = %d: %s", rec.Code, rec.Body.String())
	}

	// With no home selected the panel cannot prove co-location, so loopback is
	// refused until an operator names one.
	setHome(t, h, admin, "", http.StatusOK)
	rec = putAPITransport(t, h, admin, "n1", `{"transport":"loopback","confirm":"n1"}`)
	if rec.Code != http.StatusUnprocessableEntity || decodedErrorCode(t, rec) != "loopback_requires_home" {
		t.Fatalf("no-home loopback = %d: %s", rec.Code, rec.Body.String())
	}
}

func TestNodeAPITransportViewFields(t *testing.T) {
	h, _, _, _ := newNodesAPI(t)
	admin := rbacLoginCookie(t, h, "admin", "saopanel2026")
	createNodes(t, h, admin, "n1")
	setHome(t, h, admin, "n1", http.StatusOK)

	raw := doJSON(t, h, http.MethodGet, "/api/nodes", "", admin, "").Body.String()
	for _, field := range []string{`"api_transport":"loopback"`, `"home":true`} {
		if !strings.Contains(raw, field) {
			t.Fatalf("GET /api/nodes misses %s: %s", field, raw)
		}
	}
	got := nodeByID(t, h, admin, "n1")
	if got.APITransport != nodehub.APITransportLoopback || !got.Home {
		t.Fatalf("view = %+v, want loopback/home", got)
	}
}
