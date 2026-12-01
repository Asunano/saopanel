package auth

import (
	"context"
	"errors"
	"strings"
	"testing"

	"saopanel/internal/core/audit"
)

func TestRegenerateRecoveryCodesRequiresEnabledTOTP(t *testing.T) {
	h := newTOTPHarness(t)
	_, err := h.svc.RegenerateRecoveryCodes(context.Background(), "saopanel2026", "123456")
	if !errors.Is(err, ErrTOTPNotEnabled) {
		t.Fatalf("disabled 2FA = %v, want ErrTOTPNotEnabled", err)
	}
}

func TestRegenerateRecoveryCodesRejectsBadPasswordOrCode(t *testing.T) {
	h := newTOTPHarness(t)
	_, enabled, secret := h.enable(t)
	ctx := context.Background()

	before, err := h.svc.TOTPStatus(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.svc.RegenerateRecoveryCodes(ctx, "wrong-password", codeAt(secret, h.now)); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("bad password = %v", err)
	}
	if _, err := h.svc.RegenerateRecoveryCodes(ctx, "saopanel2026", "000000"); !errors.Is(err, ErrInvalidSecondFactor) {
		t.Fatalf("bad code = %v", err)
	}
	after, err := h.svc.TOTPStatus(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if after.RecoveryCodesRemaining != before.RecoveryCodesRemaining ||
		after.RecoveryCodesRemaining != len(enabled.RecoveryCodes) {
		t.Fatalf("failed attempts changed codes: before=%d after=%d", before.RecoveryCodesRemaining, after.RecoveryCodesRemaining)
	}
}

func TestRegenerateRecoveryCodesRotatesEverythingOnce(t *testing.T) {
	rec := &auditRecorder{}
	audit.SetSink(rec)
	t.Cleanup(func() { audit.SetSink(nil) })

	h := newTOTPHarness(t)
	setup, enabled, secret := h.enable(t)
	ctx := context.Background()
	before, err := h.svc.TOTPStatus(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cipherBefore := readTOTPCipher(t, h)

	res, err := h.svc.RegenerateRecoveryCodes(ctx, "saopanel2026", codeAt(secret, h.now))
	if err != nil {
		t.Fatalf("RegenerateRecoveryCodes: %v", err)
	}
	if len(res.RecoveryCodes) != recoveryCodeCount || res.Remaining != recoveryCodeCount {
		t.Fatalf("new codes = %d remaining=%d", len(res.RecoveryCodes), res.Remaining)
	}
	assertTOTPIdentityUnchanged(t, h, before, cipherBefore)
	assertCodesRejected(t, h, enabled.RecoveryCodes)
	assertNewCodeSingleUse(t, h, res.RecoveryCodes[0])
	allCodes := append(append([]string{}, enabled.RecoveryCodes...), res.RecoveryCodes...)
	assertRegenerationAudit(t, rec, allCodes)
	assertNoPlaintextInDB(t, h, setup.Secret, allCodes)
}

func readTOTPCipher(t *testing.T, h *totpHarness) string {
	t.Helper()
	var cipher string
	if err := h.db.SQL().QueryRow(
		`SELECT secret_cipher FROM auth_totp ORDER BY user_id LIMIT 1`).Scan(&cipher); err != nil {
		t.Fatal(err)
	}
	return cipher
}

func assertTOTPIdentityUnchanged(t *testing.T, h *totpHarness, before TOTPStatus, cipherBefore string) {
	t.Helper()
	if after := readTOTPCipher(t, h); after != cipherBefore {
		t.Fatal("regeneration changed the TOTP secret")
	}
	after, err := h.svc.TOTPStatus(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !after.Enabled || after.EnabledAt != before.EnabledAt || after.RecoveryCodesRemaining != recoveryCodeCount {
		t.Fatalf("TOTP state changed: before=%+v after=%+v", before, after)
	}
}

func assertCodesRejected(t *testing.T, h *totpHarness, codes []string) {
	t.Helper()
	for _, code := range codes {
		if _, err := h.loginCode(t, code); !errors.Is(err, ErrInvalidCredentials) {
			t.Fatalf("old code still accepted: %v", err)
		}
	}
}

func assertNewCodeSingleUse(t *testing.T, h *totpHarness, code string) {
	t.Helper()
	if _, err := h.loginCode(t, code); err != nil {
		t.Fatalf("new code failed: %v", err)
	}
	if _, err := h.loginCode(t, code); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("new code reused: %v", err)
	}
	status, err := h.svc.TOTPStatus(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if status.RecoveryCodesRemaining != recoveryCodeCount-1 {
		t.Fatalf("remaining = %d, want %d", status.RecoveryCodesRemaining, recoveryCodeCount-1)
	}
}

func assertRegenerationAudit(t *testing.T, rec *auditRecorder, codes []string) {
	t.Helper()
	text := rec.String()
	if !strings.Contains(text, "auth.recovery_codes_regenerated") {
		t.Fatalf("missing regeneration audit event: %s", text)
	}
	for _, code := range codes {
		if strings.Contains(text, code) {
			t.Fatalf("audit leaks a recovery code: %s", text)
		}
	}
}

func TestRegenerateRecoveryCodesAcceptsOneRecoveryCode(t *testing.T) {
	h := newTOTPHarness(t)
	_, enabled, _ := h.enable(t)
	ctx := context.Background()

	res, err := h.svc.RegenerateRecoveryCodes(ctx, "saopanel2026", enabled.RecoveryCodes[0])
	if err != nil {
		t.Fatalf("regenerate with recovery code: %v", err)
	}
	if len(res.RecoveryCodes) != recoveryCodeCount {
		t.Fatalf("new codes = %d", len(res.RecoveryCodes))
	}
	for _, old := range enabled.RecoveryCodes {
		if _, err := h.loginCode(t, old); !errors.Is(err, ErrInvalidCredentials) {
			t.Fatalf("old code still accepted: %v", err)
		}
	}
	if _, err := h.loginCode(t, res.RecoveryCodes[0]); err != nil {
		t.Fatalf("new code failed: %v", err)
	}
}
