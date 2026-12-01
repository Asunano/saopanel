package auth

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"saopanel/internal/core/audit"
	"saopanel/internal/core/store"
)

func enableSecondFactorFor(t *testing.T, h *totpHarness, userID int64) (TOTPSetup, TOTPEnableResult, []byte) {
	t.Helper()
	ctx := context.Background()
	setup, err := h.svc.BeginTOTPSetupFor(ctx, userID)
	if err != nil {
		t.Fatalf("BeginTOTPSetupFor(%d): %v", userID, err)
	}
	raw, err := decodeTOTPSecret(setup.Secret)
	if err != nil {
		t.Fatalf("decode secret: %v", err)
	}
	code := codeAt(raw, h.now.Add(-time.Duration(TOTPPeriod/time.Second)*time.Second))
	res, err := h.svc.EnableTOTPFor(ctx, userID, code, "")
	if err != nil {
		t.Fatalf("EnableTOTPFor(%d): %v", userID, err)
	}
	return setup, res, raw
}

func createSecondUser(t *testing.T, h *totpHarness, username string) UserInfo {
	t.Helper()
	u, err := h.svc.CreateUser(context.Background(), "admin", UserCreate{
		Username: username,
		Password: "Vie-Passw0rd!9",
		Role:     RoleViewer,
	})
	if err != nil {
		t.Fatalf("CreateUser(%s): %v", username, err)
	}
	return u
}

func loginPassword(t *testing.T, h *totpHarness, username, password string) LoginResult {
	t.Helper()
	res, err := h.svc.Login(context.Background(), LoginInput{
		Username: username, Password: password,
		IP: "203.0.113.9", UserAgent: "test",
	})
	if err != nil {
		t.Fatalf("Login(%s): %v", username, err)
	}
	return res
}

func TestPerUserTOTPMigrationKeepsLegacyAdminEnrolment(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "panel.db")
	db, err := store.Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	seedLegacyTOTP(t, db)
	if err := db.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	upgraded, err := store.Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("reopen store: %v", err)
	}
	defer upgraded.Close()
	assertMigratedTOTP(t, upgraded)
}

func seedLegacyTOTP(t *testing.T, db *store.DB) {
	t.Helper()
	// Two administrators: the migration must pick the lower id.
	if _, err := db.SQL().Exec(`INSERT INTO users
		(username, password_hash, role, created_at, updated_at)
		VALUES ('admin', 'x', 'admin', 1, 1), ('admin2', 'x', 'admin', 2, 2)`,
	); err != nil {
		t.Fatalf("insert users: %v", err)
	}
	downgradeTOTP(t, db)
	if _, err := db.SQL().Exec(`INSERT INTO auth_totp
		(id, secret_cipher, enabled, enabled_at, last_used_step, pending_at, updated_at)
		VALUES (1, 'legacy-cipher', 1, 111, 222, 333, 444)`); err != nil {
		t.Fatalf("insert legacy TOTP: %v", err)
	}
	if _, err := db.SQL().Exec(`INSERT INTO auth_recovery_codes
		(code_hash, created_at, used_at) VALUES ('hash-a', 10, 0), ('hash-b', 11, 12)`); err != nil {
		t.Fatalf("insert legacy codes: %v", err)
	}
	if _, err := db.SQL().Exec(
		`DELETE FROM schema_migrations WHERE version = '0038_per_user_totp.sql'`); err != nil {
		t.Fatalf("clear migration marker: %v", err)
	}
}

func assertMigratedTOTP(t *testing.T, db *store.DB) {
	t.Helper()
	var (
		userID                           int64
		cipher                           string
		enabled                          int
		enabledAt, lastStep, pending, up int64
	)
	if err := db.SQL().QueryRow(`SELECT user_id, secret_cipher, enabled,
		enabled_at, last_used_step, pending_at, updated_at FROM auth_totp`).
		Scan(&userID, &cipher, &enabled, &enabledAt, &lastStep, &pending, &up); err != nil {
		t.Fatalf("read migrated TOTP: %v", err)
	}
	if userID != 1 || cipher != "legacy-cipher" || enabled != 1 ||
		enabledAt != 111 || lastStep != 222 || pending != 333 || up != 444 {
		t.Fatalf("migrated row = %d %q %d %d %d %d %d",
			userID, cipher, enabled, enabledAt, lastStep, pending, up)
	}
	var n int
	if err := db.SQL().QueryRow(
		`SELECT COUNT(1) FROM auth_totp WHERE user_id = 2`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("second admin inherited a TOTP row")
	}
	rows, err := db.SQL().Query(`SELECT user_id, code_hash, created_at, used_at
		FROM auth_recovery_codes ORDER BY code_hash`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	type codeRow struct {
		userID    int64
		hash      string
		createdAt int64
		usedAt    int64
	}
	var got []codeRow
	for rows.Next() {
		var r codeRow
		if err := rows.Scan(&r.userID, &r.hash, &r.createdAt, &r.usedAt); err != nil {
			t.Fatal(err)
		}
		got = append(got, r)
	}
	if len(got) != 2 || got[0] != (codeRow{1, "hash-a", 10, 0}) ||
		got[1] != (codeRow{1, "hash-b", 11, 12}) {
		t.Fatalf("migrated codes = %+v", got)
	}
}

func downgradeTOTP(t *testing.T, db *store.DB) {
	t.Helper()
	for _, stmt := range []string{
		`DROP TABLE auth_recovery_codes`,
		`DROP TABLE auth_totp`,
		`CREATE TABLE auth_totp (
			id INTEGER PRIMARY KEY CHECK (id = 1),
			secret_cipher TEXT NOT NULL DEFAULT '',
			enabled INTEGER NOT NULL DEFAULT 0,
			enabled_at INTEGER NOT NULL DEFAULT 0,
			last_used_step INTEGER NOT NULL DEFAULT 0,
			pending_at INTEGER NOT NULL DEFAULT 0,
			updated_at INTEGER NOT NULL DEFAULT 0)`,
		`CREATE TABLE auth_recovery_codes (
			code_hash TEXT PRIMARY KEY,
			created_at INTEGER NOT NULL,
			used_at INTEGER NOT NULL DEFAULT 0)`,
	} {
		if _, err := db.SQL().Exec(stmt); err != nil {
			t.Fatalf("downgrade: %v", err)
		}
	}
}

func TestPerUserSecretsAndRecoveryCodesAreIsolated(t *testing.T) {
	h := newTOTPHarness(t)
	viewer := createSecondUser(t, h, "viewer")
	adminSetup, adminCodes, adminRaw := enableSecondFactorFor(t, h, 1)
	viewerSetup, viewerCodes, viewerRaw := enableSecondFactorFor(t, h, viewer.ID)

	if adminSetup.Secret == viewerSetup.Secret {
		t.Fatal("two accounts share the same TOTP secret")
	}
	if adminSetup.Account != "admin" || viewerSetup.Account != "viewer" {
		t.Fatalf("accounts = %q / %q", adminSetup.Account, viewerSetup.Account)
	}

	adminLogin := loginPassword(t, h, "admin", "saopanel2026")
	if !adminLogin.TwoFactorRequired {
		t.Fatal("admin login did not require 2FA")
	}
	if _, err := h.svc.LoginSecondFactor(context.Background(), adminLogin.Challenge,
		codeAt(viewerRaw, h.now), "203.0.113.9", "test"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("viewer TOTP accepted for admin: %v", err)
	}
	if _, err := h.svc.LoginSecondFactor(context.Background(), adminLogin.Challenge,
		codeAt(adminRaw, h.now), "203.0.113.9", "test"); err != nil {
		t.Fatalf("admin TOTP rejected: %v", err)
	}

	viewerLogin := loginPassword(t, h, "viewer", "Vie-Passw0rd!9")
	if !viewerLogin.TwoFactorRequired {
		t.Fatal("viewer login did not require 2FA")
	}
	if _, err := h.svc.LoginSecondFactor(context.Background(), viewerLogin.Challenge,
		adminCodes.RecoveryCodes[0], "203.0.113.9", "test"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("admin recovery code accepted for viewer: %v", err)
	}
	if _, err := h.svc.LoginSecondFactor(context.Background(), viewerLogin.Challenge,
		viewerCodes.RecoveryCodes[0], "203.0.113.9", "test"); err != nil {
		t.Fatalf("viewer recovery code rejected: %v", err)
	}
}

func TestDisableAndDeleteClearSecondFactor(t *testing.T) {
	h := newTOTPHarness(t)
	viewer := createSecondUser(t, h, "viewer")
	enableSecondFactorFor(t, h, 1)
	enableSecondFactorFor(t, h, viewer.ID)
	ctx := context.Background()

	disabled := true
	if _, err := h.svc.UpdateUser(ctx, "admin", viewer.ID, UserPatch{Disabled: &disabled}); err != nil {
		t.Fatalf("disable viewer: %v", err)
	}
	assertNoSecondFactor(t, h, viewer.ID)

	reEnabled := false
	if _, err := h.svc.UpdateUser(ctx, "admin", viewer.ID, UserPatch{Disabled: &reEnabled}); err != nil {
		t.Fatalf("re-enable viewer: %v", err)
	}
	status, err := h.svc.TOTPStatusFor(ctx, viewer.ID)
	if err != nil {
		t.Fatal(err)
	}
	if status.Enabled || status.Pending {
		t.Fatalf("re-enabled account inherited a factor: %+v", status)
	}

	enableSecondFactorFor(t, h, viewer.ID)
	if err := h.svc.DeleteUser(ctx, "admin", 1, viewer.ID); err != nil {
		t.Fatalf("delete viewer: %v", err)
	}
	assertNoSecondFactor(t, h, viewer.ID)

	if err := h.svc.DeleteUser(ctx, "other-admin", 999, 1); !errors.Is(err, ErrLastAdmin) {
		t.Fatalf("last admin delete = %v", err)
	}
	adminStatus, err := h.svc.TOTPStatusFor(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	if !adminStatus.Enabled {
		t.Fatal("last-admin guard removed the admin factor")
	}
}

func assertNoSecondFactor(t *testing.T, h *totpHarness, userID int64) {
	t.Helper()
	var n int
	if err := h.db.SQL().QueryRow(
		`SELECT COUNT(1) FROM auth_totp WHERE user_id = ?`, userID).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("auth_totp rows for user %d = %d", userID, n)
	}
	if err := h.db.SQL().QueryRow(
		`SELECT COUNT(1) FROM auth_recovery_codes WHERE user_id = ?`, userID).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("auth_recovery_codes rows for user %d = %d", userID, n)
	}
}

func TestPerUserAuditCarriesUserIDAndUsername(t *testing.T) {
	rec := &auditRecorder{}
	audit.SetSink(rec)
	t.Cleanup(func() { audit.SetSink(nil) })

	h := newTOTPHarness(t)
	viewer := createSecondUser(t, h, "viewer")
	enableSecondFactorFor(t, h, viewer.ID)

	var found bool
	for _, ev := range rec.Events() {
		if ev.Event != "auth.2fa_enabled" {
			continue
		}
		found = true
		if ev.Extra["user_id"] != viewer.ID {
			t.Fatalf("audit user_id = %#v, want %d", ev.Extra["user_id"], viewer.ID)
		}
		if ev.Extra["username"] != "viewer" {
			t.Fatalf("audit username = %#v", ev.Extra["username"])
		}
	}
	if !found {
		t.Fatal("no auth.2fa_enabled event recorded")
	}
}
