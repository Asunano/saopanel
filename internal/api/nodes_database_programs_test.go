package api

// P9-2: the panel's proxy contract for the database program's one write. The
// agent side is tested in internal/agentcore; these cases pin the panel's half:
// the exact route it forwards, the destructive tool/risk it mints, and that
// every other shape is a 405 before an approval exists.

import (
	"net/http"
	"strings"
	"testing"

	"saopanel/internal/bff"
)

const programAdminBody = `{"user":"root","password":"AdminPassw0rd!",` +
	`"socket":"/run/saopanel/mariadb/mysqld.sock","confirm":"mariadb"}`

// TestAgentDatabaseProgramWriteProxies pins both address shapes and the approval
// the agent's route checks.
func TestAgentDatabaseProgramWriteProxies(t *testing.T) {
	cases := []struct{ name, path string }{
		{"home node", "/api/v1/database/programs/mariadb/admin-connection"},
		{"explicit node", "/api/nodes/n1/v1/database/programs/mariadb/admin-connection"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := &proxyBFF{resp: bff.Response{
				Status:      http.StatusOK,
				Body:        []byte(`{"ok":true,"data":{"admin_connection":"ready"}}`),
				ContentType: "application/json; charset=utf-8",
			}}
			h := newInventoryHandler(newProxyNodes(), client)
			rec := doDatabaseWrite(t, h, http.MethodPost, tc.path, programAdminBody, nil)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
			}
			if client.calls != 1 {
				t.Fatalf("bff calls = %d, want 1", client.calls)
			}
			if want := "/v1/database/programs/mariadb/admin-connection"; client.req.Path != want {
				t.Fatalf("path = %q, want %q", client.req.Path, want)
			}
			if string(client.req.BodyBytes) != programAdminBody {
				t.Fatalf("body was not forwarded byte for byte: %s", client.req.BodyBytes)
			}
			if client.req.Approval == nil {
				t.Fatal("the write carried no approval")
			}
			if client.req.Approval.Tool != agentDatabaseProgramAdminTool ||
				client.req.Approval.Risk != bff.ApprovalRiskDestructive {
				t.Fatalf("approval = %+v", client.req.Approval)
			}
		})
	}
}

// TestAgentDatabaseProgramWriteRejects is the exact-route guard: an unknown
// method or program subpath must not become a forward with an approval.
func TestAgentDatabaseProgramWriteRejects(t *testing.T) {
	cases := []struct{ method, path string }{
		{http.MethodPost, "/api/v1/database/programs"},
		{http.MethodPost, "/api/v1/database/programs/"},
		{http.MethodPost, "/api/v1/database/programs/mariadb"},
		{http.MethodPost, "/api/v1/database/programs/mariadb/other"},
		{http.MethodPost, "/api/v1/database/programs/mariadb/admin-connection/extra"},
		{http.MethodPut, "/api/v1/database/programs/mariadb/admin-connection"},
		{http.MethodDelete, "/api/v1/database/programs/mariadb/admin-connection"},
		{http.MethodPost, "/api/nodes/n1/v1/database/programs/../admin-connection"},
		{http.MethodPost, "/api/v1/database/programs/%2E%2E/admin-connection"},
	}
	for _, tc := range cases {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			client := &proxyBFF{}
			h := newInventoryHandler(newProxyNodes(), client)
			rec := doDatabaseWrite(t, h, tc.method, tc.path, programAdminBody, nil)
			if rec.Code != http.StatusMethodNotAllowed {
				t.Fatalf("status = %d, want 405: %s", rec.Code, rec.Body.String())
			}
			if client.calls != 0 {
				t.Fatalf("bff calls = %d, want 0", client.calls)
			}
		})
	}
}

// TestAgentDatabaseProgramWriteNoHomeNode: without a home node the panel cannot
// choose which node's registry the action targets, so it fails closed.
func TestAgentDatabaseProgramWriteNoHomeNode(t *testing.T) {
	client := &proxyBFF{}
	h := newInventoryHandler(proxyNodes{inventoryTestNodes: newInventoryNode()}, client)
	rec := doDatabaseWrite(t, h, http.MethodPost,
		"/api/v1/database/programs/mariadb/admin-connection", programAdminBody, nil)
	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409: %s", rec.Code, rec.Body.String())
	}
	if client.calls != 0 {
		t.Fatalf("bff calls = %d, want 0", client.calls)
	}
}

// TestAgentDatabaseProgramWriteBodyLimit keeps the action on the same 4 MiB
// bound as every other database write.
func TestAgentDatabaseProgramWriteBodyLimit(t *testing.T) {
	client := &proxyBFF{resp: bff.Response{Status: http.StatusOK}}
	h := newInventoryHandler(newProxyNodes(), client)
	body := strings.Repeat("x", agentWriteBodyMax+1)
	rec := doDatabaseWrite(t, h, http.MethodPost,
		"/api/v1/database/programs/mariadb/admin-connection", body, nil)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, want 413: %s", rec.Code, rec.Body.String())
	}
	if client.calls != 0 {
		t.Fatalf("bff calls = %d, want 0", client.calls)
	}
}

// TestAgentDatabaseProgramReadStillProxied: the GETs keep using the generic read
// proxy, so the panel does not add a second read path for the same collection.
func TestAgentDatabaseProgramReadStillProxied(t *testing.T) {
	client := &proxyBFF{resp: bff.Response{
		Status:      http.StatusOK,
		Body:        []byte(`{"ok":true,"data":{"items":[]}}`),
		ContentType: "application/json; charset=utf-8",
	}}
	h := newInventoryHandler(newProxyNodes(), client)
	rec := doProxy(t, h, http.MethodGet, "/api/v1/database/programs", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if client.req.Path != "/v1/database/programs" || client.req.Approval != nil {
		t.Fatalf("read forwarded as path=%q approval=%+v", client.req.Path, client.req.Approval)
	}
}
