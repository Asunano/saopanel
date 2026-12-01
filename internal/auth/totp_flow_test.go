package auth

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"saopanel/internal/core/store"
)

type totpHarness struct {
	svc    *Service
	db     *store.DB
	dir    string
	dbPath string
	now    time.Time
}

func newTOTPHarness(t *testing.T) *totpHarness {
	t.Helper()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "saopanel.db")
	db, err := store.Open(context.Background(), dbPath)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	svc, err := NewWithKey(db.SQL(), filepath.Join(dir, "secrets", "auth.key"))
	if err != nil {
		t.Fatalf("NewWithKey: %v", err)
	}
	h := &totpHarness{svc: svc, db: db, dir: dir, dbPath: dbPath}
	h.now = time.Unix(1_700_000_000, 0)
	svc.now = func() time.Time { return h.now }
	if _, err := svc.Setup(context.Background(), "admin", "saopanel2026"); err != nil {
		t.Fatalf("setup: %v", err)
	}
	t.Cleanup(func() {
		db.Close()
		ResetTOTPKeyCache()
	})
	return h
}

func (h *totpHarness) enable(t *testing.T) (TOTPSetup, TOTPEnableResult, []byte) {
	t.Helper()
	ctx := context.Background()
	setup, err := h.svc.BeginTOTPSetup(ctx)
	if err != nil {
		t.Fatalf("BeginTOTPSetup: %v", err)
	}
	raw, err := decodeTOTPSecret(setup.Secret)
	if err != nil {
		t.Fatalf("decode secret: %v", err)
	}
	// Enable with the previous time step: the ±1 window must accept it, and
	// last_used_step then records that step rather than the wall-clock one.
	code := codeAt(raw, h.now.Add(-time.Duration(TOTPPeriod/time.Second)*time.Second))
	res, err := h.svc.EnableTOTP(ctx, code, "")
	if err != nil {
		t.Fatalf("EnableTOTP: %v", err)
	}
	return setup, res, raw
}

func codeAt(secret []byte, at time.Time) string {
	return hotp(secret, uint64(at.Unix()/int64(TOTPPeriod/time.Second)))
}

func wrongCodeFor(secret []byte, at time.Time) string {
	valid := map[string]bool{}
	for delta := -TOTPSkew; delta <= TOTPSkew; delta++ {
		offset := time.Duration(delta) * TOTPPeriod
		valid[codeAt(secret, at.Add(offset))] = true
	}
	for _, candidate := range []string{"000000", "111111", "222222", "999999"} {
		if !valid[candidate] {
			return candidate
		}
	}
	return "123123"
}

func evString(v any) string {
	return strings.TrimSpace(strings.ReplaceAll(fmt.Sprint(v), "\n", " "))
}

func (h *totpHarness) challenge(t *testing.T) string {
	t.Helper()
	res, err := h.svc.Login(context.Background(), LoginInput{
		Username: "admin", Password: "saopanel2026",
		IP: "203.0.113.9", UserAgent: "test",
	})
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	if !res.TwoFactorRequired || res.Token != "" || res.Challenge == "" {
		t.Fatalf("challenge result = %+v", res)
	}
	return res.Challenge
}

func (h *totpHarness) loginCode(t *testing.T, code string) (LoginResult, error) {
	t.Helper()
	challenge := h.challenge(t)
	return h.svc.LoginSecondFactor(context.Background(), challenge, code, "203.0.113.9", "test")
}

func TestTOTPWindowAndReplay(t *testing.T) {
	h := newTOTPHarness(t)
	_, _, secret := h.enable(t)
	ctx := context.Background()

	// Enable consumed T-1; T is accepted, T+2 is outside the window.
	if _, err := h.loginCode(t, codeAt(secret, h.now)); err != nil {
		t.Fatalf("current step: %v", err)
	}
	if _, err := h.loginCode(t, codeAt(secret, h.now.Add(2*time.Duration(TOTPPeriod/time.Second)*time.Second))); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("two steps ahead err = %v, want invalid", err)
	}

	h.now = h.now.Add(time.Duration(TOTPPeriod/time.Second) * time.Second)
	if _, err := h.loginCode(t, codeAt(secret, h.now)); err != nil {
		t.Fatalf("next step: %v", err)
	}
	// Same time step: the anti-replay UPDATE must refuse the second claim.
	if _, err := h.loginCode(t, codeAt(secret, h.now)); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("replayed step err = %v, want invalid", err)
	}
	if _, err := h.loginCode(t, codeAt(secret, h.now.Add(-2*time.Duration(TOTPPeriod/time.Second)*time.Second))); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("two steps behind err = %v, want invalid", err)
	}
	var sessions int
	if err := h.db.SQL().QueryRowContext(ctx, `SELECT COUNT(1) FROM sessions`).Scan(&sessions); err != nil {
		t.Fatal(err)
	}
	if sessions != 2 {
		t.Fatalf("sessions = %d, want 2 successful logins", sessions)
	}
}

func TestNoSecondFactorCreatesNoSession(t *testing.T) {
	h := newTOTPHarness(t)
	h.enable(t)
	ctx := context.Background()
	res, err := h.svc.Login(ctx, LoginInput{
		Username: "admin", Password: "saopanel2026", IP: "203.0.113.9",
	})
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	if !res.TwoFactorRequired || res.Token != "" || res.User.ID != 0 {
		t.Fatalf("result = %+v", res)
	}
	var sessions int
	if err := h.db.SQL().QueryRowContext(ctx, `SELECT COUNT(1) FROM sessions`).Scan(&sessions); err != nil {
		t.Fatal(err)
	}
	if sessions != 0 {
		t.Fatalf("sessions = %d, want none before the second factor", sessions)
	}
}

func TestTOTPConcurrentSameCodeOnlyOneSucceeds(t *testing.T) {
	h := newTOTPHarness(t)
	_, _, secret := h.enable(t)
	h.now = h.now.Add(time.Duration(TOTPPeriod/time.Second) * time.Second)
	code := codeAt(secret, h.now)
	challenges := []string{h.challenge(t), h.challenge(t)}
	results := make(chan error, len(challenges))
	var wg sync.WaitGroup
	for _, challenge := range challenges {
		wg.Add(1)
		go func(ch string) {
			defer wg.Done()
			_, err := h.svc.LoginSecondFactor(context.Background(), ch, code, "203.0.113.9", "test")
			results <- err
		}(challenge)
	}
	wg.Wait()
	close(results)
	success := 0
	for err := range results {
		if err == nil {
			success++
		}
	}
	if success != 1 {
		t.Fatalf("successful concurrent logins = %d, want exactly 1", success)
	}
}

func TestRecoveryCodeSingleUseAndConcurrent(t *testing.T) {
	h := newTOTPHarness(t)
	_, enabled, _ := h.enable(t)
	if len(enabled.RecoveryCodes) != recoveryCodeCount {
		t.Fatalf("recovery codes = %d", len(enabled.RecoveryCodes))
	}
	h.now = h.now.Add(time.Duration(TOTPPeriod/time.Second) * time.Second)
	first := enabled.RecoveryCodes[0]
	if _, err := h.loginCode(t, first); err != nil {
		t.Fatalf("recovery login: %v", err)
	}
	if _, err := h.loginCode(t, strings.ToLower(strings.ReplaceAll(first, "-", ""))); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("second use err = %v, want invalid", err)
	}

	second := enabled.RecoveryCodes[1]
	challenges := []string{h.challenge(t), h.challenge(t)}
	results := make(chan error, len(challenges))
	var wg sync.WaitGroup
	for _, challenge := range challenges {
		wg.Add(1)
		go func(ch string) {
			defer wg.Done()
			_, err := h.svc.LoginSecondFactor(context.Background(), ch, second, "203.0.113.9", "test")
			results <- err
		}(challenge)
	}
	wg.Wait()
	close(results)
	success := 0
	for err := range results {
		if err == nil {
			success++
		}
	}
	if success != 1 {
		t.Fatalf("successful concurrent recovery logins = %d, want exactly 1", success)
	}
	remaining, err := h.svc.remainingRecoveryCodes(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if remaining != recoveryCodeCount-2 {
		t.Fatalf("remaining = %d, want %d", remaining, recoveryCodeCount-2)
	}
}

func TestDisableRequiresPasswordAndSecondFactor(t *testing.T) {
	h := newTOTPHarness(t)
	_, _, secret := h.enable(t)
	ctx := context.Background()

	if err := h.svc.DisableTOTP(ctx, "wrong-password", codeAt(secret, h.now)); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("wrong password err = %v", err)
	}
	if err := h.svc.DisableTOTP(ctx, "saopanel2026", "000000"); !errors.Is(err, ErrInvalidSecondFactor) {
		t.Fatalf("wrong code err = %v", err)
	}
	status, err := h.svc.TOTPStatus(ctx)
	if err != nil || !status.Enabled {
		t.Fatalf("status after failed disable = %+v, %v", status, err)
	}
	if err := h.svc.DisableTOTP(ctx, "saopanel2026", codeAt(secret, h.now)); err != nil {
		t.Fatalf("disable: %v", err)
	}
	status, err = h.svc.TOTPStatus(ctx)
	if err != nil || status.Enabled || status.RecoveryCodesRemaining != 0 {
		t.Fatalf("status after disable = %+v, %v", status, err)
	}
}

func TestEnableIsSingleUse(t *testing.T) {
	h := newTOTPHarness(t)
	setup, err := h.svc.BeginTOTPSetup(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	raw, err := decodeTOTPSecret(setup.Secret)
	if err != nil {
		t.Fatal(err)
	}
	code := codeAt(raw, h.now)
	if _, err := h.svc.EnableTOTP(context.Background(), code, ""); err != nil {
		t.Fatalf("enable: %v", err)
	}
	if _, err := h.svc.BeginTOTPSetup(context.Background()); !errors.Is(err, ErrTOTPAlreadyEnabled) {
		t.Fatalf("second setup err = %v", err)
	}
	if _, err := h.svc.EnableTOTP(context.Background(), code, ""); !errors.Is(err, ErrTOTPAlreadyEnabled) {
		t.Fatalf("second enable err = %v", err)
	}
}

func TestRestrictedSessionPersists(t *testing.T) {
	h := newTOTPHarness(t)
	ctx := context.Background()
	res, err := h.svc.Login(ctx, LoginInput{
		Username: "admin", Password: "saopanel2026", IP: "203.0.113.9",
		RestrictedIfNoSecondFactor: true,
	})
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	if !res.User.Restricted {
		t.Fatal("login did not mark the session restricted")
	}
	u, ok, err := h.svc.Session(ctx, res.Token)
	if err != nil || !ok || !u.Restricted {
		t.Fatalf("session = %+v ok=%v err=%v", u, ok, err)
	}
}

func TestEnablePromotesOnlyTheSettingUpSession(t *testing.T) {
	h := newTOTPHarness(t)
	ctx := context.Background()
	login := func() LoginResult {
		res, err := h.svc.Login(ctx, LoginInput{
			Username: "admin", Password: "saopanel2026", IP: "203.0.113.9",
			RestrictedIfNoSecondFactor: true,
		})
		if err != nil {
			t.Fatalf("Login: %v", err)
		}
		return res
	}
	current, other := login(), login()
	setup, err := h.svc.BeginTOTPSetup(ctx)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := decodeTOTPSecret(setup.Secret)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.svc.EnableTOTP(ctx, codeAt(raw, h.now), current.Token); err != nil {
		t.Fatalf("EnableTOTP: %v", err)
	}
	u, ok, err := h.svc.Session(ctx, current.Token)
	if err != nil || !ok || u.Restricted {
		t.Fatalf("current session = %+v ok=%v err=%v", u, ok, err)
	}
	if _, ok, _ := h.svc.Session(ctx, other.Token); ok {
		t.Fatal("another restricted session survived enabling 2FA")
	}
}
