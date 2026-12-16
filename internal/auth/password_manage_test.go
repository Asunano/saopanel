package auth

import (
	"context"
	"errors"
	"strings"
	"testing"

	"saopanel/internal/core/audit"
)

func loginCredentialForTest(t *testing.T, svc *Service, username, password, ua string) LoginResult {
	t.Helper()
	res, err := svc.Login(context.Background(), LoginInput{
		Username: username, Password: password, IP: "192.0.2.10", UserAgent: ua,
	})
	if err != nil {
		t.Fatalf("login %s (%s): %v", username, ua, err)
	}
	return res
}

func TestChangeOwnPasswordRequiresCurrentAndRevokesOthers(t *testing.T) {
	rec := &auditRecorder{}
	audit.SetSink(rec)
	t.Cleanup(func() { audit.SetSink(nil) })
	svc, ctx := setupAdmin(t)
	first := loginCredentialForTest(t, svc, "admin", "saopanel2026", "device-a")
	second := loginCredentialForTest(t, svc, "admin", "saopanel2026", "device-b")

	if _, err := svc.ChangeOwnPassword(ctx, 1, first.Token, "wrong", "NewPass#12345"); !errors.Is(err, ErrInvalidCurrentPassword) {
		t.Fatalf("wrong current = %v", err)
	}
	if _, err := svc.ChangeOwnPassword(ctx, 1, first.Token, "saopanel2026", "saopanel2026"); !errors.Is(err, ErrPasswordUnchanged) {
		t.Fatalf("same password = %v", err)
	}
	if _, err := svc.ChangeOwnPassword(ctx, 1, first.Token, "saopanel2026", "short"); !errors.Is(err, ErrPasswordPolicy) {
		t.Fatalf("weak password = %v", err)
	}
	revoked, err := svc.ChangeOwnPassword(ctx, 1, first.Token, "saopanel2026", "NewPass#12345")
	if err != nil {
		t.Fatalf("change: %v", err)
	}
	if revoked != 1 {
		t.Fatalf("revoked = %d, want 1 (the other device)", revoked)
	}
	assertSessionState(t, &totpHarness{svc: svc}, first.Token, true)
	assertSessionState(t, &totpHarness{svc: svc}, second.Token, false)

	if _, err := svc.Login(ctx, LoginInput{Username: "admin", Password: "saopanel2026"}); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("old password login = %v", err)
	}
	if res := loginCredentialForTest(t, svc, "admin", "NewPass#12345", "device-c"); res.User.MustChangePassword {
		t.Fatal("self change must clear must_change_password")
	}
	text := rec.String()
	for _, secret := range []string{"saopanel2026", "NewPass#12345", first.Token, second.Token} {
		if strings.Contains(text, secret) {
			t.Fatalf("audit leaks secret %q: %s", secret, text)
		}
	}
	if !strings.Contains(text, "auth.password_changed") ||
		!strings.Contains(text, "auth.password_change_failed") {
		t.Fatalf("missing password audit events: %s", text)
	}
}

func TestAdminResetRequiresActingPasswordAndRevokesTarget(t *testing.T) {
	svc, ctx := setupAdmin(t)
	target, err := svc.CreateUser(ctx, "admin", UserCreate{
		Username: "alice", Password: "Operator#12345", Role: RoleOperator,
	})
	if err != nil {
		t.Fatal(err)
	}
	targetSession := loginCredentialForTest(t, svc, "alice", "Operator#12345", "target-a")
	otherSession := loginCredentialForTest(t, svc, "alice", "Operator#12345", "target-b")

	if _, err := svc.AdminResetPassword(ctx, 1, target.ID, "wrong", "Reset#123456", true); !errors.Is(err, ErrInvalidCurrentPassword) {
		t.Fatalf("wrong acting password = %v", err)
	}
	if _, ok, _ := svc.Session(ctx, targetSession.Token); !ok {
		t.Fatal("failed re-auth must not revoke the target")
	}
	if _, err := svc.AdminResetPassword(ctx, target.ID, 1, "Operator#12345", "Reset#123456", true); !errors.Is(err, ErrAdminRequired) {
		t.Fatalf("operator acting as admin = %v", err)
	}
	revoked, err := svc.AdminResetPassword(ctx, 1, target.ID, "saopanel2026", "Reset#123456", true)
	if err != nil {
		t.Fatalf("admin reset: %v", err)
	}
	if revoked != 2 {
		t.Fatalf("revoked = %d, want 2", revoked)
	}
	for _, token := range []string{targetSession.Token, otherSession.Token} {
		if _, ok, _ := svc.Session(ctx, token); ok {
			t.Fatal("target session survived a reset")
		}
	}
	res := loginCredentialForTest(t, svc, "alice", "Reset#123456", "target-c")
	if !res.User.MustChangePassword {
		t.Fatal("force_change default must set the flag")
	}
	if _, err := svc.AdminResetPassword(ctx, 1, target.ID, "saopanel2026", "Reset#654321", false); err != nil {
		t.Fatal(err)
	}
	res = loginCredentialForTest(t, svc, "alice", "Reset#654321", "target-d")
	if res.User.MustChangePassword {
		t.Fatal("force_change=false must clear the flag")
	}
	if _, err := svc.AdminResetPassword(ctx, 1, 9999, "saopanel2026", "Reset#123456", true); !errors.Is(err, ErrUserNotFound) {
		t.Fatalf("missing target = %v", err)
	}
}

func TestAdminResetPolicyIsCheckedBeforeWrite(t *testing.T) {
	svc, ctx := setupAdmin(t)
	target, err := svc.CreateUser(ctx, "admin", UserCreate{
		Username: "bob", Password: "Operator#12345", Role: RoleViewer,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.AdminResetPassword(ctx, 1, target.ID, "saopanel2026", "short", true); !errors.Is(err, ErrPasswordPolicy) {
		t.Fatalf("weak target password = %v", err)
	}
	if res := loginCredentialForTest(t, svc, "bob", "Operator#12345", "bob-device"); res.Token == "" {
		t.Fatal("old target password must survive a rejected reset")
	}
}
