package database

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"saopanel/internal/core/approval"
)

type apiErrorBody struct {
	Error struct {
		Code string `json:"code"`
	} `json:"error"`
}

func TestServerHTTP(t *testing.T) {
	h := newHarness(t)
	if err := h.module.servers.UpsertServer(context.Background(), Server{
		ID: "mariadb", Engine: engineMySQL, Listen: "/run/mariadb.sock",
		ManagementMode: managementManaged, AppID: "mariadb", State: serverStateRunning,
	}); err != nil {
		t.Fatalf("insert server: %v", err)
	}
	srv := newAdminServer(t, h)
	assertServerHTTPList(t, srv.URL)
	assertServerHTTPDetail(t, srv.URL)
	assertServerHTTPConfirmRejected(t, srv.URL)
}

func newAdminServer(t *testing.T, h *harness) *httptest.Server {
	t.Helper()
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r = r.WithContext(approval.WithRole(r.Context(), "admin"))
		h.module.HTTP().ServeHTTP(w, r)
	})
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	return srv
}

func assertServerHTTPList(t *testing.T, baseURL string) {
	t.Helper()
	resp, err := http.Get(baseURL + "/servers")
	if err != nil {
		t.Fatalf("list servers: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("list servers status = %d", resp.StatusCode)
	}
	var list ServerList
	if err := json.NewDecoder(resp.Body).Decode(&list); err != nil {
		t.Fatalf("decode servers: %v", err)
	}
	if list.Count != 1 || list.Servers[0].ID != "mariadb" {
		t.Fatalf("servers = %+v", list)
	}
}

func assertServerHTTPDetail(t *testing.T, baseURL string) {
	t.Helper()
	resp, err := http.Get(baseURL + "/servers/mariadb")
	if err != nil {
		t.Fatalf("get server: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("get server status = %d", resp.StatusCode)
	}
	resp.Body.Close()
}

func assertServerHTTPConfirmRejected(t *testing.T, baseURL string) {
	t.Helper()
	resp, err := http.Post(baseURL+"/servers/mariadb/databases", "application/json",
		strings.NewReader(`{"name":"appdb","confirm":"other"}`))
	if err != nil {
		t.Fatalf("create database: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("confirm status = %d", resp.StatusCode)
	}
	var failure apiErrorBody
	if err := json.NewDecoder(resp.Body).Decode(&failure); err != nil {
		t.Fatalf("decode failure: %v", err)
	}
	if failure.Error.Code != CodeConfirmInvalid {
		t.Fatalf("failure = %+v", failure)
	}
}

func TestServerHTTPUnknownServer(t *testing.T) {
	h := newHarness(t)
	req := httptest.NewRequest(http.MethodGet, "/servers/missing", nil)
	req = req.WithContext(approval.WithRole(req.Context(), "admin"))
	rec := httptest.NewRecorder()
	h.module.HTTP().ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
}

func TestServerHTTPRequiresAdmin(t *testing.T) {
	h := newHarness(t)
	for _, path := range []string{"/servers", "/servers/mariadb", "/servers/mariadb/databases"} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		rec := httptest.NewRecorder()
		h.module.HTTP().ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("%s status = %d, body = %s", path, rec.Code, rec.Body.String())
		}
		var body apiErrorBody
		if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
			t.Fatalf("%s decode: %v", path, err)
		}
		if body.Error.Code != CodeAdminRequired {
			t.Fatalf("%s code = %s", path, body.Error.Code)
		}
	}
}
