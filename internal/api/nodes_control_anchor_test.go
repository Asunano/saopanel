package api

// P8-4b2b operational control anchor: an admin records the desired control
// panel and the response always says restart_required. The endpoint never
// claims to have moved a live agent, so the tests pin four things: the admin
// gate, the typed node-id confirmation, the writer-lease conflict, and the
// persisted control_panel_id.

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"saopanel/internal/core/nodehub"
)

func putControlAnchor(t *testing.T, h http.Handler, cookie *http.Cookie, id, body string) *httptest.ResponseRecorder {
	t.Helper()
	return doJSON(t, h, http.MethodPut, "/api/nodes/"+id+"/control-anchor", body, cookie, "")
}

func TestControlAnchorRequiresAdminAndConfirmation(t *testing.T) {
	h, _, _, _ := newNodesAPI(t)
	admin := rbacLoginCookie(t, h, "admin", "saopanel2026")
	operator := rbacLoginCookie(t, h, "alice", "Operator#12345")
	createNodes(t, h, admin, "n1")

	if rec := putControlAnchor(t, h, nil, "n1", `{"panel_id":"panel-b","confirm":"n1"}`); rec.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous = %d, want 401", rec.Code)
	}
	if rec := putControlAnchor(t, h, operator, "n1", `{"panel_id":"panel-b","confirm":"n1"}`); rec.Code != http.StatusForbidden ||
		decodedErrorCode(t, rec) != "admin_required" {
		t.Fatalf("operator = %d: %s", rec.Code, rec.Body.String())
	}

	cases := []struct{ name, id, body, code string }{
		{"missing panel", "n1", `{"confirm":"n1"}`, "panel_id_required"},
		{"blank panel", "n1", `{"panel_id":"  ","confirm":"n1"}`, "panel_id_required"},
		{"missing confirm", "n1", `{"panel_id":"panel-b"}`, "confirm_required"},
		{"wrong confirm", "n1", `{"panel_id":"panel-b","confirm":"n2"}`, "confirm_mismatch"},
		{"invalid json", "n1", `{`, "invalid_json"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := putControlAnchor(t, h, admin, tc.id, tc.body)
			if rec.Code != http.StatusUnprocessableEntity {
				t.Fatalf("status = %d, want 422: %s", rec.Code, rec.Body.String())
			}
			if code := decodedErrorCode(t, rec); code != tc.code {
				t.Fatalf("code = %q, want %q", code, tc.code)
			}
		})
	}
	if rec := putControlAnchor(t, h, admin, "ghost", `{"panel_id":"panel-b","confirm":"ghost"}`); rec.Code != http.StatusNotFound ||
		decodedErrorCode(t, rec) != "node_not_found" {
		t.Fatalf("unknown node = %d: %s", rec.Code, rec.Body.String())
	}
}

func TestControlAnchorPersistsAndRequiresRestart(t *testing.T) {
	h, _, _, db := newNodesAPI(t)
	admin := rbacLoginCookie(t, h, "admin", "saopanel2026")
	createNodes(t, h, admin, "n1")

	rec := putControlAnchor(t, h, admin, "n1", `{"panel_id":" panel-b ","confirm":" n1 "}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("anchor = %d: %s", rec.Code, rec.Body.String())
	}
	var body nodeControlAnchorResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if !body.RestartRequired {
		t.Fatal("restart_required = false; the endpoint cannot move a live agent")
	}
	if body.Node.ControlPanelID != "panel-b" {
		t.Fatalf("node control panel = %q", body.Node.ControlPanelID)
	}
	var control string
	if err := db.SQL().QueryRow(
		`SELECT COALESCE(control_panel_id, '') FROM nodes WHERE node_id = 'n1'`).Scan(&control); err != nil {
		t.Fatal(err)
	}
	if control != "panel-b" {
		t.Fatalf("persisted control panel = %q, want panel-b", control)
	}
	// The entry itself is untouched: this endpoint only moves the anchor.
	if got := nodeByID(t, h, admin, "n1"); got.EntryMode != nodehub.EntryModeRelay ||
		got.PublicURL != "" || got.RelayHost != "" {
		t.Fatalf("anchor changed the entry row: %+v", got)
	}
}

func TestControlAnchorReleasesOwnLease(t *testing.T) {
	h, _, _, db := newNodesAPI(t)
	admin := rbacLoginCookie(t, h, "admin", "saopanel2026")
	createNodes(t, h, admin, "n1")
	if _, err := db.SQL().Exec(
		`INSERT INTO node_writer_leases (node_id, holder_panel_id, epoch, expires_at)
		 VALUES ('n1', 'panel-test', 4, 9999999999)`); err != nil {
		t.Fatal(err)
	}

	rec := putControlAnchor(t, h, admin, "n1", `{"panel_id":"panel-b","confirm":"n1"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("anchor = %d: %s", rec.Code, rec.Body.String())
	}
	var body nodeControlAnchorResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if !body.RestartRequired || body.Node.ControlPanelID != "panel-b" {
		t.Fatalf("response = %+v", body)
	}
	var n int
	if err := db.SQL().QueryRow(
		`SELECT COUNT(1) FROM node_writer_leases WHERE node_id = 'n1'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("lease row still present (%d), want released", n)
	}
}

func TestControlAnchorRejectsForeignLease(t *testing.T) {
	h, _, _, db := newNodesAPI(t)
	admin := rbacLoginCookie(t, h, "admin", "saopanel2026")
	createNodes(t, h, admin, "n1")
	if _, err := db.SQL().Exec(
		`INSERT INTO node_writer_leases (node_id, holder_panel_id, epoch, expires_at)
		 VALUES ('n1', 'panel-b', 7, 9999999999)`); err != nil {
		t.Fatal(err)
	}

	rec := putControlAnchor(t, h, admin, "n1", `{"panel_id":"panel-c","confirm":"n1"}`)
	if rec.Code != http.StatusLocked {
		t.Fatalf("foreign lease = %d, want 423: %s", rec.Code, rec.Body.String())
	}
	if code := decodedErrorCode(t, rec); code != "node_write_lease_conflict" {
		t.Fatalf("code = %q", code)
	}
	var body errorEnvelope
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Error.HolderPanelID != "panel-b" || body.Error.Epoch != 7 {
		t.Fatalf("conflict body = %+v", body.Error)
	}
	var control string
	if err := db.SQL().QueryRow(
		`SELECT COALESCE(control_panel_id, '') FROM nodes WHERE node_id = 'n1'`).Scan(&control); err != nil {
		t.Fatal(err)
	}
	if control != "" {
		t.Fatalf("conflict still persisted control panel %q", control)
	}
}
