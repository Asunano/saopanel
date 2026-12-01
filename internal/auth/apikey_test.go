package auth

import (
	"errors"
	"strings"
	"testing"
)

func TestAPIKeyCreateAuthenticateRevoke(t *testing.T) {
	svc, ctx := setupAdmin(t)
	key, token, err := svc.CreateAPIKey(ctx, "admin", APIKeyCreate{
		Name: "deploy", Role: RoleOperator,
	})
	if err != nil {
		t.Fatalf("create key: %v", err)
	}
	if !strings.HasPrefix(token, "pk_") || len(token) < 40 {
		t.Fatalf("token shape = %q", token)
	}
	if key.Prefix != token[:12] {
		t.Fatalf("prefix = %q, want %q", key.Prefix, token[:12])
	}

	// The database stores a hash, never the plaintext token.
	var stored string
	if err := svc.db.QueryRowContext(ctx, `SELECT hash FROM sp_api_keys WHERE id = ?`, key.ID).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if stored == token || stored != hashToken(token) {
		t.Fatalf("stored = %q, want sha256 hash", stored)
	}

	u, ok, err := svc.AuthenticateAPIKey(ctx, token)
	if err != nil || !ok {
		t.Fatalf("authenticate = %v %v", ok, err)
	}
	if u.Role != RoleOperator || !u.APIKey || u.Username != "key:deploy" {
		t.Fatalf("principal = %+v", u)
	}
	list, err := svc.ListAPIKeys(ctx)
	if err != nil || len(list) != 1 {
		t.Fatalf("list = %+v err=%v", list, err)
	}
	if list[0].LastUsedAt == 0 {
		t.Fatal("last_used_at was not updated")
	}

	if err := svc.RevokeAPIKey(ctx, "admin", key.ID); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := svc.AuthenticateAPIKey(ctx, token); ok {
		t.Fatal("revoked key must not authenticate")
	}
	if err := svc.RevokeAPIKey(ctx, "admin", key.ID); !errors.Is(err, ErrAPIKeyNotFound) {
		t.Fatalf("second revoke err = %v", err)
	}
}

func TestAPIKeyExpiry(t *testing.T) {
	svc, ctx := setupAdmin(t)
	key, token, err := svc.CreateAPIKey(ctx, "admin", APIKeyCreate{
		Name: "short", Role: RoleViewer, ExpiresAt: svc.now().Unix() + 3600,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.db.ExecContext(ctx,
		`UPDATE sp_api_keys SET expires_at = ? WHERE id = ?`, svc.now().Unix()-1, key.ID); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := svc.AuthenticateAPIKey(ctx, token); ok {
		t.Fatal("expired key must not authenticate")
	}
}

func TestAPIKeyScopesAndValidation(t *testing.T) {
	svc, ctx := setupAdmin(t)
	if _, _, err := svc.CreateAPIKey(ctx, "admin", APIKeyCreate{
		Name: "bad", Role: RoleOperator, Scopes: []string{ScopeDestructive},
	}); !errors.Is(err, ErrScopeInvalid) {
		t.Fatalf("operator destructive err = %v", err)
	}
	key, _, err := svc.CreateAPIKey(ctx, "admin", APIKeyCreate{
		Name: "admin-ci", Role: RoleAdmin, Scopes: []string{ScopeDestructive},
	})
	if err != nil {
		t.Fatalf("admin destructive key: %v", err)
	}
	if !AllowsDestructive(key.Scopes) {
		t.Fatal("admin key should carry destructive scope")
	}
	if _, _, err := svc.CreateAPIKey(ctx, "admin", APIKeyCreate{
		Name: "", Role: RoleViewer,
	}); !errors.Is(err, ErrAPIKeyName) {
		t.Fatalf("empty name err = %v", err)
	}
	if _, _, err := svc.CreateAPIKey(ctx, "admin", APIKeyCreate{
		Name: "past", Role: RoleViewer, ExpiresAt: svc.now().Unix() - 1,
	}); !errors.Is(err, ErrAPIKeyExpiry) {
		t.Fatalf("past expiry err = %v", err)
	}
	if _, _, err := svc.CreateAPIKey(ctx, "admin", APIKeyCreate{
		Name: "unknown", Role: "root",
	}); !errors.Is(err, ErrRoleInvalid) {
		t.Fatalf("bad role err = %v", err)
	}
}

func TestAPIKeyTokenIsUnique(t *testing.T) {
	svc, ctx := setupAdmin(t)
	_, a, _ := svc.CreateAPIKey(ctx, "admin", APIKeyCreate{Name: "a", Role: RoleViewer})
	_, b, _ := svc.CreateAPIKey(ctx, "admin", APIKeyCreate{Name: "b", Role: RoleViewer})
	if a == b {
		t.Fatal("two keys shared a token")
	}
}
