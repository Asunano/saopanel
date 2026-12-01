package security

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"saopanel/internal/core/store"
)

func TestTwoFactorReadsAuthTOTPTable(t *testing.T) {
	db, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "panel.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.SQL().Exec(`INSERT INTO users
		(username, password_hash, role, created_at, updated_at)
		VALUES ('admin', 'x', 'admin', 1, 1)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL().Exec(`INSERT INTO auth_totp
		(user_id, secret_cipher, enabled, enabled_at, updated_at)
		VALUES (1, 'ciphertext', 1, ?, 1)`, 1); err != nil {
		t.Fatal(err)
	}
	m := New(Deps{DB: db.SQL()})
	got := m.twoFactor(context.Background())
	if !got.Available || !got.Enabled || got.State != "enabled" || got.UsersOn != 1 {
		t.Fatalf("enabled TOTP = %+v", got)
	}
}

func TestTwoFactorReportsPendingTOTP(t *testing.T) {
	db, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "panel.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.SQL().Exec(`INSERT INTO users
		(username, password_hash, role, created_at, updated_at)
		VALUES ('admin', 'x', 'admin', 1, 1)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL().Exec(`INSERT INTO auth_totp
		(user_id, secret_cipher, enabled, updated_at)
		VALUES (1, 'ciphertext', 0, 1)`); err != nil {
		t.Fatal(err)
	}
	m := New(Deps{DB: db.SQL()})
	got := m.twoFactor(context.Background())
	if !got.Available || got.Enabled || got.State != "disabled" {
		t.Fatalf("pending TOTP = %+v", got)
	}
	if !strings.Contains(got.Reason, "待确认") {
		t.Fatalf("reason = %q", got.Reason)
	}
}
