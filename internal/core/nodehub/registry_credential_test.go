package nodehub

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestSetNodeCredentialUpdatesRowAndCache(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 8, 9, 10, 11, 12, 0, time.UTC)
	reg, db := newIdentityStore(t, &now)
	if _, err := reg.Create(ctx, CreateInput{NodeID: "node-a", Name: "web-1"}); err != nil {
		t.Fatalf("create: %v", err)
	}
	token, _, err := newIdentitySecret(credentialScheme)
	if err != nil {
		t.Fatal(err)
	}
	hash, prefix := identityHash(token), identityPrefix(token, credentialScheme)
	if err := reg.SetNodeCredential(ctx, "node-a", hash, prefix, 4, NodeStatusActive, now); err != nil {
		t.Fatalf("set credential: %v", err)
	}
	rec, ok := reg.Get("node-a")
	if !ok || rec.CredentialHash != hash || rec.CredentialPrefix != prefix ||
		rec.CredentialEpoch != 4 || rec.CredentialIssuedAt != identityTime(now) || rec.Status != NodeStatusActive {
		t.Fatalf("cached row = %+v", rec)
	}
	var storedHash, storedPrefix, issued, status string
	var epoch int
	if err := db.SQL().QueryRow(`SELECT credential_hash, credential_prefix, credential_epoch,
		COALESCE(credential_issued_at, ''), status FROM nodes WHERE node_id = 'node-a'`).
		Scan(&storedHash, &storedPrefix, &epoch, &issued, &status); err != nil {
		t.Fatalf("read row: %v", err)
	}
	if storedHash != hash || storedPrefix != prefix || epoch != 4 ||
		issued != identityTime(now) || status != NodeStatusActive {
		t.Fatalf("stored = %q/%q/%d/%q/%q", storedHash, storedPrefix, epoch, issued, status)
	}
}

func TestSetNodeCredentialRejectsUnknownAndBadStatus(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 8, 9, 10, 11, 12, 0, time.UTC)
	reg, _ := newIdentityStore(t, &now)
	if err := reg.SetNodeCredential(ctx, "ghost", "hash", "nct_abcd", 1, NodeStatusActive, now); !errors.Is(err, ErrNodeNotFound) {
		t.Fatalf("unknown node err = %v, want ErrNodeNotFound", err)
	}
	if _, err := reg.Create(ctx, CreateInput{NodeID: "node-a"}); err != nil {
		t.Fatal(err)
	}
	err := reg.SetNodeCredential(ctx, "node-a", "hash", "nct_abcd", 1, "enrolled", now)
	if err == nil || !strings.Contains(err.Error(), "invalid status") {
		t.Fatalf("bad status err = %v", err)
	}
	if rec, _ := reg.Get("node-a"); rec.CredentialHash != "" {
		t.Fatalf("rejected write changed the row: %+v", rec)
	}
}

func TestMarkNodeStatusTransitionsAndRevokedAt(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 9, 10, 11, 12, 13, 0, time.UTC)
	reg, db := newIdentityStore(t, &now)
	if _, err := reg.Create(ctx, CreateInput{NodeID: "node-a"}); err != nil {
		t.Fatal(err)
	}
	if err := reg.MarkNodeStatus(ctx, "node-a", NodeStatusPendingActivation); err != nil {
		t.Fatalf("pending_activation: %v", err)
	}
	if rec, _ := reg.Get("node-a"); rec.Status != NodeStatusPendingActivation {
		t.Fatalf("status = %q", rec.Status)
	}
	if err := reg.MarkNodeStatus(ctx, "node-a", NodeStatusActive); err != nil {
		t.Fatalf("active: %v", err)
	}
	now = now.Add(time.Minute)
	if err := reg.MarkNodeStatus(ctx, "node-a", NodeStatusRevoked); err != nil {
		t.Fatalf("revoked: %v", err)
	}
	var status, revoked string
	if err := db.SQL().QueryRow(`SELECT status, COALESCE(revoked_at, '') FROM nodes WHERE node_id = 'node-a'`).
		Scan(&status, &revoked); err != nil {
		t.Fatal(err)
	}
	if status != NodeStatusRevoked || revoked != identityTime(now) {
		t.Fatalf("stored = %q/%q, want revoked/%q", status, revoked, identityTime(now))
	}
	// A second revoke keeps the first timestamp, so the row records when the
	// credential actually died rather than the last retry.
	now = now.Add(time.Minute)
	if err := reg.MarkNodeStatus(ctx, "node-a", NodeStatusRevoked); err != nil {
		t.Fatal(err)
	}
	var again string
	if err := db.SQL().QueryRow(`SELECT COALESCE(revoked_at, '') FROM nodes WHERE node_id = 'node-a'`).Scan(&again); err != nil {
		t.Fatal(err)
	}
	if again != identityTime(now.Add(-time.Minute)) {
		t.Fatalf("revoked_at = %q, want the first stamp", again)
	}
	if err := reg.MarkNodeStatus(ctx, "node-a", NodeStatusRetired); err != nil {
		t.Fatalf("retired: %v", err)
	}
	if rec, _ := reg.Get("node-a"); rec.Status != NodeStatusRetired {
		t.Fatalf("status = %q, want retired", rec.Status)
	}
	if err := reg.MarkNodeStatus(ctx, "ghost", NodeStatusActive); !errors.Is(err, ErrNodeNotFound) {
		t.Fatalf("unknown err = %v, want ErrNodeNotFound", err)
	}
	if err := reg.MarkNodeStatus(ctx, "node-a", "zombie"); err == nil {
		t.Fatal("invalid status accepted")
	}
}
