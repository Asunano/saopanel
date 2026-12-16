package nodehub

// Repository tests for panel_client_keys. JWT mint/verify and the agent-side
// client_keys.json mirror are out of scope: these tests only prove the row,
// its normalization, the kid uniqueness rule and enabled/revoked semantics.

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"errors"
	"strings"
	"testing"
	"time"
)

func testClientPublicKey(t *testing.T) []byte {
	t.Helper()
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate ed25519 key: %v", err)
	}
	return pub
}

func boolPtr(v bool) *bool { return &v }

func TestCreateClientKeyDefaultsAndRow(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 10, 1, 2, 3, 4, 0, time.UTC)
	reg, db := newIdentityStore(t, &now)
	pub := testClientPublicKey(t)
	key, err := reg.CreateClientKey(ctx, CreateClientKeyInput{
		Name:      " panel-a ",
		PublicKey: pub,
		Scopes:    []string{"*:read", "sites:read"},
		NodeIDs:   []string{"node-a", "node-b"},
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if !strings.HasPrefix(key.ClientID, "pc_") || len(key.ClientID) <= len("pc_") {
		t.Fatalf("client_id = %q, want generated pc_ id", key.ClientID)
	}
	if key.Kind != ClientKeyKindPanel || !key.Enabled || key.KeyEpoch != 1 {
		t.Fatalf("defaults = %+v", key)
	}
	if key.Kid != clientKeyKidPrefix+identityHash(string(pub))[:clientKeyKidHexBytes] {
		t.Fatalf("kid = %q, want public-key hash default", key.Kid)
	}
	if key.Name != "panel-a" || !key.CreatedAt.Equal(now) || !key.RevokedAt.IsZero() || !key.LastUsedAt.IsZero() {
		t.Fatalf("metadata = %+v", key)
	}
	if !bytes.Equal(key.PublicKey, pub) || len(key.Scopes) != 2 || len(key.NodeIDs) != 2 {
		t.Fatalf("content = %+v", key)
	}
	var (
		pubText, scopesJSON, nodesJSON, created string
		revoked                                 sql.NullString
		enabled, epoch                          int
	)
	if err := db.SQL().QueryRow(`SELECT public_key, scopes_json, node_ids_json,
		enabled, key_epoch, created_at, revoked_at FROM panel_client_keys WHERE client_id = ?`,
		key.ClientID).Scan(&pubText, &scopesJSON, &nodesJSON, &enabled, &epoch, &created, &revoked); err != nil {
		t.Fatalf("read row: %v", err)
	}
	if pubText != base64.RawURLEncoding.EncodeToString(pub) {
		t.Fatalf("public_key = %q, want raw base64url", pubText)
	}
	if scopesJSON != `["*:read","sites:read"]` || nodesJSON != `["node-a","node-b"]` {
		t.Fatalf("json columns = %q/%q", scopesJSON, nodesJSON)
	}
	if enabled != 1 || epoch != 1 || created != identityTime(now) || revoked.Valid {
		t.Fatalf("row = enabled %d epoch %d created %q revoked %v", enabled, epoch, created, revoked)
	}
}

func TestCreateClientKeyRejectsInvalidFields(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 10, 2, 3, 4, 5, 0, time.UTC)
	reg, _ := newIdentityStore(t, &now)
	pub := testClientPublicKey(t)
	cases := []struct {
		name string
		in   CreateClientKeyInput
	}{
		{"short public key", CreateClientKeyInput{PublicKey: pub[:31], Scopes: []string{"*:read"}}},
		{"long public key", CreateClientKeyInput{PublicKey: append(append([]byte(nil), pub...), 0), Scopes: []string{"*:read"}}},
		{"bad kind", CreateClientKeyInput{Kind: "robot", PublicKey: pub, Scopes: []string{"*:read"}}},
		{"no scopes", CreateClientKeyInput{PublicKey: pub}},
		{"blank scope", CreateClientKeyInput{PublicKey: pub, Scopes: []string{" "}}},
		{"write scope", CreateClientKeyInput{PublicKey: pub, Scopes: []string{"sites:write"}}},
		{"wildcard write", CreateClientKeyInput{PublicKey: pub, Scopes: []string{"*:write"}}},
		{"local admin", CreateClientKeyInput{PublicKey: pub, Scopes: []string{"local-admin"}}},
		{"terminal", CreateClientKeyInput{PublicKey: pub, Scopes: []string{"terminal"}}},
		{"unknown domain", CreateClientKeyInput{PublicKey: pub, Scopes: []string{"bogus:read"}}},
		{"bad node id", CreateClientKeyInput{PublicKey: pub, Scopes: []string{"*:read"}, NodeIDs: []string{"bad node"}}},
		{"blank node id", CreateClientKeyInput{PublicKey: pub, Scopes: []string{"*:read"}, NodeIDs: []string{""}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := reg.CreateClientKey(ctx, tc.in); !errors.Is(err, ErrInvalidClientKey) {
				t.Fatalf("err = %v, want ErrInvalidClientKey", err)
			}
		})
	}
}

func TestCreateClientKeyConflicts(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 10, 3, 4, 5, 6, 0, time.UTC)
	reg, _ := newIdentityStore(t, &now)
	base := CreateClientKeyInput{PublicKey: testClientPublicKey(t), Scopes: []string{"*:read"}}
	if _, err := reg.CreateClientKey(ctx, CreateClientKeyInput{
		ClientID: "pc_fixed", Kid: "pk_shared", PublicKey: base.PublicKey, Scopes: base.Scopes,
	}); err != nil {
		t.Fatalf("create seed: %v", err)
	}
	// Same explicit client_id must not be reused even with another key.
	if _, err := reg.CreateClientKey(ctx, CreateClientKeyInput{
		ClientID: "pc_fixed", PublicKey: testClientPublicKey(t), Scopes: base.Scopes,
	}); !errors.Is(err, ErrConflict) {
		t.Fatalf("duplicate client_id err = %v, want ErrConflict", err)
	}
	// An explicit kid is globally unique.
	if _, err := reg.CreateClientKey(ctx, CreateClientKeyInput{
		ClientID: "pc_other", Kid: "pk_shared", PublicKey: testClientPublicKey(t), Scopes: base.Scopes,
	}); !errors.Is(err, ErrConflict) {
		t.Fatalf("duplicate kid err = %v, want ErrConflict", err)
	}
	// The default kid is derived from the key, so re-registering the same key
	// under another client_id collides too.
	pub := testClientPublicKey(t)
	if _, err := reg.CreateClientKey(ctx, CreateClientKeyInput{
		ClientID: "pc_default", PublicKey: pub, Scopes: base.Scopes,
	}); err != nil {
		t.Fatalf("create default kid: %v", err)
	}
	if _, err := reg.CreateClientKey(ctx, CreateClientKeyInput{
		ClientID: "pc_third", PublicKey: pub, Scopes: base.Scopes,
	}); !errors.Is(err, ErrConflict) {
		t.Fatalf("same public key err = %v, want ErrConflict", err)
	}
}

func TestListGetAndResolveClientKey(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 10, 4, 5, 6, 7, 0, time.UTC)
	reg, _ := newIdentityStore(t, &now)
	for _, in := range []CreateClientKeyInput{
		{ClientID: "pc_a", Name: "A", Kind: ClientKeyKindPanel, PublicKey: testClientPublicKey(t), Scopes: []string{"*:read"}},
		{ClientID: "pc_b", Name: "B", Kind: ClientKeyKindApp, PublicKey: testClientPublicKey(t), Scopes: []string{"sites:read", "jobs:read"}, NodeIDs: []string{"node-b"}},
	} {
		if _, err := reg.CreateClientKey(ctx, in); err != nil {
			t.Fatalf("create %s: %v", in.ClientID, err)
		}
	}
	list, err := reg.ListClientKeys(ctx)
	if err != nil || len(list) != 2 {
		t.Fatalf("list = %+v, %v", list, err)
	}
	if list[0].ClientID != "pc_a" || list[1].ClientID != "pc_b" {
		t.Fatalf("list order = %q/%q, want created_at then client_id", list[0].ClientID, list[1].ClientID)
	}
	got, err := reg.GetClientKey(ctx, "pc_b")
	if err != nil || got.Name != "B" || got.Kind != ClientKeyKindApp || len(got.NodeIDs) != 1 {
		t.Fatalf("get = %+v, %v", got, err)
	}
	if _, err := reg.GetClientKey(ctx, "pc_missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("get missing err = %v, want ErrNotFound", err)
	}
	resolved, err := reg.ResolveClientKey(ctx, got.Kid)
	if err != nil || resolved.ClientID != "pc_b" {
		t.Fatalf("resolve = %+v, %v", resolved, err)
	}
	if _, err := reg.ResolveClientKey(ctx, "pk_missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("resolve missing err = %v, want ErrNotFound", err)
	}
}

func TestSetEnabledClientKey(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 10, 5, 6, 7, 8, 0, time.UTC)
	reg, _ := newIdentityStore(t, &now)
	key, err := reg.CreateClientKey(ctx, CreateClientKeyInput{
		PublicKey: testClientPublicKey(t), Scopes: []string{"*:read"},
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if err := reg.SetEnabled(ctx, key.ClientID, false); err != nil {
		t.Fatalf("disable: %v", err)
	}
	if _, err := reg.ResolveClientKey(ctx, key.Kid); !errors.Is(err, ErrNotFound) {
		t.Fatalf("resolve disabled err = %v, want ErrNotFound", err)
	}
	if got, _ := reg.GetClientKey(ctx, key.ClientID); got.Enabled {
		t.Fatalf("enabled = true after disable: %+v", got)
	}
	if err := reg.SetEnabled(ctx, key.ClientID, true); err != nil {
		t.Fatalf("enable: %v", err)
	}
	if _, err := reg.ResolveClientKey(ctx, key.Kid); err != nil {
		t.Fatalf("resolve re-enabled: %v", err)
	}
	// A key may be registered disabled for staged deployment.
	disabled, err := reg.CreateClientKey(ctx, CreateClientKeyInput{
		PublicKey: testClientPublicKey(t), Scopes: []string{"events:read"}, Enabled: boolPtr(false),
	})
	if err != nil {
		t.Fatalf("create disabled: %v", err)
	}
	if _, err := reg.ResolveClientKey(ctx, disabled.Kid); !errors.Is(err, ErrNotFound) {
		t.Fatalf("resolve staged err = %v, want ErrNotFound", err)
	}
	if err := reg.SetEnabled(ctx, disabled.ClientID, true); err != nil {
		t.Fatalf("enable staged: %v", err)
	}
	if err := reg.SetEnabled(ctx, "pc_missing", true); !errors.Is(err, ErrNotFound) {
		t.Fatalf("enable missing err = %v, want ErrNotFound", err)
	}
}

func TestRevokeClientKey(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 10, 6, 7, 8, 9, 0, time.UTC)
	reg, _ := newIdentityStore(t, &now)
	key, err := reg.CreateClientKey(ctx, CreateClientKeyInput{
		PublicKey: testClientPublicKey(t), Scopes: []string{"*:read"},
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	now = now.Add(time.Minute)
	if err := reg.RevokeClientKey(ctx, key.ClientID); err != nil {
		t.Fatalf("revoke: %v", err)
	}
	got, err := reg.GetClientKey(ctx, key.ClientID)
	if err != nil || got.Enabled || !got.RevokedAt.Equal(now) {
		t.Fatalf("revoked row = %+v, %v", got, err)
	}
	if _, err := reg.ResolveClientKey(ctx, key.Kid); !errors.Is(err, ErrNotFound) {
		t.Fatalf("resolve revoked err = %v, want ErrNotFound", err)
	}
	// A second revoke is idempotent and keeps the first timestamp.
	now = now.Add(time.Minute)
	if err := reg.RevokeClientKey(ctx, key.ClientID); err != nil {
		t.Fatalf("second revoke: %v", err)
	}
	if got, _ := reg.GetClientKey(ctx, key.ClientID); !got.RevokedAt.Equal(now.Add(-time.Minute)) {
		t.Fatalf("revoked_at = %v, want first stamp", got.RevokedAt)
	}
	if err := reg.SetEnabled(ctx, key.ClientID, true); !errors.Is(err, ErrConflict) {
		t.Fatalf("enable revoked err = %v, want ErrConflict", err)
	}
	if err := reg.RevokeClientKey(ctx, "pc_missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("revoke missing err = %v, want ErrNotFound", err)
	}
}
