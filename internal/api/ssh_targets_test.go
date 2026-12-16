package api

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"

	"saopanel/internal/auth"
	"saopanel/internal/core/sshtargets"
	"saopanel/internal/core/store"
)

func newSSHTestHandler(t *testing.T, role string) (*sshtargets.Service, http.Handler) {
	t.Helper()
	dir := t.TempDir()
	db, err := store.Open(context.Background(), filepath.Join(dir, "panel.db"))
	if err != nil {
		t.Fatalf("open test db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	svc := sshtargets.New(sshtargets.Options{
		DB: db.SQL(), KeyPath: filepath.Join(dir, "state", "secrets", "ssh.key"),
		Logger: slog.New(slog.NewTextHandler(nullWriter{}, nil)),
	})
	o := Options{Logger: slog.New(slog.NewTextHandler(nullWriter{}, nil)), SSH: svc}
	r := chi.NewRouter()
	r.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			u := auth.User{Username: "alice", Role: role}
			next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), userKey{}, u)))
		})
	})
	mountSSHTargetRoutes(r, o)
	return svc, r
}

type nullWriter struct{}

func (nullWriter) Write(p []byte) (int, error) { return len(p), nil }

func sshDo(t *testing.T, h http.Handler, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var reader *strings.Reader
	if body == nil {
		reader = strings.NewReader("")
	} else {
		raw, _ := json.Marshal(body)
		reader = strings.NewReader(string(raw))
	}
	req := httptest.NewRequest(method, path, reader)
	req.RemoteAddr = "192.0.2.10:54321"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func sshDecode[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()
	var out T
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode %s: %v", rec.Body.String(), err)
	}
	return out
}

func knownHostsFixture(t *testing.T) string {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("key: %v", err)
	}
	key, err := ssh.NewPublicKey(priv.Public().(ed25519.PublicKey))
	if err != nil {
		t.Fatalf("public key: %v", err)
	}
	return knownhosts.Line([]string{"127.0.0.1:2222"}, key)
}

func sshCreateBody(t *testing.T, knownHosts string) map[string]any {
	return map[string]any{
		"name": "prod-db", "host": "127.0.0.1", "port": 2222, "user": "root",
		"auth_type": "password", "password": "top-secret",
		"known_hosts": knownHosts,
	}
}

func TestSSHTargetCRUD(t *testing.T) {
	svc, h := newSSHTestHandler(t, auth.RoleAdmin)
	body := sshCreateBody(t, "")
	rec := sshDo(t, h, http.MethodPost, "/v1/ssh-targets", body)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create = %d: %s", rec.Code, rec.Body.String())
	}
	created := sshDecode[sshTargetResponse](t, rec)
	if created.Target.ID == "" || !created.Target.HasSecret || created.Target.AuthType != "password" {
		t.Fatalf("target = %+v", created.Target)
	}
	if strings.Contains(rec.Body.String(), "top-secret") {
		t.Fatal("create response echoed the password")
	}
	list := sshDo(t, h, http.MethodGet, "/v1/ssh-targets", nil)
	if list.Code != http.StatusOK {
		t.Fatalf("list = %d: %s", list.Code, list.Body.String())
	}
	if got := sshDecode[sshTargetListResponse](t, list); len(got.Targets) != 1 {
		t.Fatalf("targets = %+v", got.Targets)
	}

	update := sshCreateBody(t, "")
	update["name"] = "renamed"
	update["password"] = ""
	rec = sshDo(t, h, http.MethodPut, "/v1/ssh-targets/"+created.Target.ID, update)
	if rec.Code != http.StatusOK {
		t.Fatalf("update = %d: %s", rec.Code, rec.Body.String())
	}
	if got := sshDecode[sshTargetResponse](t, rec); got.Target.Name != "renamed" || !got.Target.HasSecret {
		t.Fatalf("updated = %+v", got.Target)
	}

	rec = sshDo(t, h, http.MethodDelete, "/v1/ssh-targets/"+created.Target.ID, nil)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("delete = %d: %s", rec.Code, rec.Body.String())
	}
	if _, err := svc.Get(context.Background(), created.Target.ID); err == nil {
		t.Fatal("target survived deletion")
	}
}

func TestSSHTargetValidationAndAdminGate(t *testing.T) {
	_, h := newSSHTestHandler(t, auth.RoleAdmin)
	bad := sshCreateBody(t, "")
	bad["port"] = 70000
	rec := sshDo(t, h, http.MethodPost, "/v1/ssh-targets", bad)
	if rec.Code != http.StatusUnprocessableEntity || decodedErrorCode(t, rec) != "ssh_target_invalid" {
		t.Fatalf("bad port = %d %s", rec.Code, rec.Body.String())
	}

	rec = sshDo(t, h, http.MethodPost, "/v1/ssh-targets", sshCreateBody(t, ""))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create = %d", rec.Code)
	}
	rec = sshDo(t, h, http.MethodPost, "/v1/ssh-targets", sshCreateBody(t, ""))
	if rec.Code != http.StatusConflict || decodedErrorCode(t, rec) != "ssh_target_conflict" {
		t.Fatalf("duplicate = %d %s", rec.Code, rec.Body.String())
	}

	_, operator := newSSHTestHandler(t, auth.RoleOperator)
	rec = sshDo(t, operator, http.MethodGet, "/v1/ssh-targets", nil)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("operator list = %d", rec.Code)
	}
}

func TestSSHTargetTicketRouting(t *testing.T) {
	svc, h := newSSHTestHandler(t, auth.RoleAdmin)
	rec := sshDo(t, h, http.MethodPost, "/v1/ssh-targets", sshCreateBody(t, ""))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create = %d: %s", rec.Code, rec.Body.String())
	}
	target := sshDecode[sshTargetResponse](t, rec).Target

	rec = sshDo(t, h, http.MethodPost, "/v1/ssh-targets/"+target.ID+"/tickets",
		map[string]any{"cols": 100, "rows": 30})
	if rec.Code != http.StatusPreconditionRequired ||
		decodedErrorCode(t, rec) != "ssh_target_host_key_unconfirmed" {
		t.Fatalf("unconfirmed ticket = %d %s", rec.Code, rec.Body.String())
	}

	if _, err := svc.Update(context.Background(), target.ID, sshtargets.Input{
		Name: target.Name, Host: target.Host, Port: target.Port, User: target.User,
		AuthType: sshtargets.AuthPassword, Secret: "top-secret",
		KnownHosts: knownHostsFixture(t),
	}); err != nil {
		t.Fatalf("set known_hosts: %v", err)
	}
	rec = sshDo(t, h, http.MethodPost, "/v1/ssh-targets/"+target.ID+"/tickets",
		map[string]any{"cols": 100, "rows": 30})
	if rec.Code != http.StatusCreated {
		t.Fatalf("ticket = %d: %s", rec.Code, rec.Body.String())
	}
	body := sshDecode[sshTicketBody](t, rec)
	if body.Ticket == "" || body.WSPath != "/api/v1/ssh-targets/ws" {
		t.Fatalf("ticket = %+v", body)
	}

	rec = sshDo(t, h, http.MethodGet, "/v1/ssh-targets/ws?ticket=bad", nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("bad ticket = %d", rec.Code)
	}
	rec = sshDo(t, h, http.MethodGet, "/v1/ssh-targets/ws?ticket="+body.Ticket, nil)
	if rec.Code != http.StatusUpgradeRequired {
		t.Fatalf("non-upgrade = %d: %s", rec.Code, rec.Body.String())
	}
}

func TestSSHUnknownTargetIs404(t *testing.T) {
	_, h := newSSHTestHandler(t, auth.RoleAdmin)
	rec := sshDo(t, h, http.MethodDelete, "/v1/ssh-targets/ssh_missing", nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
}
