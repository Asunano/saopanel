package api

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"saopanel/internal/auth"
	"saopanel/internal/bff"
)

// doAgentWriteAs sends one mutation with an authenticated principal, which is
// what the approval's actor field is read from.
func doAgentWriteAs(t *testing.T, h http.Handler, username, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if username != "" {
		ctx := context.WithValue(req.Context(), userKey{}, auth.User{Username: username, Role: "admin"})
		req = req.WithContext(ctx)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// checkWriteApproval asserts the BFF was asked to mint a token for tool and that
// the browser's own header was not handed on.
func checkWriteApproval(t *testing.T, client *proxyBFF, tool string) {
	t.Helper()
	if got := client.req.Header.Get("X-Approval-Token"); got != "" {
		t.Fatalf("browser approval header forwarded: %q", got)
	}
	if ap := client.req.Approval; ap == nil || ap.Tool != tool {
		t.Fatalf("approval = %+v, want tool %q", ap, tool)
	}
}

// TestAgentWriteApprovalTools pins the tool id of every allowed mutation: the
// agent rejects a token whose tool does not match its route, so a wrong entry
// here is a write that can never be approved.
func TestAgentWriteApprovalTools(t *testing.T) {
	cases := []struct{ method, path, tool string }{
		{http.MethodPut, "/api/v1/files/content?path=%2Fsrv%2Fapp.txt", "files.write"},
		{http.MethodPost, "/api/v1/files/directories", "files.mkdir"},
		{http.MethodPost, "/api/v1/files/rename", "files.rename"},
		{http.MethodPost, "/api/v1/files/copy", "files.copy"},
		{http.MethodPost, "/api/v1/files/move", "files.move"},
		{http.MethodPost, "/api/v1/files/touch", "files.touch"},
		{http.MethodPost, "/api/v1/files/delete", "files.delete.batch"},
		{http.MethodPost, "/api/v1/files/chmod", "files.chmod"},
		{http.MethodPost, "/api/v1/files/trash/restore", "files.trash.restore"},
		{http.MethodPost, "/api/v1/files/trash/purge", "files.trash.purge"},
		{http.MethodDelete, "/api/v1/files?path=%2Fsrv%2Fapp.txt", "files.delete"},
	}
	for _, tc := range cases {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			client := &proxyBFF{resp: bff.Response{Status: http.StatusOK}}
			h := newInventoryHandler(newProxyNodes(), client)
			rec := doAgentWriteAs(t, h, "alice", tc.method, tc.path, `{"path":"/srv/app"}`)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
			}
			ap := client.req.Approval
			if ap == nil {
				t.Fatal("write carried no approval")
			}
			if ap.Tool != tc.tool || ap.NodeID != "n1" || ap.Actor != "alice" {
				t.Fatalf("approval = %+v, want tool %q node n1 actor alice", ap, tc.tool)
			}
			if ap.Risk != "" {
				t.Fatalf("risk = %q, want the BFF default", ap.Risk)
			}
			if string(client.req.BodyBytes) != `{"path":"/srv/app"}` {
				t.Fatalf("body bytes = %q", client.req.BodyBytes)
			}
			if client.req.Body != nil {
				t.Fatal("write used Body; the approval hash binds BodyBytes")
			}
		})
	}
}

func TestAgentWriteDeleteCarriesEmptyBody(t *testing.T) {
	client := &proxyBFF{resp: bff.Response{Status: http.StatusNoContent}}
	h := newInventoryHandler(newProxyNodes(), client)
	rec := doAgentWriteAs(t, h, "alice", http.MethodDelete, "/api/nodes/n1/v1/files?path=%2Fsrv%2Fapp.txt", "")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if client.req.Approval == nil || client.req.Approval.Tool != "files.delete" {
		t.Fatalf("approval = %+v", client.req.Approval)
	}
	if client.req.BodyBytes == nil || len(client.req.BodyBytes) != 0 {
		t.Fatalf("body bytes = %v, want a non-nil empty body", client.req.BodyBytes)
	}
}

// TestAgentWriteActorFallback keeps a write auditable when the request carries
// an administrator principal with no username: the actor is then the same
// identity the agent would have used. The handler is called directly because
// the router's dev mode always attaches a named user, and the v1 write gate
// requires an admin principal either way.
func TestAgentWriteActorFallback(t *testing.T) {
	client := &proxyBFF{resp: bff.Response{Status: http.StatusNoContent}}
	o := Options{Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Nodes: newProxyNodes(), BFF: client}
	req := httptest.NewRequest(http.MethodDelete, "/v1/files?path=%2Fsrv%2Fapp.txt", nil)
	req = req.WithContext(context.WithValue(req.Context(), userKey{}, auth.User{Role: auth.RoleAdmin}))
	rec := httptest.NewRecorder()
	o.handleAgentWrite(rec, req)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if client.req.Approval == nil || client.req.Approval.Actor != "local-admin" {
		t.Fatalf("approval = %+v, want actor local-admin", client.req.Approval)
	}
}

// TestAgentReadCarriesNoApproval: a read spends no approval, and the browser's
// own token is not forwarded for one either.
func TestAgentReadCarriesNoApproval(t *testing.T) {
	client := &proxyBFF{resp: bff.Response{Status: http.StatusOK}}
	h := newInventoryHandler(newProxyNodes(), client)
	rec := doProxy(t, h, http.MethodGet, "/api/nodes/n1/v1/files/roots",
		map[string]string{"X-Approval-Token": "browser-supplied"})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if client.req.Approval != nil {
		t.Fatalf("read carried approval %+v", client.req.Approval)
	}
	if got := client.req.Header.Get("X-Approval-Token"); got != "" {
		t.Fatalf("read forwarded approval header %q", got)
	}
	if client.req.BodyBytes != nil {
		t.Fatalf("read carried body bytes %q", client.req.BodyBytes)
	}
}

// TestAgentWriteWithoutSignerIs503: a panel with no signing key must fail the
// write closed instead of sending it unapproved.
func TestAgentWriteWithoutSignerIs503(t *testing.T) {
	tokenPath := filepath.Join(t.TempDir(), "api.token")
	if err := os.WriteFile(tokenPath, []byte("agent-token\n"), 0o600); err != nil {
		t.Fatalf("write token: %v", err)
	}
	nodes := newProxyNodes()
	nodes.addrs = map[string]string{"n1": "http://127.0.0.1:1"}
	h := newInventoryHandler(nodes, bff.New(tokenPath, slog.New(slog.NewTextHandler(io.Discard, nil))))

	rec := doAgentWriteAs(t, h, "alice", http.MethodPost, "/api/v1/files/directories", `{"path":"/srv/app"}`)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503: %s", rec.Code, rec.Body.String())
	}
	if code := decodedErrorCode(t, rec); code != "agent_api_unavailable" {
		t.Fatalf("code = %q", code)
	}
}
