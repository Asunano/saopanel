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

	"saopanel/internal/auth"
	"saopanel/internal/core/dockerregistry"
	"saopanel/internal/core/store"
)

func newRegistryHandler(t *testing.T) (http.Handler, *dockerregistry.Store) {
	t.Helper()
	dir := t.TempDir()
	db, err := store.Open(context.Background(), filepath.Join(dir, "panel.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	reg := dockerregistry.New(db.SQL(), filepath.Join(dir, "state", "secrets", "docker-registry.key"))
	h := New(Options{
		Logger:     slog.New(slog.NewTextHandler(io.Discard, nil)),
		DevMode:    true,
		Nodes:      newProxyNodes(),
		BFF:        &proxyBFF{},
		Docker:     &DockerPolicy{Enabled: true, AllowAll: true},
		Registries: reg,
	})
	return h, reg
}

func doRegistry(t *testing.T, h http.Handler, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestDockerRegistryCreateListAndNoSecret(t *testing.T) {
	h, _ := newRegistryHandler(t)
	rec := doRegistry(t, h, http.MethodPost, "/api/v1/docker/registries",
		`{"url":"registry.example.com:5000","name":"team","username":"deploy","password":"p@ss"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create = %d: %s", rec.Code, rec.Body)
	}
	if strings.Contains(rec.Body.String(), "p@ss") {
		t.Fatalf("create response leaked the password: %s", rec.Body)
	}
	rec = doRegistry(t, h, http.MethodGet, "/api/v1/docker/registries", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("list = %d: %s", rec.Code, rec.Body)
	}
	if strings.Contains(rec.Body.String(), "p@ss") {
		t.Fatalf("list response leaked the password: %s", rec.Body)
	}
	var out dockerRegistryList
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Registries) != 2 || !out.Registries[0].Builtin {
		t.Fatalf("registries = %+v", out.Registries)
	}
	found := false
	for _, item := range out.Registries {
		if item.URL == "registry.example.com:5000" {
			found = true
			if !item.HasPassword || item.Username != "deploy" {
				t.Fatalf("view = %+v", item)
			}
		}
	}
	if !found {
		t.Fatal("created registry missing")
	}
}

func TestDockerRegistryDuplicateBuiltinAndDelete(t *testing.T) {
	h, _ := newRegistryHandler(t)
	if rec := doRegistry(t, h, http.MethodPost, "/api/v1/docker/registries",
		`{"url":"docker.io"}`); rec.Code != http.StatusConflict {
		t.Fatalf("builtin duplicate = %d: %s", rec.Code, rec.Body)
	}
	if rec := doRegistry(t, h, http.MethodDelete, "/api/v1/docker/registries/docker.io", ""); rec.Code != http.StatusConflict {
		t.Fatalf("builtin delete = %d: %s", rec.Code, rec.Body)
	}
	rec := doRegistry(t, h, http.MethodPost, "/api/v1/docker/registries",
		`{"url":"reg.example.com","username":"u","password":"p"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create = %d: %s", rec.Code, rec.Body)
	}
	var one dockerRegistryOne
	if err := json.Unmarshal(rec.Body.Bytes(), &one); err != nil {
		t.Fatal(err)
	}
	if rec := doRegistry(t, h, http.MethodPost, "/api/v1/docker/registries",
		`{"url":"https://REG.example.com/"}`); rec.Code != http.StatusConflict {
		t.Fatalf("duplicate = %d: %s", rec.Code, rec.Body)
	}
	if rec := doRegistry(t, h, http.MethodDelete, "/api/v1/docker/registries/"+one.Registry.ID, ""); rec.Code != http.StatusOK {
		t.Fatalf("delete = %d: %s", rec.Code, rec.Body)
	}
}

func TestDockerRegistryUpdateKeepsBlankPassword(t *testing.T) {
	h, reg := newRegistryHandler(t)
	rec := doRegistry(t, h, http.MethodPost, "/api/v1/docker/registries",
		`{"url":"reg.example.com","username":"u","password":"secret"}`)
	var one dockerRegistryOne
	if err := json.Unmarshal(rec.Body.Bytes(), &one); err != nil {
		t.Fatal(err)
	}
	rec = doRegistry(t, h, http.MethodPut, "/api/v1/docker/registries/"+one.Registry.ID,
		`{"url":"reg.example.com","name":"renamed"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("update = %d: %s", rec.Code, rec.Body)
	}
	cred, ok, err := reg.Resolve(context.Background(), "reg.example.com/app:1")
	if err != nil || !ok || cred.Password != "secret" {
		t.Fatalf("cred = %+v ok=%v err=%v", cred, ok, err)
	}
}

func TestDockerRegistryRejectsInvalidURL(t *testing.T) {
	h, _ := newRegistryHandler(t)
	for _, body := range []string{
		`{"url":""}`,
		`{"url":"reg.example.com/team"}`,
		`{"url":"reg.example.com:99999"}`,
		`{"url":"user@reg.example.com"}`,
		`{"url":"reg.example.com","extra":1}`,
	} {
		rec := doRegistry(t, h, http.MethodPost, "/api/v1/docker/registries", body)
		if rec.Code != http.StatusUnprocessableEntity && rec.Code != http.StatusBadRequest {
			t.Fatalf("%s = %d: %s", body, rec.Code, rec.Body)
		}
	}
}

func TestDockerRegistryViewerIsRefused(t *testing.T) {
	_, reg := newRegistryHandler(t)
	h := New(Options{
		Logger:     slog.New(slog.NewTextHandler(io.Discard, nil)),
		Nodes:      newProxyNodes(),
		BFF:        &proxyBFF{},
		Docker:     &DockerPolicy{Enabled: true, AllowAll: true},
		Registries: reg,
	})
	req := httptest.NewRequest(http.MethodGet, "/api/v1/docker/registries", nil)
	req = req.WithContext(context.WithValue(req.Context(), userKey{},
		auth.User{Username: "v", Role: "viewer"}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("viewer = %d: %s", rec.Code, rec.Body)
	}
}
