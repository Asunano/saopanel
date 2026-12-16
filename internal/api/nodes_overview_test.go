package api

// P8 direct-mode overview: the master forwards its current session cookie to
// the admin-set secondary panel, returns a small status/count view, and fails
// closed when the panels do not share users/sessions. The fake B below is a
// real panel handler on the same auth service, so the cookie is validated by
// the same session store rather than by a test-only bypass.

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"saopanel/internal/auth"
	"saopanel/internal/core/nodehub"
	"saopanel/internal/core/store"
)

type overviewHarness struct {
	master http.Handler
	admin  *http.Cookie
	db     *store.DB
	reg    *nodehub.Registry
}

func newOverviewHarness(t *testing.T, timeout time.Duration) *overviewHarness {
	t.Helper()
	ctx := context.Background()
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "overview.db"))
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
	master := New(Options{
		Logger:          logger,
		Auth:            svc,
		Limiter:         auth.NewLimiter(),
		Nodes:           hub,
		PanelID:         "panel-a",
		OverviewTimeout: timeout,
	})
	admin := rbacLoginCookie(t, master, "admin", "saopanel2026")
	createNodes(t, master, admin, "n1", "n2")
	return &overviewHarness{master: master, admin: admin, db: db, reg: reg}
}

func (h *overviewHarness) setDirect(t *testing.T, publicURL string) {
	t.Helper()
	body := fmt.Sprintf(`{"mode":"direct","public_url":%q}`, publicURL)
	if rec := putEntryMode(t, h.master, h.admin, "n1", body); rec.Code != http.StatusOK {
		t.Fatalf("set direct = %d: %s", rec.Code, rec.Body.String())
	}
}

// seedEntry writes a row the API would reject, so the request-time guard is
// exercised even after a direct database edit.
func (h *overviewHarness) seedEntry(t *testing.T, mode, publicURL string) {
	t.Helper()
	if _, err := h.db.SQL().Exec(
		`UPDATE nodes SET entry_mode = ?, public_url = ?, relay_host = '' WHERE node_id = 'n1'`,
		mode, publicURL); err != nil {
		t.Fatalf("seed entry: %v", err)
	}
	if err := h.reg.Load(context.Background()); err != nil {
		t.Fatalf("reload registry: %v", err)
	}
}

func (h *overviewHarness) get(t *testing.T, cookie *http.Cookie, extra ...*http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/api/nodes/n1/overview", nil)
	if cookie != nil {
		req.AddCookie(cookie)
	}
	for _, c := range extra {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	h.master.ServeHTTP(rec, req)
	return rec
}

func decodeOverview(t *testing.T, rec *httptest.ResponseRecorder) nodeOverviewResponse {
	t.Helper()
	var body nodeOverviewResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode overview: %v (%s)", err, rec.Body.String())
	}
	return body
}

type overviewRequest struct {
	method string
	path   string
	header http.Header
}

type overviewRecorder struct {
	mu   sync.Mutex
	reqs []overviewRequest
}

func (r *overviewRecorder) record(req *http.Request) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.reqs = append(r.reqs, overviewRequest{
		method: req.Method,
		path:   req.URL.Path,
		header: req.Header.Clone(),
	})
}

func (r *overviewRecorder) last(t *testing.T) overviewRequest {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.reqs) == 0 {
		t.Fatal("secondary panel received no request")
	}
	return r.reqs[len(r.reqs)-1]
}

// sharedPanel is a real panel handler with B's own /api/nodes. When it shares
// the master's auth.Service, the forwarded cookie is the only credential it
// needs; no panel-to-panel secret is involved.
func sharedPanel(t *testing.T, svc *auth.Service, list []nodehub.NodeView,
	rec *overviewRecorder) *httptest.Server {
	t.Helper()
	handler := New(Options{
		Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
		Auth:    svc,
		Limiter: auth.NewLimiter(),
		Nodes:   fakeNodes{list: list},
	})
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if rec != nil {
			rec.record(r)
		}
		// A secondary panel may set its own cookie; the master must not relay it.
		w.Header().Set("Set-Cookie", "b_session=must-not-leak")
		handler.ServeHTTP(w, r)
	}))
}

func TestNodeDirectOverviewForwardsSession(t *testing.T) {
	h := newOverviewHarness(t, time.Second)
	rec := &overviewRecorder{}
	// A second auth.Service over the same database is the two-panel shape: B
	// resolves the master's cookie through the shared sessions table, not a
	// pointer held by the master's process.
	shared := auth.New(h.db.SQL())
	b := sharedPanel(t, shared, []nodehub.NodeView{
		{ID: "n1", Name: "web-1", Hostname: "web-1.local", Status: "online", Presence: "online",
			Lifecycle: "active", OS: "linux", Arch: "amd64", AgentVersion: "1.2.3",
			LastSeenSec: 3, Home: true},
		{ID: "n2", Name: "web-2", Status: "offline", Presence: "offline", Lifecycle: "active"},
	}, rec)
	defer b.Close()
	h.setDirect(t, b.URL)

	got := h.get(t, h.admin,
		&http.Cookie{Name: "sp_csrf", Value: "csrf-must-not-leak"},
		&http.Cookie{Name: "sp_gate", Value: "gate-must-not-leak"})
	if got.Code != http.StatusOK {
		t.Fatalf("overview = %d: %s", got.Code, got.Body.String())
	}
	body := decodeOverview(t, got)
	if body.Node.ID != "n1" || body.Node.Status != "online" || body.Node.Name != "web-1" {
		t.Fatalf("node = %+v", body.Node)
	}
	if body.Counts != (nodeOverviewCounts{Nodes: 2, Online: 1, Offline: 1}) {
		t.Fatalf("counts = %+v", body.Counts)
	}
	if !body.Health.Reachable || !body.Health.Authenticated || body.Health.Status != "ok" {
		t.Fatalf("health = %+v", body.Health)
	}
	if body.Health.Source != "secondary_panel" || body.Health.OfflineAfterSec != 30 {
		t.Fatalf("health source/offline = %+v", body.Health)
	}

	assertOverviewNoLeak(t, rec.last(t), got, h.admin.Value)

}

// assertOverviewNoLeak pins the boundary of the outbound call: only the session
// cookie crosses to B, and neither that cookie nor B's own Set-Cookie appears in
// the master response.
func assertOverviewNoLeak(t *testing.T, sent overviewRequest,
	got *httptest.ResponseRecorder, session string) {
	t.Helper()
	if sent.method != http.MethodGet || sent.path != "/api/nodes" {
		t.Fatalf("B request = %s %s", sent.method, sent.path)
	}
	if gotCookie := sent.header.Get("Cookie"); gotCookie != auth.SessionCookie+"="+session {
		t.Fatalf("B cookie = %q, want only the master session", gotCookie)
	}
	for _, name := range []string{"Authorization", "X-CSRF-Token", "Origin", "Referer",
		"X-Approval-Token", "X-Forwarded-For", "X-Real-Ip"} {
		if v := sent.header.Get(name); v != "" {
			t.Fatalf("%s leaked to B: %q", name, v)
		}
	}
	raw := got.Body.String()
	for _, secret := range []string{session, "csrf-must-not-leak", "gate-must-not-leak", "b_session"} {
		if strings.Contains(raw, secret) {
			t.Fatalf("overview leaked %q: %s", secret, raw)
		}
	}
	if got.Header().Get("Set-Cookie") != "" {
		t.Fatalf("B Set-Cookie leaked: %q", got.Header().Get("Set-Cookie"))
	}
	if strings.Contains(raw, "public_url") || strings.Contains(raw, "<html") {
		t.Fatalf("overview exposed more than the selected view: %s", raw)
	}
}

func TestNodeDirectOverviewRequiresDirectAndURL(t *testing.T) {
	h := newOverviewHarness(t, time.Second)

	// The default row is Relay-Agent; a direct overview must not guess a target.
	rec := h.get(t, h.admin)
	if rec.Code != http.StatusConflict || decodedErrorCode(t, rec) != "overview_requires_direct" {
		t.Fatalf("relay overview = %d: %s", rec.Code, rec.Body.String())
	}
	if rec := doJSON(t, h.master, http.MethodGet, "/api/nodes/ghost/overview", "", h.admin, ""); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown node = %d: %s", rec.Code, rec.Body.String())
	}
	operator := rbacLoginCookie(t, h.master, "alice", "Operator#12345")
	if rec := h.get(t, operator); rec.Code != http.StatusForbidden || decodedErrorCode(t, rec) != "admin_required" {
		t.Fatalf("operator overview = %d: %s", rec.Code, rec.Body.String())
	}
	if rec := h.get(t, nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous overview = %d: %s", rec.Code, rec.Body.String())
	}

	// A direct row with no URL (possible after an old/edited database) is a 409
	// before any outbound request.
	h.seedEntry(t, nodehub.EntryModeDirect, "")
	rec = h.get(t, h.admin)
	if rec.Code != http.StatusConflict || decodedErrorCode(t, rec) != "overview_public_url_missing" {
		t.Fatalf("missing URL = %d: %s", rec.Code, rec.Body.String())
	}
}

func TestNodeDirectOverviewFailsClosedWithoutSharedDB(t *testing.T) {
	h := newOverviewHarness(t, time.Second)
	otherDB, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "separate.db"))
	if err != nil {
		t.Fatalf("separate store: %v", err)
	}
	defer otherDB.Close()
	otherSvc := auth.New(otherDB.SQL())
	b := sharedPanel(t, otherSvc, []nodehub.NodeView{
		{ID: "n1", Name: "web-1", Status: "offline", Presence: "offline", Lifecycle: "active"},
	}, nil)
	defer b.Close()
	h.setDirect(t, b.URL)

	rec := h.get(t, h.admin)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("separate DB overview = %d: %s", rec.Code, rec.Body.String())
	}
	if code := decodedErrorCode(t, rec); code != "secondary_panel_auth_failed" {
		t.Fatalf("code = %q, want secondary_panel_auth_failed", code)
	}
	if strings.Contains(rec.Body.String(), h.admin.Value) {
		t.Fatalf("failure body leaked the session token: %s", rec.Body.String())
	}
}

func TestNodeDirectOverviewUpstreamStatusMapping(t *testing.T) {
	h := newOverviewHarness(t, time.Second)
	cases := []struct {
		name       string
		status     int
		wantStatus int
		code       string
	}{
		{"unauthorized", http.StatusUnauthorized, http.StatusServiceUnavailable, "secondary_panel_auth_failed"},
		{"forbidden", http.StatusForbidden, http.StatusServiceUnavailable, "secondary_panel_auth_failed"},
		{"missing endpoint", http.StatusNotFound, http.StatusBadGateway, "secondary_panel_overview_unavailable"},
		{"upstream error", http.StatusInternalServerError, http.StatusBadGateway, "secondary_panel_unavailable"},
		{"redirect", http.StatusFound, http.StatusBadGateway, "secondary_panel_redirected"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			b := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Location", "/elsewhere")
				w.WriteHeader(tc.status)
			}))
			defer b.Close()
			h.setDirect(t, b.URL)
			rec := h.get(t, h.admin)
			if rec.Code != tc.wantStatus || decodedErrorCode(t, rec) != tc.code {
				t.Fatalf("overview = %d/%s, want %d/%s: %s",
					rec.Code, decodedErrorCode(t, rec), tc.wantStatus, tc.code, rec.Body.String())
			}
		})
	}
}

func TestNodeDirectOverviewRejectsSSRFURLs(t *testing.T) {
	h := newOverviewHarness(t, time.Second)
	cases := []struct {
		name string
		url  string
		code string
	}{
		{"file scheme", "file:///etc/passwd", "secondary_panel_url_invalid"},
		{"ftp scheme", "ftp://panel-b.example.com/", "secondary_panel_url_invalid"},
		{"userinfo", "http://user:pass@panel-b.example.com/", "secondary_panel_url_invalid"},
		{"query", "http://panel-b.example.com/?x=1", "secondary_panel_url_invalid"},
		{"metadata ip", "http://169.254.169.254/latest/meta-data", "secondary_panel_url_invalid"},
		{"metadata host", "http://metadata.google.internal/", "secondary_panel_url_invalid"},
		{"unspecified", "http://0.0.0.0:1/", "secondary_panel_url_invalid"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h.seedEntry(t, nodehub.EntryModeDirect, tc.url)
			rec := h.get(t, h.admin)
			if rec.Code != http.StatusBadGateway {
				t.Fatalf("status = %d, want 502: %s", rec.Code, rec.Body.String())
			}
			if code := decodedErrorCode(t, rec); code != tc.code {
				t.Fatalf("code = %q, want %q", code, tc.code)
			}
		})
	}
}

func TestNodeDirectOverviewBoundsAndValidatesResponse(t *testing.T) {
	h := newOverviewHarness(t, time.Second)
	cases := []struct {
		name        string
		contentType string
		body        string
		code        string
	}{
		{"html", "text/html", "<html>not json</html>", "secondary_panel_response_invalid"},
		{"invalid json", "application/json", "{not json", "secondary_panel_response_invalid"},
		{"oversize", "application/json", strings.Repeat(" ", overviewResponseMax+1), "secondary_panel_response_too_large"},
		{"missing node", "application/json", `{"nodes":[]}`, "secondary_panel_node_not_found"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			b := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", tc.contentType)
				_, _ = io.WriteString(w, tc.body)
			}))
			defer b.Close()
			h.setDirect(t, b.URL)
			rec := h.get(t, h.admin)
			if rec.Code != http.StatusBadGateway || decodedErrorCode(t, rec) != tc.code {
				t.Fatalf("overview = %d/%s: %s", rec.Code, decodedErrorCode(t, rec), rec.Body.String())
			}
		})
	}
}

func TestNodeDirectOverviewTimeout(t *testing.T) {
	h := newOverviewHarness(t, 40*time.Millisecond)
	b := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(200 * time.Millisecond)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"nodes":[]}`)
	}))
	defer b.Close()
	h.setDirect(t, b.URL)

	rec := h.get(t, h.admin)
	if rec.Code != http.StatusGatewayTimeout || decodedErrorCode(t, rec) != "secondary_panel_timeout" {
		t.Fatalf("timeout overview = %d: %s", rec.Code, rec.Body.String())
	}
}
