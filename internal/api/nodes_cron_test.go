package api

// P4c: reads and create for the scheduled-task proxy. The read cases pin that
// the task list, one task and the run history use the same generic node read
// path as files/sites, with the validator forwarded and the agent's ETag/304
// returned. Create pins the cron.write approval and the body the hash binds;
// nodes_cron_write_test.go owns the four remaining mutations.

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"saopanel/internal/auth"
	"saopanel/internal/bff"
)

// doCronWrite sends one scheduled-task mutation as an authenticated principal,
// which is what the approval's actor field is read from, with the browser
// headers a write may carry.
func doCronWrite(t *testing.T, h http.Handler, method, path, body string,
	hdr map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	ctx := context.WithValue(req.Context(), userKey{}, auth.User{Username: "alice", Role: "admin"})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req.WithContext(ctx))
	return rec
}

// TestAgentCronReadShapes pins both address shapes for the three cron reads.
// The agent owns the task store and its ETag, so the panel forwards the read
// and copies the validator rather than deriving one itself.
func TestAgentCronReadShapes(t *testing.T) {
	cases := []struct{ path, wantPath, wantQuery string }{
		{"/api/v1/cron/tasks", "/v1/cron/tasks", ""},
		{"/api/nodes/n1/v1/cron/tasks", "/v1/cron/tasks", ""},
		{"/api/v1/cron/tasks?enabled=true", "/v1/cron/tasks", "enabled=true"},
		{"/api/v1/cron/tasks/nightly", "/v1/cron/tasks/nightly", ""},
		{"/api/nodes/n1/v1/cron/tasks/nightly", "/v1/cron/tasks/nightly", ""},
		{"/api/v1/cron/runs?task=nightly&limit=20", "/v1/cron/runs", "task=nightly&limit=20"},
		{"/api/nodes/n1/v1/cron/runs", "/v1/cron/runs", ""},
	}
	for _, tc := range cases {
		t.Run(tc.path, func(t *testing.T) {
			client := &proxyBFF{resp: bff.Response{
				Status:      http.StatusOK,
				Body:        []byte(`{"ok":true,"data":{"items":[]}}`),
				ETag:        `"cron:nightly:1"`,
				ContentType: "application/json; charset=utf-8",
			}}
			h := newInventoryHandler(newProxyNodes(), client)
			rec := doProxy(t, h, http.MethodGet, tc.path, map[string]string{
				"If-None-Match":    `"cron:nightly:0"`,
				"Cookie":           "saopanel_session=secret",
				"Origin":           "https://panel.example",
				"X-Approval-Token": "browser-token",
			})
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
			}
			if client.calls != 1 || client.req.Path != tc.wantPath {
				t.Fatalf("path = %q calls = %d, want %q", client.req.Path, client.calls, tc.wantPath)
			}
			if client.req.Method != http.MethodGet {
				t.Fatalf("method = %q", client.req.Method)
			}
			if client.req.RawQuery != tc.wantQuery {
				t.Fatalf("raw query = %q, want %q", client.req.RawQuery, tc.wantQuery)
			}
			if got := client.req.Header.Get("If-None-Match"); got != `"cron:nightly:0"` {
				t.Fatalf("If-None-Match forwarded = %q", got)
			}
			if client.req.Approval != nil {
				t.Fatalf("read carried approval %+v", client.req.Approval)
			}
			if got := client.req.Header.Get("X-Approval-Token"); got != "" {
				t.Fatalf("read forwarded the browser approval header: %q", got)
			}
			for _, name := range []string{"Cookie", "Origin"} {
				if v := client.req.Header.Get(name); v != "" {
					t.Fatalf("%s forwarded to the agent: %q", name, v)
				}
			}
			if got := rec.Header().Get("ETag"); got != `"cron:nightly:1"` {
				t.Fatalf("etag = %q", got)
			}
		})
	}
}

// TestAgentCronReadNotModified keeps the agent's 304 bodyless: the validator
// decides, and the panel neither reads the task store nor invents a body.
func TestAgentCronReadNotModified(t *testing.T) {
	client := &proxyBFF{resp: bff.Response{
		Status: http.StatusNotModified,
		ETag:   `"cron:nightly:1"`,
	}}
	h := newInventoryHandler(newProxyNodes(), client)
	rec := doProxy(t, h, http.MethodGet, "/api/v1/cron/tasks/nightly",
		map[string]string{"If-None-Match": `"cron:nightly:1"`})
	if rec.Code != http.StatusNotModified {
		t.Fatalf("status = %d, want 304: %s", rec.Code, rec.Body.String())
	}
	if rec.Body.Len() != 0 {
		t.Fatalf("304 body = %q", rec.Body.String())
	}
	if got := rec.Header().Get("ETag"); got != `"cron:nightly:1"` {
		t.Fatalf("etag = %q", got)
	}
	if got := client.req.Header.Get("If-None-Match"); got != `"cron:nightly:1"` {
		t.Fatalf("If-None-Match forwarded = %q", got)
	}
}

// agentCronTaskBody is one valid shell task. id is the only part the create
// tests vary.
const agentCronTaskBody = `{"id":"nightly","expr":"0 3 * * *","command":"/bin/true","type":"shell"}`

// TestAgentCronCreateWrite pins POST /v1/cron/tasks: the cron.write approval,
// the body forwarded byte for byte, and the agent's 201 with its ETag as the
// browser's answer.
func TestAgentCronCreateWrite(t *testing.T) {
	client := &proxyBFF{resp: bff.Response{
		Status:      http.StatusCreated,
		Body:        []byte(`{"ok":true,"data":{"id":"nightly","version":1}}`),
		ETag:        `"cron:nightly:1"`,
		ContentType: "application/json; charset=utf-8",
	}}
	h := newInventoryHandler(newProxyNodes(), client)

	rec := doCronWrite(t, h, http.MethodPost, "/api/v1/cron/tasks", agentCronTaskBody,
		map[string]string{
			"Content-Type":     "application/json",
			"Idempotency-Key":  "cron-create-1",
			"X-Approval-Token": "browser-token",
			"Cookie":           "saopanel_session=secret",
			"Origin":           "https://panel.example",
		})
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201: %s", rec.Code, rec.Body.String())
	}
	if client.calls != 1 || client.req.Method != http.MethodPost ||
		client.req.Path != "/v1/cron/tasks" {
		t.Fatalf("request = %s %s calls = %d", client.req.Method, client.req.Path, client.calls)
	}
	if got := string(client.req.BodyBytes); got != agentCronTaskBody {
		t.Fatalf("body bytes = %q", got)
	}
	ap := client.req.Approval
	if ap == nil || ap.Tool != "cron.write" || ap.Risk != bff.ApprovalRiskWrite ||
		ap.NodeID != "n1" || ap.Actor != "alice" {
		t.Fatalf("approval = %+v", ap)
	}
	if got := client.req.Header.Get("X-Approval-Token"); got != "" {
		t.Fatalf("browser approval header forwarded: %q", got)
	}
	if got := client.req.Header.Get("Idempotency-Key"); got != "cron-create-1" {
		t.Fatalf("Idempotency-Key forwarded = %q", got)
	}
	for _, name := range []string{"Cookie", "Origin"} {
		if v := client.req.Header.Get(name); v != "" {
			t.Fatalf("%s forwarded to the agent: %q", name, v)
		}
	}
	if got := rec.Header().Get("ETag"); got != `"cron:nightly:1"` {
		t.Fatalf("etag = %q", got)
	}
}

// TestAgentCronTaskID covers the one-segment rule directly: a percent-escaped
// slash is not a task id, and a decoded dot segment is refused even when it
// arrived escaped.
func TestAgentCronTaskID(t *testing.T) {
	cases := []struct {
		segment string
		escaped bool
		id      string
		ok      bool
	}{
		{"nightly", false, "nightly", true},
		{"cron_20261204", false, "cron_20261204", true},
		{"nightly%2D1", true, "nightly-1", true},
		{"", false, "", false},
		{".", false, "", false},
		{"..", false, "", false},
		{"%2E%2E", true, "", false},
		{"nightly%2Fother", true, "", false},
		{"nightly\\other", false, "", false},
		{"%", false, "%", true},
		{"%ZZ", true, "", false},
	}
	for _, tc := range cases {
		t.Run(tc.segment, func(t *testing.T) {
			id, ok := agentCronTaskID(tc.segment, tc.escaped)
			if ok != tc.ok || id != tc.id {
				t.Fatalf("agentCronTaskID(%q, %v) = %q, %v; want %q, %v",
					tc.segment, tc.escaped, id, ok, tc.id, tc.ok)
			}
		})
	}
}
