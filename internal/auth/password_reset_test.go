package auth

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"saopanel/internal/core/audit"
)

func setupResetTarget(t *testing.T) (*Service, context.Context, *time.Time, UserInfo) {
	t.Helper()
	svc, ctx := setupAdmin(t)
	now := time.Unix(1_700_000_000, 0)
	svc.now = func() time.Time { return now }
	target, err := svc.CreateUser(ctx, "admin", UserCreate{
		Username: "bob", Password: "Operator#12345", Role: RoleViewer,
	})
	if err != nil {
		t.Fatalf("create target: %v", err)
	}
	return svc, ctx, &now, target
}

func TestPasswordResetTokenLifecycle(t *testing.T) {
	rec := &auditRecorder{}
	audit.SetSink(rec)
	t.Cleanup(func() { audit.SetSink(nil) })
	svc, ctx, now, target := setupResetTarget(t)
	session := loginCredentialForTest(t, svc, "bob", "Operator#12345", "bob-device")

	if _, err := svc.IssuePasswordResetToken(ctx, 1, target.ID, "wrong"); !errors.Is(err, ErrInvalidCurrentPassword) {
		t.Fatalf("wrong acting password = %v", err)
	}
	grant, err := svc.IssuePasswordResetToken(ctx, 1, target.ID, "saopanel2026")
	if err != nil {
		t.Fatalf("issue: %v", err)
	}
	assertGrantShape(t, grant, target.Username)
	assertTokenStoredHashed(t, svc, grant.Token)
	if _, err := svc.ResetPasswordWithToken(ctx, "alice", grant.Token, "Reset#123456"); !errors.Is(err, ErrResetTokenInvalid) {
		t.Fatalf("wrong username = %v", err)
	}
	if _, err := svc.ResetPasswordWithToken(ctx, "bob", grant.Token, "short"); !errors.Is(err, ErrPasswordPolicy) {
		t.Fatalf("weak password = %v", err)
	}
	if _, ok, _ := svc.Session(ctx, session.Token); !ok {
		t.Fatal("failed attempts must not spend the token or revoke sessions")
	}
	revoked, err := svc.ResetPasswordWithToken(ctx, "bob", grant.Token, "Reset#123456")
	if err != nil {
		t.Fatalf("reset: %v", err)
	}
	if revoked != 1 {
		t.Fatalf("revoked = %d, want 1", revoked)
	}
	if _, ok, _ := svc.Session(ctx, session.Token); ok {
		t.Fatal("token reset must revoke target sessions")
	}
	if _, err := svc.Login(ctx, LoginInput{Username: "bob", Password: "Operator#12345"}); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("old password login = %v", err)
	}
	res := loginCredentialForTest(t, svc, "bob", "Reset#123456", "bob-new")
	if res.User.MustChangePassword {
		t.Fatal("a self-chosen token password must not force another rotation")
	}
	if _, err := svc.ResetPasswordWithToken(ctx, "bob", grant.Token, "Another#12345"); !errors.Is(err, ErrResetTokenInvalid) {
		t.Fatalf("token reuse = %v", err)
	}
	assertResetAuditClean(t, rec, grant.Token, "Operator#12345", "Reset#123456")
	_ = now
}

func assertGrantShape(t *testing.T, grant PasswordResetGrant, username string) {
	t.Helper()
	if !strings.HasPrefix(grant.Token, "spr_") || len(grant.Token) != len("spr_")+43 {
		t.Fatalf("token = %q, want spr_ + 43 chars", grant.Token)
	}
	if grant.Username != username || grant.ExpiresIn != int64(PasswordResetTTL/time.Second) {
		t.Fatalf("grant = %+v", grant)
	}
	if grant.ExpiresAt != 1_700_000_000+int64(PasswordResetTTL/time.Second) {
		t.Fatalf("expires_at = %d, want issue time + 15m", grant.ExpiresAt)
	}
}

func assertTokenStoredHashed(t *testing.T, svc *Service, token string) {
	t.Helper()
	var stored, hash string
	rows, err := svc.db.Query(`SELECT token_hash FROM password_resets WHERE used_at = 0`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var candidate string
		if err := rows.Scan(&candidate); err != nil {
			t.Fatal(err)
		}
		if candidate == token {
			t.Fatal("plaintext token was stored")
		}
		if candidate == hashToken(token) {
			stored = candidate
		}
	}
	hash = hashToken(token)
	if stored != hash {
		t.Fatalf("stored hash = %q, want %q", stored, hash)
	}
}

func assertResetAuditClean(t *testing.T, rec *auditRecorder, token, oldPass, newPass string) {
	t.Helper()
	text := rec.String()
	for _, secret := range []string{token, oldPass, newPass, hashToken(token)} {
		if strings.Contains(text, secret) {
			t.Fatalf("audit leaks secret %q: %s", secret, text)
		}
	}
	for _, event := range []string{"auth.password_reset_token_created", "auth.password_reset_completed"} {
		if !strings.Contains(text, event) {
			t.Fatalf("missing audit event %s: %s", event, text)
		}
	}
}

func TestPasswordResetTokenExpiryAndReissue(t *testing.T) {
	svc, ctx, now, target := setupResetTarget(t)
	first, err := svc.IssuePasswordResetToken(ctx, 1, target.ID, "saopanel2026")
	if err != nil {
		t.Fatal(err)
	}
	second, err := svc.IssuePasswordResetToken(ctx, 1, target.ID, "saopanel2026")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.ResetPasswordWithToken(ctx, "bob", first.Token, "Reset#123456"); !errors.Is(err, ErrResetTokenInvalid) {
		t.Fatalf("reissued token still valid = %v", err)
	}
	*now = now.Add(PasswordResetTTL + time.Second)
	if _, err := svc.ResetPasswordWithToken(ctx, "bob", second.Token, "Reset#123456"); !errors.Is(err, ErrResetTokenInvalid) {
		t.Fatalf("expired token = %v", err)
	}
	*now = now.Add(-time.Minute)
	third, err := svc.IssuePasswordResetToken(ctx, 1, target.ID, "saopanel2026")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.ResetPasswordWithToken(ctx, "nobody", third.Token, "Reset#123456"); !errors.Is(err, ErrResetTokenInvalid) {
		t.Fatalf("unknown user = %v", err)
	}
	if _, err := svc.ResetPasswordWithToken(ctx, "bob", third.Token, "Reset#123456"); err != nil {
		t.Fatalf("fresh token after expiry: %v", err)
	}
}

func TestTokenResetClearsForcedRotation(t *testing.T) {
	svc, ctx, _, target := setupResetTarget(t)
	if _, err := svc.AdminResetPassword(ctx, 1, target.ID, "saopanel2026", "Forced#12345", true); err != nil {
		t.Fatal(err)
	}
	if res := loginCredentialForTest(t, svc, "bob", "Forced#12345", "bob-forced"); !res.User.MustChangePassword {
		t.Fatal("admin reset did not force rotation")
	}
	grant, err := svc.IssuePasswordResetToken(ctx, 1, target.ID, "saopanel2026")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.ResetPasswordWithToken(ctx, "bob", grant.Token, "Chosen#123456"); err != nil {
		t.Fatal(err)
	}
	if res := loginCredentialForTest(t, svc, "bob", "Chosen#123456", "bob-chosen"); res.User.MustChangePassword {
		t.Fatal("token reset must clear the forced rotation")
	}
}
