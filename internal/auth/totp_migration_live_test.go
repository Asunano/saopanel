package auth

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"saopanel/internal/core/store"
)

// TestPerUserMigrationKeepsLegacyAdminTotpWorking proves the stronger
// contract: the legacy singleton ciphertext is not only copied, it still
// decrypts with the same auth.key and both the old TOTP code and an old
// recovery code still complete login after the migration.
func TestPerUserMigrationKeepsLegacyAdminTotpWorking(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "panel.db")
	keyPath := filepath.Join(dir, "secrets", "auth.key")
	now := time.Unix(1_700_000_000, 0)

	db, err := store.Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	svc, err := NewWithKey(db.SQL(), keyPath)
	if err != nil {
		t.Fatalf("NewWithKey: %v", err)
	}
	svc.now = func() time.Time { return now }
	if _, err := svc.Setup(ctx, "admin", "saopanel2026"); err != nil {
		t.Fatalf("setup: %v", err)
	}
	setup, raw, recovery := enableLegacyTotp(t, svc, now)
	if setup.Account != "admin" {
		t.Fatalf("setup account = %q", setup.Account)
	}
	downgradeLiveTOTP(t, db)
	if err := db.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	ResetTOTPKeyCache()

	upgraded, err := store.Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("reopen store: %v", err)
	}
	defer upgraded.Close()
	svc2, err := NewWithKey(upgraded.SQL(), keyPath)
	if err != nil {
		t.Fatalf("NewWithKey after migration: %v", err)
	}
	loginAt := now.Add(TOTPPeriod)
	svc2.now = func() time.Time { return loginAt }
	assertMigratedLogin(t, svc2, codeAt(raw, loginAt), recovery)
}

func enableLegacyTotp(t *testing.T, svc *Service, now time.Time) (TOTPSetup, []byte, string) {
	t.Helper()
	ctx := context.Background()
	setup, err := svc.BeginTOTPSetup(ctx)
	if err != nil {
		t.Fatalf("BeginTOTPSetup: %v", err)
	}
	raw, err := decodeTOTPSecret(setup.Secret)
	if err != nil {
		t.Fatalf("decode secret: %v", err)
	}
	res, err := svc.EnableTOTP(ctx, codeAt(raw, now.Add(-TOTPPeriod)), "")
	if err != nil {
		t.Fatalf("EnableTOTP: %v", err)
	}
	return setup, raw, res.RecoveryCodes[0]
}

func downgradeLiveTOTP(t *testing.T, db *store.DB) {
	t.Helper()
	var (
		cipher                           string
		enabled                          int
		enabledAt, lastStep, pending, up int64
	)
	if err := db.SQL().QueryRow(`SELECT secret_cipher, enabled, enabled_at,
		last_used_step, pending_at, updated_at FROM auth_totp`).
		Scan(&cipher, &enabled, &enabledAt, &lastStep, &pending, &up); err != nil {
		t.Fatalf("read live TOTP: %v", err)
	}
	type code struct {
		hash      string
		createdAt int64
		usedAt    int64
	}
	rows, err := db.SQL().Query(
		`SELECT code_hash, created_at, used_at FROM auth_recovery_codes`)
	if err != nil {
		t.Fatalf("read live codes: %v", err)
	}
	var codes []code
	for rows.Next() {
		var c code
		if err := rows.Scan(&c.hash, &c.createdAt, &c.usedAt); err != nil {
			rows.Close()
			t.Fatalf("scan live code: %v", err)
		}
		codes = append(codes, c)
	}
	if err := rows.Close(); err != nil {
		t.Fatalf("close live codes: %v", err)
	}
	downgradeTOTP(t, db)
	if _, err := db.SQL().Exec(`INSERT INTO auth_totp
		(id, secret_cipher, enabled, enabled_at, last_used_step, pending_at, updated_at)
		VALUES (1, ?, ?, ?, ?, ?, ?)`,
		cipher, enabled, enabledAt, lastStep, pending, up); err != nil {
		t.Fatalf("insert old TOTP: %v", err)
	}
	for _, c := range codes {
		if _, err := db.SQL().Exec(`INSERT INTO auth_recovery_codes
			(code_hash, created_at, used_at) VALUES (?, ?, ?)`,
			c.hash, c.createdAt, c.usedAt); err != nil {
			t.Fatalf("insert old code: %v", err)
		}
	}
	if _, err := db.SQL().Exec(
		`DELETE FROM schema_migrations WHERE version = '0038_per_user_totp.sql'`); err != nil {
		t.Fatalf("clear migration marker: %v", err)
	}
}

func assertMigratedLogin(t *testing.T, svc *Service, code, recovery string) {
	t.Helper()
	ctx := context.Background()
	login, err := svc.Login(ctx, LoginInput{
		Username: "admin", Password: "saopanel2026",
		IP: "203.0.113.9", UserAgent: "test",
	})
	if err != nil {
		t.Fatalf("login after migration: %v", err)
	}
	if !login.TwoFactorRequired {
		t.Fatal("migrated admin no longer requires 2FA")
	}
	if _, err := svc.LoginSecondFactor(ctx, login.Challenge, code, "203.0.113.9", "test"); err != nil {
		t.Fatalf("migrated admin TOTP rejected: %v", err)
	}
	second, err := svc.Login(ctx, LoginInput{
		Username: "admin", Password: "saopanel2026",
		IP: "203.0.113.9", UserAgent: "test",
	})
	if err != nil {
		t.Fatalf("second login: %v", err)
	}
	if _, err := svc.LoginSecondFactor(ctx, second.Challenge, recovery, "203.0.113.9", "test"); err != nil {
		t.Fatalf("migrated recovery code rejected: %v", err)
	}
}
