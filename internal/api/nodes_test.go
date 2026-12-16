package api

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"saopanel/internal/auth"
	"saopanel/internal/core/nodehub"
	"saopanel/internal/core/store"
	"saopanel/pkg/protocol"
)

type fakeNodes struct{ list []nodehub.NodeView }

func (f fakeNodes) List() []nodehub.NodeView    { return f.list }
func (f fakeNodes) OfflineAfter() time.Duration { return 30 * time.Second }

func TestNodesEndpoint(t *testing.T) {
	nodes := []nodehub.NodeView{
		{ID: "n1", Name: "web-1", Status: "online", LastSeenSec: 1.5},
		{ID: "n2", Name: "web-2", Status: "offline", LastSeenSec: 42},
	}
	// DevMode keeps these tests about the nodes endpoint, not about auth.
	srv := httptest.NewServer(New(Options{Nodes: fakeNodes{list: nodes}, DevMode: true}))
	defer srv.Close()

	resp, err := http.Get(srv.URL + "/api/nodes")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()

	var body nodesResponse
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if body.Count != 2 || len(body.Nodes) != 2 {
		t.Fatalf("count = %d, nodes = %d, want 2", body.Count, len(body.Nodes))
	}
	if body.Nodes[0].Status != "online" || body.Nodes[1].Status != "offline" {
		t.Fatalf("statuses = %q/%q", body.Nodes[0].Status, body.Nodes[1].Status)
	}
	if body.OfflineAfterSec != 30 {
		t.Fatalf("offline_after_sec = %d, want 30", body.OfflineAfterSec)
	}
}

// TestAgentRouteUpgrades proves the WebSocket survives the middleware chain:
// the access-log recorder must implement http.Hijacker or the upgrade dies with
// "response does not implement http.Hijacker".
func TestAgentRouteUpgrades(t *testing.T) {
	hub := nodehub.New(nodehub.Options{Token: "tok"})
	srv := httptest.NewServer(New(Options{Agent: http.HandlerFunc(hub.HandleWS)}))
	defer srv.Close()

	url := "ws" + strings.TrimPrefix(srv.URL, "http") + "/agent"
	conn, _, err := websocket.DefaultDialer.Dial(url, http.Header{"Authorization": {"Bearer tok"}})
	if err != nil {
		t.Fatalf("upgrade through middleware: %v", err)
	}
	defer conn.Close()

	if err := conn.WriteJSON(protocol.Frame{Type: protocol.TypeHello, Hello: &protocol.Hello{
		Protocol: protocol.Version, NodeID: "n1", Name: "web-1",
	}}); err != nil {
		t.Fatal(err)
	}
	conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	var f protocol.Frame
	if err := conn.ReadJSON(&f); err != nil {
		t.Fatalf("read welcome: %v", err)
	}
	if f.Type != protocol.TypeWelcome {
		t.Fatalf("frame = %q, want welcome", f.Type)
	}
}

// --- P1-5 CRUD tests -------------------------------------------------------

func newNodesAPI(t *testing.T) (http.Handler, *nodehub.Hub, *nodehub.Registry, *store.DB) {
	t.Helper()
	ctx := context.Background()
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "nodes.db"))
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	svc := auth.New(db.SQL())
	if _, err := svc.Setup(ctx, "admin", "saopanel2026"); err != nil {
		t.Fatalf("setup: %v", err)
	}
	if _, err := svc.CreateUser(ctx, "admin", auth.UserCreate{
		Username: "alice", Password: "Operator#12345", Role: "operator",
	}); err != nil {
		t.Fatalf("create operator: %v", err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	reg := nodehub.NewRegistry(nodehub.RegistryOptions{DB: db, Logger: logger})
	if err := reg.Load(ctx); err != nil {
		t.Fatalf("load registry: %v", err)
	}
	hub := nodehub.New(nodehub.Options{Logger: logger, Registry: reg})
	h := New(Options{Logger: logger, Auth: svc, Limiter: auth.NewLimiter(), Nodes: hub, PanelID: "panel-test"})
	return h, hub, reg, db
}

func listNodes(t *testing.T, h http.Handler, cookie *http.Cookie) nodesResponse {
	t.Helper()
	rec := doJSON(t, h, http.MethodGet, "/api/nodes", "", cookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/nodes = %d: %s", rec.Code, rec.Body.String())
	}
	var body nodesResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	return body
}

func TestNodesAPIAuthMatrix(t *testing.T) {
	h, _, _, _ := newNodesAPI(t)

	if rec := doJSON(t, h, http.MethodGet, "/api/nodes", "", nil, ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous GET = %d, want 401", rec.Code)
	}
	operator := rbacLoginCookie(t, h, "alice", "Operator#12345")
	if rec := doJSON(t, h, http.MethodGet, "/api/nodes", "", operator, ""); rec.Code != http.StatusOK {
		t.Fatalf("operator GET = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	if rec := doJSON(t, h, http.MethodPost, "/api/nodes",
		`{"node_id":"n1"}`, operator, ""); rec.Code != http.StatusForbidden {
		t.Fatalf("operator POST = %d, want 403", rec.Code)
	}
	if rec := doJSON(t, h, http.MethodDelete, "/api/nodes/n1?confirm=n1", "", operator, ""); rec.Code != http.StatusForbidden {
		t.Fatalf("operator DELETE = %d, want 403", rec.Code)
	}
	if rec := doJSON(t, h, http.MethodPut, "/api/nodes/home", `{"node_id":""}`, operator, ""); rec.Code != http.StatusForbidden {
		t.Fatalf("operator PUT home = %d, want 403", rec.Code)
	}

	admin := rbacLoginCookie(t, h, "admin", "saopanel2026")
	// CSRF is the existing global middleware, not a route-local check.
	req := httptest.NewRequest(http.MethodPost, "/api/nodes", strings.NewReader(`{"node_id":"n1"}`))
	req.AddCookie(admin)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "csrf_invalid") {
		t.Fatalf("admin POST without CSRF = %d: %s", rec.Code, rec.Body.String())
	}
	if rec := doJSON(t, h, http.MethodPost, "/api/nodes", `{"node_id":"n1"}`, admin, ""); rec.Code != http.StatusCreated {
		t.Fatalf("admin POST = %d: %s", rec.Code, rec.Body.String())
	}
}

func TestNodesAPICreateListAndNoSecrets(t *testing.T) {
	h, _, reg, db := newNodesAPI(t)
	admin := rbacLoginCookie(t, h, "admin", "saopanel2026")

	rec := doJSON(t, h, http.MethodPost, "/api/nodes",
		`{"node_id":"n1","name":"edge-1","hostname":"edge.local","labels":{"env":"prod"}}`, admin, "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST = %d: %s", rec.Code, rec.Body.String())
	}
	var created nodeEnvelope
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if created.Node.ID != "n1" || created.Node.Name != "edge-1" || created.Node.Hostname != "edge.local" {
		t.Fatalf("created = %+v", created.Node)
	}
	if created.Node.Lifecycle != "pending" || created.Node.Mode != "native" || created.Node.Status != "offline" {
		t.Fatalf("created lifecycle = %+v", created.Node)
	}
	if rec := doJSON(t, h, http.MethodPost, "/api/nodes", `{"node_id":"n1"}`, admin, ""); rec.Code != http.StatusConflict ||
		!strings.Contains(rec.Body.String(), "node_exists") {
		t.Fatalf("duplicate POST = %d: %s", rec.Code, rec.Body.String())
	}
	if rec := doJSON(t, h, http.MethodPost, "/api/nodes", `{"name":"no-id"}`, admin, ""); rec.Code != http.StatusBadRequest {
		t.Fatalf("POST without node_id = %d", rec.Code)
	}

	var enrollments int
	if err := db.SQL().QueryRow(`SELECT COUNT(1) FROM node_enrollments`).Scan(&enrollments); err != nil {
		t.Fatal(err)
	}
	if enrollments != 0 {
		t.Fatalf("POST created %d enrollment rows, want 0", enrollments)
	}

	// A credential row exists in the DB but must never reach the response.
	const secret = "sha256:deadbeefdeadbeef"
	if _, err := db.SQL().Exec(
		`UPDATE nodes SET credential_hash = ?, credential_prefix = 'saop_abc', credential_epoch = 3 WHERE node_id = 'n1'`,
		secret); err != nil {
		t.Fatal(err)
	}
	if err := reg.Load(context.Background()); err != nil {
		t.Fatal(err)
	}
	body := listNodes(t, h, admin)
	if body.Count != 1 || body.HomeNodeID != "" {
		t.Fatalf("list = %+v", body)
	}
	if body.Nodes[0].CredentialPrefix != "saop_abc" || body.Nodes[0].CredentialEpoch != 3 {
		t.Fatalf("safe credential fields = %+v", body.Nodes[0])
	}
	raw := doJSON(t, h, http.MethodGet, "/api/nodes", "", admin, "").Body.String()
	for _, forbidden := range []string{"credential_hash", "deadbeef", "token"} {
		if strings.Contains(strings.ToLower(raw), forbidden) {
			t.Fatalf("GET leaked %q: %s", forbidden, raw)
		}
	}
}

// createNodes POSTs every id with a matching name and requires 201.
func createNodes(t *testing.T, h http.Handler, admin *http.Cookie, ids ...string) {
	t.Helper()
	for _, id := range ids {
		body := `{"node_id":"` + id + `","name":"` + id + `"}`
		if rec := doJSON(t, h, http.MethodPost, "/api/nodes", body, admin, ""); rec.Code != http.StatusCreated {
			t.Fatalf("create %s = %d: %s", id, rec.Code, rec.Body.String())
		}
	}
}

// setHome points panel_settings.home_node_id at node and requires want. An empty
// node clears the home.
func setHome(t *testing.T, h http.Handler, admin *http.Cookie, node string, want int) {
	t.Helper()
	rec := doJSON(t, h, http.MethodPut, "/api/nodes/home", `{"node_id":"`+node+`"}`, admin, "")
	if rec.Code != want {
		t.Fatalf("PUT home %q = %d, want %d: %s", node, rec.Code, want, rec.Body.String())
	}
}

// deleteNode DELETEs id with confirm and requires want, plus the error code in
// the body when fragment is not empty.
func deleteNode(t *testing.T, h http.Handler, admin *http.Cookie, id, confirm string, want int, fragment string) {
	t.Helper()
	rec := doJSON(t, h, http.MethodDelete, "/api/nodes/"+id+"?confirm="+confirm, "", admin, "")
	if rec.Code != want {
		t.Fatalf("DELETE %s (confirm=%s) = %d, want %d: %s", id, confirm, rec.Code, want, rec.Body.String())
	}
	if fragment != "" && !strings.Contains(rec.Body.String(), fragment) {
		t.Fatalf("DELETE %s body = %s, want %q", id, rec.Body.String(), fragment)
	}
}

func TestNodesAPIHome(t *testing.T) {
	h, _, _, _ := newNodesAPI(t)
	admin := rbacLoginCookie(t, h, "admin", "saopanel2026")
	createNodes(t, h, admin, "n1", "n2")

	setHome(t, h, admin, "n1", http.StatusOK)
	body := listNodes(t, h, admin)
	if body.HomeNodeID != "n1" {
		t.Fatalf("home_node_id = %q", body.HomeNodeID)
	}
	found := false
	for _, n := range body.Nodes {
		if n.ID == "n1" {
			found = n.Home
		}
	}
	if !found {
		t.Fatal("item n1 does not report home=true")
	}

	// Clearing the home is a valid transition; an unknown node is not.
	setHome(t, h, admin, "", http.StatusOK)
	if body := listNodes(t, h, admin); body.HomeNodeID != "" {
		t.Fatalf("home not cleared: %q", body.HomeNodeID)
	}
	setHome(t, h, admin, "ghost", http.StatusNotFound)
}

func TestNodesAPIDelete(t *testing.T) {
	h, _, _, _ := newNodesAPI(t)
	admin := rbacLoginCookie(t, h, "admin", "saopanel2026")
	createNodes(t, h, admin, "n1", "n2")
	setHome(t, h, admin, "n1", http.StatusOK)

	deleteNode(t, h, admin, "n1", "wrong", http.StatusBadRequest, "confirm_required")
	deleteNode(t, h, admin, "n1", "n1", http.StatusConflict, "node_is_home")

	// Move home, then retire n1. The row and its data stay; only status moves.
	setHome(t, h, admin, "n2", http.StatusOK)
	deleteNode(t, h, admin, "n1", "n1", http.StatusNoContent, "")
	body := listNodes(t, h, admin)
	if body.Count != 2 {
		t.Fatalf("retire removed rows: count = %d", body.Count)
	}
	for _, n := range body.Nodes {
		if n.ID != "n1" {
			continue
		}
		if n.Lifecycle != "retired" || n.Status != "offline" {
			t.Fatalf("retired view = %+v", n)
		}
		if n.Home {
			t.Fatal("retired node still reports home=true")
		}
	}
	// Idempotent for an already retired row, but never for an unknown id. A
	// retired node is also no longer a home candidate.
	deleteNode(t, h, admin, "n1", "n1", http.StatusNoContent, "")
	deleteNode(t, h, admin, "ghost", "ghost", http.StatusNotFound, "")
	setHome(t, h, admin, "n1", http.StatusConflict)
}
