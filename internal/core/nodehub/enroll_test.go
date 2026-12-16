package nodehub

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"saopanel/internal/core/store"
)

func newIdentityStore(t *testing.T, now *time.Time) (*Registry, *store.DB) {
	t.Helper()
	db := openTestStore(t, filepath.Join(t.TempDir(), "panel.db"))
	t.Cleanup(func() { _ = db.Close() })
	reg := NewRegistry(RegistryOptions{DB: db, Logger: testLogger(), Now: func() time.Time { return *now }})
	return reg, db
}

func mustEnroll(t *testing.T, reg *Registry, nodeID string, ttl time.Duration) (string, Enrollment) {
	t.Helper()
	token, e, err := reg.CreateEnrollment(context.Background(), nodeID, nodeID+"-name", nil, "tester", ttl)
	if err != nil {
		t.Fatalf("create enrollment %s: %v", nodeID, err)
	}
	return token, e
}

func mustCredential(t *testing.T, reg *Registry, nodeID string) (string, Credential) {
	t.Helper()
	token, c, err := reg.IssueCredential(context.Background(), nodeID)
	if err != nil {
		t.Fatalf("issue credential %s: %v", nodeID, err)
	}
	return token, c
}

func TestEnrollmentCreateConsumeOnce(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	reg, db := newIdentityStore(t, &now)
	token, e, err := reg.CreateEnrollment(ctx, "node-a", "web-1", map[string]string{"env": "prod"}, "alice", 20*time.Minute)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if !strings.HasPrefix(token, "enr_") || len(token) != len("enr_")+43 {
		t.Fatalf("token = %q, want enr_ + 43 base64url chars", token)
	}
	if e.NodeID != "node-a" || e.Name != "web-1" || e.CreatedBy != "alice" || e.Labels["env"] != "prod" {
		t.Fatalf("enrollment = %+v", e)
	}
	if e.TokenPrefix != identityPrefix(token, enrollScheme) || !e.ExpiresAt.Equal(now.Add(20*time.Minute)) {
		t.Fatalf("prefix/expiry = %q/%v", e.TokenPrefix, e.ExpiresAt)
	}
	var hash, prefix string
	if err := db.SQL().QueryRow(`SELECT token_hash, token_prefix FROM node_enrollments WHERE id = ?`, e.ID).Scan(&hash, &prefix); err != nil {
		t.Fatalf("read row: %v", err)
	}
	if hash != identityHash(token) || len(hash) != 64 || prefix != e.TokenPrefix {
		t.Fatalf("stored hash/prefix = %q/%q, plaintext must not be stored", hash, prefix)
	}
	if got, err := reg.GetEnrollment(ctx, e.ID); err != nil || got.ID != e.ID {
		t.Fatalf("get = %+v/%v", got, err)
	}
	if list, err := reg.ListEnrollments(ctx); err != nil || len(list) != 1 {
		t.Fatalf("list = %d/%v", len(list), err)
	}
	now = now.Add(time.Minute)
	used, err := reg.ConsumeEnrollment(ctx, token, "node-a", " 10.0.0.9 ")
	if err != nil {
		t.Fatalf("consume: %v", err)
	}
	if used.UsedAt.IsZero() || used.UsedIP != "10.0.0.9" {
		t.Fatalf("used = %+v", used)
	}
	var usedAt, usedIP string
	if err := db.SQL().QueryRow(`SELECT COALESCE(used_at, ''), used_ip FROM node_enrollments WHERE id = ?`, e.ID).Scan(&usedAt, &usedIP); err != nil {
		t.Fatalf("read used row: %v", err)
	}
	if usedAt != identityTime(now) || usedIP != "10.0.0.9" {
		t.Fatalf("stored used_at/ip = %q/%q", usedAt, usedIP)
	}
	if _, err := reg.ConsumeEnrollment(ctx, token, "node-a", "10.0.0.9"); !errors.Is(err, ErrUsed) {
		t.Fatalf("second consume err = %v, want ErrUsed", err)
	}
}

func TestEnrollmentRejections(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 2, 3, 4, 5, 6, 0, time.UTC)
	reg, _ := newIdentityStore(t, &now)
	expired, _ := mustEnroll(t, reg, "node-a", time.Minute)
	now = now.Add(2 * time.Minute)
	revoked, revokedRow := mustEnroll(t, reg, "node-a", 20*time.Minute)
	mismatch, _ := mustEnroll(t, reg, "node-a", 20*time.Minute)
	if err := reg.RevokeEnrollment(ctx, revokedRow.ID); err != nil {
		t.Fatalf("revoke: %v", err)
	}
	cases := []struct {
		name, token, nodeID string
		want                error
	}{
		{"expired", expired, "node-a", ErrExpired},
		{"revoked", revoked, "node-a", ErrRevoked},
		{"mismatch", mismatch, "node-b", ErrNodeMismatch},
		{"unknown", "enr_" + strings.Repeat("A", 43), "node-a", ErrNotFound},
		{"not-enrollment", "nct_" + strings.Repeat("A", 43), "node-a", ErrNotFound},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := reg.ConsumeEnrollment(ctx, tc.token, tc.nodeID, "10.0.0.1"); !errors.Is(err, tc.want) {
				t.Fatalf("consume %s err = %v, want %v", tc.name, err, tc.want)
			}
		})
	}
	if _, err := reg.ConsumeEnrollment(ctx, mismatch, "node-a", "10.0.0.1"); err != nil {
		t.Fatalf("token must survive a node mismatch: %v", err)
	}
	if err := reg.RevokeEnrollment(ctx, revokedRow.ID); err != nil {
		t.Fatalf("revoke must be idempotent: %v", err)
	}
}

func TestEnrollmentNodeIsolation(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)
	reg, _ := newIdentityStore(t, &now)
	aToken, _ := mustEnroll(t, reg, "node-a", 20*time.Minute)
	bToken, bRow := mustEnroll(t, reg, "node-b", 20*time.Minute)
	if _, err := reg.ConsumeEnrollment(ctx, aToken, "node-a", "1.1.1.1"); err != nil {
		t.Fatalf("consume a: %v", err)
	}
	if row, err := reg.GetEnrollment(ctx, bRow.ID); err != nil || !row.UsedAt.IsZero() {
		t.Fatalf("b was touched by a: %+v/%v", row, err)
	}
	if _, err := reg.ConsumeEnrollment(ctx, bToken, "node-b", "2.2.2.2"); err != nil {
		t.Fatalf("consume b: %v", err)
	}
	cToken, _ := mustEnroll(t, reg, "node-a", 20*time.Minute)
	if _, err := reg.ConsumeEnrollment(ctx, cToken, "node-b", "3.3.3.3"); !errors.Is(err, ErrNodeMismatch) {
		t.Fatalf("cross-node consume err = %v, want ErrNodeMismatch", err)
	}
}

func TestCredentialIssueEpochCurrentAndRotate(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 4, 5, 6, 7, 8, 0, time.UTC)
	reg, db := newIdentityStore(t, &now)
	token1, c1 := mustCredential(t, reg, "node-a")
	if !strings.HasPrefix(token1, "nct_") || len(token1) != len("nct_")+43 {
		t.Fatalf("token = %q, want nct_ + 43 base64url chars", token1)
	}
	if c1.Epoch != 1 || c1.Status != "current" || c1.Prefix != identityPrefix(token1, credentialScheme) || c1.Hash != identityHash(token1) {
		t.Fatalf("credential = %+v", c1)
	}
	now = now.Add(10 * time.Second)
	token2, c2 := mustCredential(t, reg, "node-a")
	if c2.Epoch != 2 {
		t.Fatalf("second epoch = %d, want 2", c2.Epoch)
	}
	var status, notAfter string
	if err := db.SQL().QueryRow(`SELECT status, COALESCE(not_after, '') FROM node_credentials WHERE node_id = 'node-a' AND epoch = 1`).Scan(&status, &notAfter); err != nil {
		t.Fatalf("read old row: %v", err)
	}
	if status != "retiring" || notAfter != identityTime(now.Add(60*time.Second)) {
		t.Fatalf("old row = %q/%q, want retiring + 60s overlap", status, notAfter)
	}
	cur, ok := reg.CurrentCredential("node-a")
	if !ok || cur.Epoch != 2 || cur.Status != "current" {
		t.Fatalf("current = %+v/%v", cur, ok)
	}
	if _, cb := mustCredential(t, reg, "node-b"); cb.Epoch != 1 {
		t.Fatalf("node-b epoch = %d, want 1 (per-node epochs)", cb.Epoch)
	}
	token3, c3, err := reg.RotateCredential(ctx, "node-a")
	if err != nil || c3.Epoch != 3 {
		t.Fatalf("rotate = %+v/%v", c3, err)
	}
	if _, err := reg.VerifyCredential(ctx, token3, "node-a"); err != nil {
		t.Fatalf("verify rotated: %v", err)
	}
	var stored string
	if err := db.SQL().QueryRow(`SELECT credential_hash FROM node_credentials WHERE node_id = 'node-a' AND epoch = 2`).Scan(&stored); err != nil {
		t.Fatalf("read hash: %v", err)
	}
	if stored != identityHash(token2) || stored == token2 {
		t.Fatalf("stored credential hash is not the sha256 of the token")
	}
}

func TestCredentialRetiringOverlap(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 5, 6, 7, 8, 9, 0, time.UTC)
	reg, _ := newIdentityStore(t, &now)
	oldToken, _ := mustCredential(t, reg, "node-a")
	now = now.Add(10 * time.Second)
	newToken, newCred := mustCredential(t, reg, "node-a")
	now = now.Add(20 * time.Second) // old window ends at t0+70
	if c, err := reg.VerifyCredential(ctx, oldToken, "node-a"); err != nil || c.Status != "retiring" {
		t.Fatalf("old token inside overlap = %+v/%v", c, err)
	}
	if c, err := reg.VerifyCredential(ctx, newToken, "node-a"); err != nil || c.Epoch != newCred.Epoch {
		t.Fatalf("new token = %+v/%v", c, err)
	}
	now = now.Add(41 * time.Second)
	if _, err := reg.VerifyCredential(ctx, oldToken, "node-a"); !errors.Is(err, ErrExpired) {
		t.Fatalf("old token after overlap err = %v, want ErrExpired", err)
	}
	if _, err := reg.VerifyCredential(ctx, newToken, "node-a"); err != nil {
		t.Fatalf("new token after overlap: %v", err)
	}
}

func TestCredentialVerifyRejectsWrongTokenAndPending(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 6, 7, 8, 9, 10, 0, time.UTC)
	reg, db := newIdentityStore(t, &now)
	token, c := mustCredential(t, reg, "node-a")
	other, _ := mustCredential(t, reg, "node-b")
	if _, err := reg.VerifyCredential(ctx, token, "node-b"); !errors.Is(err, ErrNodeMismatch) {
		t.Fatalf("cross-node verify err = %v, want ErrNodeMismatch", err)
	}
	if _, err := reg.VerifyCredential(ctx, other, "node-a"); !errors.Is(err, ErrNodeMismatch) {
		t.Fatalf("cross-node verify err = %v, want ErrNodeMismatch", err)
	}
	for _, bad := range []string{"", "nct_short", "enr_" + strings.Repeat("A", 43), "nct_" + strings.Repeat("A", 43)} {
		if _, err := reg.VerifyCredential(ctx, bad, "node-a"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("verify %q err = %v, want ErrNotFound", bad, err)
		}
	}
	if got, err := reg.VerifyCredential(ctx, token, "node-a"); err != nil || got.Epoch != c.Epoch {
		t.Fatalf("verify current = %+v/%v", got, err)
	}
	if _, err := db.SQL().Exec(`UPDATE node_credentials SET status = 'pending', not_after = ? WHERE node_id = 'node-a' AND epoch = ?`, identityTime(now.Add(time.Minute)), c.Epoch); err != nil {
		t.Fatalf("mark pending: %v", err)
	}
	if _, err := reg.VerifyCredential(ctx, token, "node-a"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("pending verify err = %v, want ErrNotFound", err)
	}
}

func TestCredentialRevokeIsolation(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 7, 8, 9, 10, 11, 0, time.UTC)
	reg, db := newIdentityStore(t, &now)
	aToken, _ := mustCredential(t, reg, "node-a")
	bToken, bCred := mustCredential(t, reg, "node-b")
	if err := reg.RevokeCredentials(ctx, "node-a"); err != nil {
		t.Fatalf("revoke a: %v", err)
	}
	if _, err := reg.VerifyCredential(ctx, aToken, "node-a"); !errors.Is(err, ErrRevoked) {
		t.Fatalf("revoked verify err = %v, want ErrRevoked", err)
	}
	if _, ok := reg.CurrentCredential("node-a"); ok {
		t.Fatalf("revoked node still has a current credential")
	}
	if _, err := reg.VerifyCredential(ctx, bToken, "node-b"); err != nil {
		t.Fatalf("node-b must survive node-a revoke: %v", err)
	}
	if cur, ok := reg.CurrentCredential("node-b"); !ok || cur.Epoch != bCred.Epoch {
		t.Fatalf("node-b current = %+v/%v", cur, ok)
	}
	if err := reg.RevokeCredentials(ctx, "node-a"); err != nil {
		t.Fatalf("revoke must be idempotent: %v", err)
	}
	if err := reg.RevokeCredentials(ctx, "node-missing"); err != nil {
		t.Fatalf("revoke missing must be a no-op: %v", err)
	}
	var status, revoked string
	if err := db.SQL().QueryRow(`SELECT status, COALESCE(revoked_at, '') FROM node_credentials WHERE node_id = 'node-a'`).Scan(&status, &revoked); err != nil {
		t.Fatalf("read revoked row: %v", err)
	}
	if status != "revoked" || revoked == "" {
		t.Fatalf("revoked row = %q/%q", status, revoked)
	}
}
