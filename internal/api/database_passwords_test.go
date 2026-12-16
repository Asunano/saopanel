package api

// P9-2 §3.1.3 tests: the panel-owned reveal read and the capture that stores a
// password only after the agent accepted the write. The store is real
// (dbpassword) and its key/ciphertext live in a temp dir, because the point of
// the feature is that the material survives a restart.

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"saopanel/internal/auth"
	"saopanel/internal/bff"
	"saopanel/internal/core/dbpassword"
)

func newPasswordTestStore(t *testing.T) *dbpassword.Store {
	t.Helper()
	dir := t.TempDir()
	store, err := dbpassword.Open(
		filepath.Join(dir, "secrets", "database-passwords.key"),
		filepath.Join(dir, "secrets", "database-passwords.json"),
	)
	if err != nil {
		t.Fatalf("open password store: %v", err)
	}
	return store
}

// passwordRequest builds a request with the chi wildcard and user context the
// handlers read, then calls the reveal route directly.
func passwordReveal(t *testing.T, o Options, server, user, host, role string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(http.MethodGet, "/api/v1/database/passwords/"+server+"/"+user+
		"?host="+url.QueryEscape(host), nil)
	routeCtx := chi.NewRouteContext()
	routeCtx.URLParams.Add("server", server)
	routeCtx.URLParams.Add("user", user)
	ctx := context.WithValue(r.Context(), chi.RouteCtxKey, routeCtx)
	ctx = context.WithValue(ctx, userKey{}, auth.User{Username: "alice", Role: role})
	rec := httptest.NewRecorder()
	o.handleDatabasePasswordReveal(rec, r.WithContext(ctx))
	return rec
}

func testLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

// TestDatabasePasswordRevealIsRepeatable: the same stored password is returned
// on every read, with no second factor.
func TestDatabasePasswordRevealIsRepeatable(t *testing.T) {
	store := newPasswordTestStore(t)
	if err := store.Put("db-main", "app", "%", "s3cret-value", "user.create"); err != nil {
		t.Fatalf("put: %v", err)
	}
	o := Options{Logger: testLogger(), DBPasswords: store}
	for i := 0; i < 3; i++ {
		rec := passwordReveal(t, o, "db-main", "app", "%", auth.RoleAdmin)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
		}
		var got revealPayload
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatalf("payload: %v", err)
		}
		if got.Password != "s3cret-value" || got.Source != "user.create" {
			t.Fatalf("payload = %+v", got)
		}
	}
}

// TestDatabasePasswordRevealUnknownAccount: an external account has no entry,
// and the answer must say "not saved" instead of an empty password.
func TestDatabasePasswordRevealUnknownAccount(t *testing.T) {
	o := Options{Logger: testLogger(), DBPasswords: newPasswordTestStore(t)}
	rec := passwordReveal(t, o, "db-main", "legacy", "", auth.RoleAdmin)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404 (%s)", rec.Code, rec.Body)
	}
	if !strings.Contains(rec.Body.String(), codeDatabasePasswordNotFound) {
		t.Fatalf("body = %s", rec.Body)
	}
}

// TestDatabasePasswordRevealNeedsStoreAndAdmin: a panel without a store answers
// 503, and a non-admin session never reaches the secret.
func TestDatabasePasswordRevealNeedsStoreAndAdmin(t *testing.T) {
	o := Options{Logger: testLogger()}
	if rec := passwordReveal(t, o, "db-main", "app", "", auth.RoleAdmin); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("no store status = %d, want 503", rec.Code)
	}
	store := newPasswordTestStore(t)
	if err := store.Put("db-main", "app", "", "s3cret-value", "user.create"); err != nil {
		t.Fatal(err)
	}
	o = Options{Logger: testLogger(), DBPasswords: store}
	if rec := passwordReveal(t, o, "db-main", "app", "", auth.RoleViewer); rec.Code != http.StatusForbidden {
		t.Fatalf("viewer status = %d, want 403", rec.Code)
	}
}

// TestRememberDatabasePasswordAfterCreate: a 201 create stores the body's
// password; a failed write stores nothing.
func TestRememberDatabasePasswordAfterCreate(t *testing.T) {
	store := newPasswordTestStore(t)
	o := Options{Logger: testLogger(), DBPasswords: store}
	r := httptest.NewRequest(http.MethodPost, "/api/v1/database/servers/db-main/users", nil)
	routeCtx := chi.NewRouteContext()
	routeCtx.URLParams.Add("*", "servers/db-main/users")
	r = r.WithContext(context.WithValue(r.Context(), chi.RouteCtxKey, routeCtx))
	body := []byte(`{"user":"app","host":"%","password":"n3w-s3cret"}`)
	o.rememberDatabasePassword(r, body, bff.Response{Status: http.StatusCreated})
	secret, found, err := store.Get("db-main", "app", "%")
	if err != nil || !found || secret.Password != "n3w-s3cret" || secret.Source != "user.create" {
		t.Fatalf("stored = %+v found=%v err=%v", secret, found, err)
	}

	r2 := httptest.NewRequest(http.MethodPost, "/api/v1/database/servers/db-main/users", nil)
	r2 = r2.WithContext(context.WithValue(r2.Context(), chi.RouteCtxKey, routeCtx))
	o.rememberDatabasePassword(r2, []byte(`{"user":"other","host":"%","password":"x"}`),
		bff.Response{Status: http.StatusConflict})
	if _, found, _ := store.Get("db-main", "other", "%"); found {
		t.Fatal("a failed create stored a password")
	}
}

// TestRememberRootPasswordUsesResponseAccount: the engine decides whether the
// account is root or postgres, so the capture must read the response DTO rather
// than assume "root".
func TestRememberRootPasswordUsesResponseAccount(t *testing.T) {
	store := newPasswordTestStore(t)
	o := Options{Logger: testLogger(), DBPasswords: store}
	r := httptest.NewRequest(http.MethodPost, "/api/v1/database/servers/db-main/root-password", nil)
	routeCtx := chi.NewRouteContext()
	routeCtx.URLParams.Add("*", "servers/db-main/root-password")
	r = r.WithContext(context.WithValue(r.Context(), chi.RouteCtxKey, routeCtx))
	o.rememberDatabasePassword(r, []byte(`{"password":"root-s3cret","confirm":"postgres"}`),
		bff.Response{Status: http.StatusOK, Body: []byte(
			`{"ok":true,"data":{"account":"postgres","host":"","dsn_updated":true}}`)})
	secret, found, err := store.Get("db-main", "postgres", "")
	if err != nil || !found || secret.Password != "root-s3cret" || secret.Source != "root.password" {
		t.Fatalf("stored = %+v found=%v err=%v", secret, found, err)
	}
}

// TestDatabasePasswordStoreSurvivesReopen pins the restart half: the ciphertext
// outlives the process and the key file is what makes it readable again.
func TestDatabasePasswordStoreSurvivesReopen(t *testing.T) {
	dir := t.TempDir()
	keyPath := filepath.Join(dir, "secrets", "database-passwords.key")
	dataPath := filepath.Join(dir, "secrets", "database-passwords.json")
	first, err := dbpassword.Open(keyPath, dataPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := first.Put("db-main", "app", "%", "persisted-s3cret", "user.password"); err != nil {
		t.Fatal(err)
	}
	second, err := dbpassword.Open(keyPath, dataPath)
	if err != nil {
		t.Fatal(err)
	}
	secret, found, err := second.Get("db-main", "app", "%")
	if err != nil || !found || secret.Password != "persisted-s3cret" {
		t.Fatalf("reopened = %+v found=%v err=%v", secret, found, err)
	}
}
