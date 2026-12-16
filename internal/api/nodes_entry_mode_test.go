package api

// P8-4b2b entry-mode API: one explicit user entry per node (relay | direct).
// Relay-Panel is relay + an independent relay_host; the public_url is its
// proxy target. These tests pin validation, the two untouched neighbours (the
// legacy transport field and the writer lease) and Host uniqueness.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"saopanel/internal/core/nodehub"
	"saopanel/internal/core/store"
)

func putEntryMode(t *testing.T, h http.Handler, cookie *http.Cookie, id, body string) *httptest.ResponseRecorder {
	t.Helper()
	return doJSON(t, h, http.MethodPut, "/api/nodes/"+id+"/entry-mode", body, cookie, "")
}

func nodeByID(t *testing.T, h http.Handler, admin *http.Cookie, id string) nodehub.NodeView {
	t.Helper()
	for _, node := range listNodes(t, h, admin).Nodes {
		if node.ID == id {
			return node
		}
	}
	t.Fatalf("node %s not listed", id)
	return nodehub.NodeView{}
}

func assertNodeEntry(t *testing.T, h http.Handler, admin *http.Cookie, id, mode, publicURL, relayHost string) {
	t.Helper()
	got := nodeByID(t, h, admin, id)
	if got.EntryMode != mode || got.PublicURL != publicURL || got.RelayHost != relayHost {
		t.Fatalf("entry row = %+v, want %s/%q/%q", got, mode, publicURL, relayHost)
	}
}

// assertEntryEnvelope checks the single-node response, not just the GET view.
func assertEntryEnvelope(t *testing.T, rec *httptest.ResponseRecorder, id, mode, publicURL, relayHost string) {
	t.Helper()
	var saved nodeEnvelope
	if err := json.Unmarshal(rec.Body.Bytes(), &saved); err != nil {
		t.Fatal(err)
	}
	if saved.Node.ID != id || saved.Node.EntryMode != mode ||
		saved.Node.PublicURL != publicURL || saved.Node.RelayHost != relayHost {
		t.Fatalf("saved view = %+v", saved.Node)
	}
}

func TestNodeEntryModeAPIContract(t *testing.T) {
	h, _, _, _ := newNodesAPI(t)
	admin := rbacLoginCookie(t, h, "admin", "saopanel2026")
	createNodes(t, h, admin, "n1")

	// Defaults are relay with no Host/URL, and every key is present in JSON.
	raw := doJSON(t, h, http.MethodGet, "/api/nodes", "", admin, "").Body.String()
	for _, field := range []string{`"entry_mode":"relay"`, `"public_url":""`, `"relay_host":""`} {
		if !strings.Contains(raw, field) {
			t.Fatalf("GET /api/nodes misses %s: %s", field, raw)
		}
	}

	// direct: URL required, relay_host cleared even when the body sends one.
	rec := putEntryMode(t, h, admin, "n1",
		`{"mode":"direct","public_url":" https://panel-b.example.com/saopanel ","relay_host":"relay-b.example.com"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("direct = %d: %s", rec.Code, rec.Body.String())
	}
	assertEntryEnvelope(t, rec, "n1", nodehub.EntryModeDirect,
		"https://panel-b.example.com/saopanel", "")
	assertNodeEntry(t, h, admin, "n1", nodehub.EntryModeDirect,
		"https://panel-b.example.com/saopanel", "")

	// relay + Host is Relay-Panel: the Host is canonicalised and the URL is the
	// proxy target.
	rec = putEntryMode(t, h, admin, "n1",
		`{"mode":"relay","public_url":" http://10.0.0.2:8080 ","relay_host":" Relay-B.Example.COM "}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("relay+host = %d: %s", rec.Code, rec.Body.String())
	}
	assertNodeEntry(t, h, admin, "n1", nodehub.EntryModeRelay,
		"http://10.0.0.2:8080", "relay-b.example.com")

	// relay without a Host is Relay-Agent and clears both the Host and URL.
	if rec := putEntryMode(t, h, admin, "n1", `{"mode":"relay","public_url":"http://stale:9"}`); rec.Code != http.StatusOK {
		t.Fatalf("relay agent = %d: %s", rec.Code, rec.Body.String())
	}
	assertNodeEntry(t, h, admin, "n1", nodehub.EntryModeRelay, "", "")

	// A Host without its proxy target is refused, and the previous row stays.
	if rec := putEntryMode(t, h, admin, "n1",
		`{"mode":"relay","relay_host":"relay-b.example.com"}`); rec.Code != http.StatusUnprocessableEntity ||
		decodedErrorCode(t, rec) != "public_url_required" {
		t.Fatalf("host without URL = %d: %s", rec.Code, rec.Body.String())
	}
	assertNodeEntry(t, h, admin, "n1", nodehub.EntryModeRelay, "", "")

	// A rejected direct save leaves the previous relay row intact.
	if rec := putEntryMode(t, h, admin, "n1", `{"mode":"direct"}`); rec.Code != http.StatusUnprocessableEntity ||
		decodedErrorCode(t, rec) != "public_url_required" {
		t.Fatalf("direct without URL = %d: %s", rec.Code, rec.Body.String())
	}
	assertNodeEntry(t, h, admin, "n1", nodehub.EntryModeRelay, "", "")
}

func TestNodeEntryModeRelayHostValidation(t *testing.T) {
	h, _, _, _ := newNodesAPI(t)
	admin := rbacLoginCookie(t, h, "admin", "saopanel2026")
	createNodes(t, h, admin, "n1", "n2")

	cases := []struct{ name, host, code string }{
		{"scheme", "https://relay-b.example.com", "invalid_relay_host"},
		{"path", "relay-b.example.com/ui", "invalid_relay_host"},
		{"userinfo", "user@relay-b.example.com", "invalid_relay_host"},
		{"query", "relay-b.example.com?x=1", "invalid_relay_host"},
		{"fragment", "relay-b.example.com#x", "invalid_relay_host"},
		{"ip address", "127.0.0.1", "invalid_relay_host"},
		{"bad label", "relay_b.example.com", "invalid_relay_host"},
		{"port zero", "relay-b.example.com:0", "invalid_relay_host"},
		{"port too high", "relay-b.example.com:70000", "invalid_relay_host"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			body := `{"mode":"relay","public_url":"http://10.0.0.2:8080","relay_host":"` + tc.host + `"}`
			rec := putEntryMode(t, h, admin, "n1", body)
			if rec.Code != http.StatusUnprocessableEntity {
				t.Fatalf("status = %d, want 422: %s", rec.Code, rec.Body.String())
			}
			if code := decodedErrorCode(t, rec); code != tc.code {
				t.Fatalf("code = %q, want %q", code, tc.code)
			}
		})
	}

	// A bare single-label Host and host:port are both allowed.
	if rec := putEntryMode(t, h, admin, "n1",
		`{"mode":"relay","public_url":"http://10.0.0.2:8080","relay_host":"relay-b"}`); rec.Code != http.StatusOK {
		t.Fatalf("single-label host = %d: %s", rec.Code, rec.Body.String())
	}
	if rec := putEntryMode(t, h, admin, "n1",
		`{"mode":"relay","public_url":"http://10.0.0.2:8080","relay_host":"relay-b.example.com:8443"}`); rec.Code != http.StatusOK {
		t.Fatalf("host:port = %d: %s", rec.Code, rec.Body.String())
	}
	assertNodeEntry(t, h, admin, "n1", nodehub.EntryModeRelay,
		"http://10.0.0.2:8080", "relay-b.example.com:8443")

	// Same routing key (port is not part of Host matching) is a conflict.
	rec := putEntryMode(t, h, admin, "n2",
		`{"mode":"relay","public_url":"http://10.0.0.3:8080","relay_host":"RELAY-B.EXAMPLE.COM"}`)
	if rec.Code != http.StatusConflict || decodedErrorCode(t, rec) != "relay_host_conflict" {
		t.Fatalf("duplicate host = %d: %s", rec.Code, rec.Body.String())
	}
	assertNodeEntry(t, h, admin, "n2", nodehub.EntryModeRelay, "", "")
}

// seedEntryModeNeighbors writes the legacy transport, the control anchor and a
// live lease, then reloads the registry so the API sees the same row.
func seedEntryModeNeighbors(t *testing.T, db *store.DB, reg *nodehub.Registry) {
	t.Helper()
	if _, err := db.SQL().Exec(
		`UPDATE nodes SET transport = 'forward', control_panel_id = 'panel-b' WHERE node_id = 'n1'`); err != nil {
		t.Fatalf("seed node fields: %v", err)
	}
	if _, err := db.SQL().Exec(
		`INSERT INTO node_writer_leases (node_id, holder_panel_id, epoch, expires_at)
		 VALUES ('n1', 'panel-a', 3, 9999999999)`); err != nil {
		t.Fatalf("seed lease: %v", err)
	}
	if err := reg.Load(context.Background()); err != nil {
		t.Fatalf("reload registry: %v", err)
	}
}

func TestNodeEntryModeLeavesControlAndLease(t *testing.T) {
	h, _, reg, db := newNodesAPI(t)
	admin := rbacLoginCookie(t, h, "admin", "saopanel2026")
	createNodes(t, h, admin, "n1")
	seedEntryModeNeighbors(t, db, reg)

	body := `{"mode":"relay","public_url":"http://10.0.0.2:8080","relay_host":"relay-b.example.com"}`
	if rec := putEntryMode(t, h, admin, "n1", body); rec.Code != http.StatusOK {
		t.Fatalf("relay = %d: %s", rec.Code, rec.Body.String())
	}
	var transport, control, holder string
	var nodeEpoch, leaseEpoch int64
	if err := db.SQL().QueryRow(
		`SELECT COALESCE(transport, ''), COALESCE(control_panel_id, ''), writer_epoch
		 FROM nodes WHERE node_id = 'n1'`).Scan(&transport, &control, &nodeEpoch); err != nil {
		t.Fatal(err)
	}
	if err := db.SQL().QueryRow(
		`SELECT holder_panel_id, epoch FROM node_writer_leases WHERE node_id = 'n1'`).Scan(&holder, &leaseEpoch); err != nil {
		t.Fatal(err)
	}
	if transport != "forward" || control != "panel-b" || holder != "panel-a" || leaseEpoch != 3 {
		t.Fatalf("neighbours changed: transport=%q control=%q holder=%q leaseEpoch=%d",
			transport, control, holder, leaseEpoch)
	}
	// The legacy field is still published on the list view.
	raw := doJSON(t, h, http.MethodGet, "/api/nodes", "", admin, "").Body.String()
	if !strings.Contains(raw, `"transport":"forward"`) {
		t.Fatalf("GET /api/nodes lost the legacy transport: %s", raw)
	}
}

func TestNodeEntryModeValidationAndGates(t *testing.T) {
	h, _, _, _ := newNodesAPI(t)
	admin := rbacLoginCookie(t, h, "admin", "saopanel2026")
	operator := rbacLoginCookie(t, h, "alice", "Operator#12345")
	createNodes(t, h, admin, "n1")

	cases := []struct{ name, id, body, code string }{
		{"mode missing", "n1", `{"public_url":"https://b.example.com"}`, "entry_mode_required"},
		{"mode invalid", "n1", `{"mode":"prefer_direct"}`, "invalid_entry_mode"},
		{"relative URL", "n1", `{"mode":"direct","public_url":"/saopanel"}`, "invalid_public_url"},
		{"wrong scheme", "n1", `{"mode":"direct","public_url":"ftp://b.example.com"}`, "invalid_public_url"},
		{"empty host", "n1", `{"mode":"direct","public_url":"https://"}`, "invalid_public_url"},
		{"credentials", "n1", `{"mode":"direct","public_url":"https://u:p@b.example.com"}`, "invalid_public_url"},
		{"relay target query", "n1",
			`{"mode":"relay","relay_host":"relay-b.example.com","public_url":"https://b.example.com/?x=1"}`, "invalid_public_url"},
		{"relay target fragment", "n1",
			`{"mode":"relay","relay_host":"relay-b.example.com","public_url":"https://b.example.com/#x"}`, "invalid_public_url"},
		{"invalid json", "n1", `{`, "invalid_json"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := putEntryMode(t, h, admin, tc.id, tc.body)
			if rec.Code != http.StatusUnprocessableEntity {
				t.Fatalf("status = %d, want 422: %s", rec.Code, rec.Body.String())
			}
			if code := decodedErrorCode(t, rec); code != tc.code {
				t.Fatalf("code = %q, want %q", code, tc.code)
			}
		})
	}

	if rec := putEntryMode(t, h, admin, "ghost", `{"mode":"relay"}`); rec.Code != http.StatusNotFound ||
		decodedErrorCode(t, rec) != "node_not_found" {
		t.Fatalf("unknown node = %d: %s", rec.Code, rec.Body.String())
	}

	if rec := putEntryMode(t, h, operator, "n1", `{"mode":"direct","public_url":"https://b.example.com"}`); rec.Code != http.StatusForbidden ||
		decodedErrorCode(t, rec) != "admin_required" {
		t.Fatalf("operator = %d: %s", rec.Code, rec.Body.String())
	}
	if got := nodeByID(t, h, admin, "n1"); got.EntryMode != nodehub.EntryModeRelay ||
		got.PublicURL != "" || got.RelayHost != "" {
		t.Fatalf("operator write changed the row: %+v", got)
	}
}
