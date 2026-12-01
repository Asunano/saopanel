package auth

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"saopanel/internal/core/audit"
)

func (h *totpHarness) loginSession(t *testing.T, ip, ua string) LoginResult {
	t.Helper()
	res, err := h.svc.Login(context.Background(), LoginInput{
		Username: "admin", Password: "saopanel2026",
		IP: ip, UserAgent: ua,
	})
	if err != nil {
		t.Fatalf("login %s: %v", ua, err)
	}
	if res.Token == "" {
		t.Fatalf("login %s returned no token", ua)
	}
	return res
}

func sessionByUA(t *testing.T, infos []SessionInfo, ua string) SessionInfo {
	t.Helper()
	for _, info := range infos {
		if info.UserAgent == ua {
			return info
		}
	}
	t.Fatalf("session %q not listed: %+v", ua, infos)
	return SessionInfo{}
}

func TestListSessionsNeverExposesTokenMaterial(t *testing.T) {
	h := newTOTPHarness(t)
	a := h.loginSession(t, "203.0.113.1", "device-a")
	b := h.loginSession(t, "203.0.113.2", "device-b")

	infos, err := h.svc.ListSessions(context.Background(), a.Token)
	if err != nil {
		t.Fatalf("ListSessions: %v", err)
	}
	if len(infos) != 2 {
		t.Fatalf("sessions = %d, want 2: %+v", len(infos), infos)
	}
	cur := sessionByUA(t, infos, "device-a")
	other := sessionByUA(t, infos, "device-b")
	if !cur.Current || other.Current {
		t.Fatalf("current flags = %+v / %+v", cur, other)
	}
	if cur.ID == "" || cur.ID == hashToken(a.Token) {
		t.Fatalf("public id is empty or equals token hash: %q", cur.ID)
	}
	if other.ID == hashToken(b.Token) {
		t.Fatalf("public id equals token hash: %q", other.ID)
	}
	raw, err := json.Marshal(infos)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{a.Token, b.Token, hashToken(a.Token), hashToken(b.Token)} {
		if bytes.Contains(raw, []byte(secret)) {
			t.Fatalf("session list leaks token material %q: %s", secret, raw)
		}
	}
}

func TestRevokeSessionTargetCurrentUnknownAndExpired(t *testing.T) {
	f := newRevokeFixture(t)
	if err := f.h.svc.RevokeSession(context.Background(), f.tokenA, f.idB); err != nil {
		t.Fatalf("revoke target: %v", err)
	}
	assertSessionState(t, f.h, f.tokenB, false)
	assertSessionState(t, f.h, f.tokenA, true)
	if err := f.h.svc.RevokeSession(context.Background(), f.tokenA, f.idB); !errors.Is(err, ErrSessionNotFound) {
		t.Fatalf("second revoke = %v, want ErrSessionNotFound", err)
	}
	assertRevokeErrorCases(t, f)
	tokenC := assertExpiredSessionHidden(t, f)
	assertRevokeAudit(t, f.rec, f.tokenA, f.tokenB, tokenC)
}

type revokeFixture struct {
	rec            *auditRecorder
	h              *totpHarness
	tokenA, tokenB string
	idA, idB       string
}

func newRevokeFixture(t *testing.T) revokeFixture {
	t.Helper()
	rec := &auditRecorder{}
	audit.SetSink(rec)
	t.Cleanup(func() { audit.SetSink(nil) })
	h := newTOTPHarness(t)
	a := h.loginSession(t, "203.0.113.1", "device-a")
	b := h.loginSession(t, "203.0.113.2", "device-b")
	infos, err := h.svc.ListSessions(context.Background(), a.Token)
	if err != nil {
		t.Fatal(err)
	}
	return revokeFixture{
		rec: rec, h: h, tokenA: a.Token, tokenB: b.Token,
		idA: sessionByUA(t, infos, "device-a").ID,
		idB: sessionByUA(t, infos, "device-b").ID,
	}
}

func assertSessionState(t *testing.T, h *totpHarness, token string, want bool) {
	t.Helper()
	if _, ok, err := h.svc.Session(context.Background(), token); err != nil || ok != want {
		t.Fatalf("session valid = %v, want %v (err=%v)", ok, want, err)
	}
}

func assertRevokeErrorCases(t *testing.T, f revokeFixture) {
	t.Helper()
	if err := f.h.svc.RevokeSession(context.Background(), f.tokenA, f.idA); !errors.Is(err, ErrCannotRevokeCurrentSession) {
		t.Fatalf("revoke current = %v", err)
	}
	if err := f.h.svc.RevokeSession(context.Background(), f.tokenA, "unknown-session"); !errors.Is(err, ErrSessionNotFound) {
		t.Fatalf("revoke unknown = %v", err)
	}
	if _, err := f.h.svc.ListSessions(context.Background(), ""); !errors.Is(err, ErrSessionNotFound) {
		t.Fatalf("list without token = %v", err)
	}
}

func assertExpiredSessionHidden(t *testing.T, f revokeFixture) string {
	t.Helper()
	// An expired row is not listed and cannot be revoked as if it were live.
	c := f.h.loginSession(t, "203.0.113.3", "device-c")
	infos, err := f.h.svc.ListSessions(context.Background(), f.tokenA)
	if err != nil {
		t.Fatal(err)
	}
	idC := sessionByUA(t, infos, "device-c").ID
	if _, err := f.h.db.SQL().Exec(
		`UPDATE sessions SET expires_at = ? WHERE public_id = ?`, f.h.now.Unix()-1, idC); err != nil {
		t.Fatal(err)
	}
	infos, err = f.h.svc.ListSessions(context.Background(), f.tokenA)
	if err != nil {
		t.Fatal(err)
	}
	if len(infos) != 1 {
		t.Fatalf("expired session still listed: %+v", infos)
	}
	if err := f.h.svc.RevokeSession(context.Background(), f.tokenA, idC); !errors.Is(err, ErrSessionNotFound) {
		t.Fatalf("revoke expired = %v", err)
	}
	return c.Token
}

func assertRevokeAudit(t *testing.T, rec *auditRecorder, tokenA, tokenB, tokenC string) {
	t.Helper()
	text := rec.String()
	if !strings.Contains(text, "auth.session_revoked") {
		t.Fatalf("missing revoke audit event: %s", text)
	}
	for _, secret := range []string{tokenA, tokenB, tokenC, hashToken(tokenB)} {
		if strings.Contains(text, secret) {
			t.Fatalf("audit leaks session token material: %s", text)
		}
	}
}
