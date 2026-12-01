package auth

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"saopanel/internal/core/store"
)

func newService(t *testing.T) *Service {
	t.Helper()
	db, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "auth.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	return New(db.SQL())
}

func TestSetupCreatesExactlyOneAdmin(t *testing.T) {
	svc := newService(t)
	ctx := context.Background()

	has, err := svc.HasUsers(ctx)
	if err != nil || has {
		t.Fatalf("fresh db: hasUsers=%v err=%v", has, err)
	}

	u, err := svc.Setup(ctx, "admin", "saopanel2026")
	if err != nil {
		t.Fatalf("setup: %v", err)
	}
	if u.Username != "admin" || u.Role != "admin" {
		t.Fatalf("user = %+v", u)
	}
	if _, err := svc.Setup(ctx, "other", "saopanel2026"); err != ErrUserExists {
		t.Fatalf("second setup err = %v, want ErrUserExists", err)
	}
	if _, err := svc.Setup(ctx, "admin", "short"); err != ErrWeakPassword {
		t.Fatalf("weak password err = %v", err)
	}
}

func TestPasswordHashIsSaltedArgon2id(t *testing.T) {
	h1, err := HashPassword("saopanel2026")
	if err != nil {
		t.Fatal(err)
	}
	h2, err := HashPassword("saopanel2026")
	if err != nil {
		t.Fatal(err)
	}
	if h1 == h2 {
		t.Fatal("two hashes of the same password must differ (salt)")
	}
	if !strings.HasPrefix(h1, "$argon2id$") {
		t.Fatalf("hash = %q, want argon2id", h1)
	}
	if ok, err := verifyPassword("saopanel2026", h1); err != nil || !ok {
		t.Fatalf("verify correct = %v, %v", ok, err)
	}
	if ok, _ := verifyPassword("wrong-password", h1); ok {
		t.Fatal("wrong password verified")
	}
}

func TestLoginSessionLogout(t *testing.T) {
	svc := newService(t)
	ctx := context.Background()
	if _, err := svc.Setup(ctx, "admin", "saopanel2026"); err != nil {
		t.Fatal(err)
	}

	if _, err := svc.Login(ctx, LoginInput{Username: "admin", Password: "nope", IP: "127.0.0.1", UserAgent: "test"}); err != ErrInvalidCredentials {
		t.Fatalf("wrong password err = %v", err)
	}
	if _, err := svc.Login(ctx, LoginInput{Username: "ghost", Password: "saopanel2026", IP: "127.0.0.1", UserAgent: "test"}); err != ErrInvalidCredentials {
		t.Fatalf("unknown user err = %v", err)
	}

	res, err := svc.Login(ctx, LoginInput{Username: "admin", Password: "saopanel2026", IP: "127.0.0.1", UserAgent: "test"})
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	if res.Token == "" || !res.Expires.After(time.Now()) {
		t.Fatalf("token/expiry = %q %v", res.Token, res.Expires)
	}

	got, ok, err := svc.Session(ctx, res.Token)
	if err != nil || !ok || got.ID != res.User.ID {
		t.Fatalf("session = %+v ok=%v err=%v", got, ok, err)
	}
	if _, ok, _ := svc.Session(ctx, res.Token+"x"); ok {
		t.Fatal("tampered token must not resolve")
	}

	if err := svc.Logout(ctx, res.Token); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := svc.Session(ctx, res.Token); ok {
		t.Fatal("session must be dead after logout")
	}
}

func TestSessionExpiresAndRolls(t *testing.T) {
	svc := newService(t)
	ctx := context.Background()
	now := time.Unix(1_700_000_000, 0)
	svc.now = func() time.Time { return now }

	if _, err := svc.Setup(ctx, "admin", "saopanel2026"); err != nil {
		t.Fatal(err)
	}
	res, err := svc.Login(ctx, LoginInput{Username: "admin", Password: "saopanel2026", IP: "127.0.0.1", UserAgent: "test"})
	if err != nil {
		t.Fatal(err)
	}
	token := res.Token

	// Two days later the session still works and its expiry moved forward.
	now = now.Add(48 * time.Hour)
	if _, ok, _ := svc.Session(ctx, token); !ok {
		t.Fatal("session must survive inside its TTL")
	}
	var expiresAt int64
	if err := svc.db.QueryRowContext(ctx, `SELECT expires_at FROM sessions`).Scan(&expiresAt); err != nil {
		t.Fatal(err)
	}
	if expiresAt <= now.Add(6*24*time.Hour).Unix() {
		t.Fatalf("expiry %d did not roll forward from %d", expiresAt, now.Unix())
	}

	// Past the TTL the session is gone and the row is deleted.
	now = now.Add(SessionTTL + time.Hour)
	if _, ok, _ := svc.Session(ctx, token); ok {
		t.Fatal("expired session must not resolve")
	}
	var n int
	if err := svc.db.QueryRowContext(ctx, `SELECT COUNT(1) FROM sessions`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("expired session row left behind: %d", n)
	}
}

func TestLimiterLocksAfterFiveFailures(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	l := NewLimiter()
	l.now = func() time.Time { return now }

	for i := 0; i < 5; i++ {
		if !l.Allow("1.2.3.4") {
			t.Fatalf("attempt %d rejected too early", i)
		}
		l.Fail("1.2.3.4")
	}
	if l.Allow("1.2.3.4") {
		t.Fatal("IP must be locked after five failures")
	}
	if !l.Allow("5.6.7.8") {
		t.Fatal("lockout must be per IP")
	}

	now = now.Add(6 * time.Minute)
	if !l.Allow("1.2.3.4") {
		t.Fatal("lockout must expire after the default five minutes")
	}
}

func TestLimiterLockoutIsConfigurable(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	l := NewLimiter(WithLockout(2 * time.Minute))
	l.now = func() time.Time { return now }

	for i := 0; i < 5; i++ {
		l.Allow("1.2.3.4")
		l.Fail("1.2.3.4")
	}
	now = now.Add(90 * time.Second)
	if l.Allow("1.2.3.4") {
		t.Fatal("custom lockout expired too early")
	}
	now = now.Add(31 * time.Second)
	if !l.Allow("1.2.3.4") {
		t.Fatal("custom lockout did not expire")
	}
}
