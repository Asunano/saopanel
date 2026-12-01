package database

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"saopanel/internal/core/approval"
)

func TestDeleteServerDatabaseRules(t *testing.T) {
	h := newHarness(t)
	insertManagementServer(t, h, "mariadb", engineMySQL, managementManaged)
	insertManagementServer(t, h, "readonly", engineMySQL, managementReadonly)
	ctx := approval.WithRole(context.Background(), "admin")

	if err := h.module.DeleteServerDatabase(context.Background(), "mariadb", "appdb", "appdb"); codeOf(err) != CodeAdminRequired {
		t.Fatalf("anonymous delete code = %s (%v)", codeOf(err), err)
	}
	cases := []struct {
		name, server, database, confirm, code string
	}{
		{"wrong confirm", "mariadb", "appdb", "other", CodeConfirmInvalid},
		{"invalid name", "mariadb", "bad-name", "bad-name", CodeCatalogInvalid},
		{"system database", "mariadb", "mysql", "mysql", CodeCatalogInvalid},
		{"read-only server", "readonly", "appdb", "appdb", CodeServerMode},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := h.module.DeleteServerDatabase(ctx, tc.server, tc.database, tc.confirm); codeOf(err) != tc.code {
				t.Fatalf("code = %s, want %s (%v)", codeOf(err), tc.code, err)
			}
		})
	}
	if err := h.module.DeleteServerDatabase(ctx, "mariadb", " appdb ", "appdb"); codeOf(err) != CodeSecretMissing {
		t.Fatalf("valid delete without admin secret code = %s (%v)", codeOf(err), err)
	}
}

func TestServerDatabaseStoreDelete(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	insertManagementServer(t, h, "mariadb", engineMySQL, managementManaged)
	id := serverDatabaseID("mariadb", "appdb")
	if _, err := h.module.servers.UpsertDatabase(ctx, Database{
		ID: id, ServerID: "mariadb", Name: "appdb",
	}); err != nil {
		t.Fatalf("insert database: %v", err)
	}
	if err := h.module.servers.DeleteDatabase(ctx, id); err != nil {
		t.Fatalf("delete database: %v", err)
	}
	databases, err := h.module.servers.ListDatabases(ctx, "mariadb")
	if err != nil {
		t.Fatalf("list databases: %v", err)
	}
	if len(databases) != 0 {
		t.Fatalf("databases after delete = %+v", databases)
	}
}

func TestDeleteServerDatabaseHTTPConfirm(t *testing.T) {
	h := newHarness(t)
	insertManagementServer(t, h, "mariadb", engineMySQL, managementManaged)
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.module.HTTP().ServeHTTP(w, r.WithContext(approval.WithRole(r.Context(), "admin")))
	})
	req := httptest.NewRequest(http.MethodDelete, "/servers/mariadb/databases/appdb?confirm=other", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var failure apiErrorBody
	if err := json.NewDecoder(rec.Body).Decode(&failure); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if failure.Error.Code != CodeConfirmInvalid {
		t.Fatalf("code = %s", failure.Error.Code)
	}
}
