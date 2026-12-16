package auth

import (
	"context"
	"errors"
	"strings"
	"testing"
	"unicode"
)

func TestGenerateTemporaryPasswordMeetsPolicy(t *testing.T) {
	for _, username := range []string{"admin", "root", "saopanel", "tmp", "abc"} {
		password, err := GenerateTemporaryPassword(username)
		if err != nil {
			t.Fatalf("generate for %s: %v", username, err)
		}
		if len(password) != 22 {
			t.Fatalf("length = %d, want 22", len(password))
		}
		if err := ValidatePassword(password, username); err != nil {
			t.Fatalf("temporary password fails policy for %s: %v", username, err)
		}
		var lower, upper, digit, symbol bool
		for _, r := range password {
			switch {
			case unicode.IsLower(r):
				lower = true
			case unicode.IsUpper(r):
				upper = true
			case unicode.IsDigit(r):
				digit = true
			default:
				symbol = true
			}
		}
		if !lower || !upper || !digit || !symbol {
			t.Fatalf("classes missing: %q", password)
		}
	}
}

func TestRootPasswordResetForcesRotationAndRevokesSessions(t *testing.T) {
	svc, ctx := setupAdmin(t)
	session := loginCredentialForTest(t, svc, "admin", "saopanel2026", "admin-device")
	if _, err := svc.db.Exec(`INSERT INTO auth_totp (user_id) VALUES (1)`); err != nil {
		t.Fatalf("seed TOTP row: %v", err)
	}
	password, err := svc.ResetPasswordAsRoot(ctx, "admin")
	if err != nil {
		t.Fatalf("root reset: %v", err)
	}
	if strings.Contains(strings.ToLower(password), "admin") {
		t.Fatalf("temporary password contains the username: %q", password)
	}
	if _, ok, _ := svc.Session(ctx, session.Token); ok {
		t.Fatal("root reset must revoke sessions")
	}
	var totpRows int
	if err := svc.db.QueryRow(`SELECT COUNT(1) FROM auth_totp WHERE user_id = 1`).Scan(&totpRows); err != nil {
		t.Fatal(err)
	}
	if totpRows != 0 {
		t.Fatal("root reset must clear the second factor or the owner stays locked out")
	}
	if _, err := svc.Login(ctx, LoginInput{Username: "admin", Password: "saopanel2026"}); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("old password login = %v", err)
	}
	res := loginCredentialForTest(t, svc, "admin", password, "admin-recovered")
	if !res.User.MustChangePassword {
		t.Fatal("root reset must force a password change")
	}
	if _, err := svc.ChangeOwnPassword(ctx, 1, res.Token, password, "Chosen#123456"); err != nil {
		t.Fatalf("forced change: %v", err)
	}
	if res := loginCredentialForTest(t, svc, "admin", "Chosen#123456", "admin-final"); res.User.MustChangePassword {
		t.Fatal("forced flag was not cleared")
	}
	if _, err := svc.ResetPasswordAsRoot(context.Background(), "ghost"); !errors.Is(err, ErrUserNotFound) {
		t.Fatalf("unknown user = %v", err)
	}
}
