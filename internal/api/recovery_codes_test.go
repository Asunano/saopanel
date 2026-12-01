package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	"saopanel/internal/auth"
)

func TestRegenerateRecoveryCodesReturnsCodesOnce(t *testing.T) {
	f := twoFactorAuth()
	f.recovery = auth.TOTPRecoveryResult{
		RecoveryCodes: []string{"ABCD-EFGH-JKLM", "NOPQ-RSTU-VWXY"},
		Remaining:     10,
		RegeneratedAt: 123,
	}
	h := twoFactorHandler(f, false)
	rec := authRequest(t, h, http.MethodPost, "/api/auth/2fa/recovery-codes",
		`{"password":"saopanel2026","code":"123456"}`, adminCookie())
	if rec.Code != http.StatusOK {
		t.Fatalf("regenerate = %d body=%s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("cache-control = %q", rec.Header().Get("Cache-Control"))
	}
	var body auth.TOTPRecoveryResult
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.RecoveryCodes) != 2 || body.Remaining != 10 {
		t.Fatalf("body = %+v", body)
	}
	if strings.Contains(rec.Body.String(), "password") || strings.Contains(rec.Body.String(), "123456") {
		t.Fatalf("response echoes the submitted factor: %s", rec.Body.String())
	}
}

func TestRegenerateRecoveryCodesMapsErrors(t *testing.T) {
	f := twoFactorAuth()
	h := twoFactorHandler(f, false)
	cases := []struct {
		err  error
		code int
		name string
	}{
		{auth.ErrInvalidCredentials, http.StatusUnprocessableEntity, "invalid_credentials"},
		{auth.ErrInvalidSecondFactor, http.StatusUnprocessableEntity, "invalid_credentials"},
		{auth.ErrTOTPNotEnabled, http.StatusConflict, "not_enabled"},
		{auth.ErrTOTPUnavailable, http.StatusServiceUnavailable, "two_factor_unavailable"},
		{errors.New("boom"), http.StatusInternalServerError, "internal"},
	}
	for _, tc := range cases {
		f.recoveryErr = tc.err
		rec := authRequest(t, h, http.MethodPost, "/api/auth/2fa/recovery-codes",
			`{"password":"saopanel2026","code":"123456"}`, adminCookie())
		if rec.Code != tc.code || errorCode(t, rec) != tc.name {
			t.Fatalf("%v = %d body=%s", tc.err, rec.Code, rec.Body.String())
		}
	}
}

func TestRegenerateRecoveryCodesValidatesBodyAndRateLimit(t *testing.T) {
	f := twoFactorAuth()
	h := twoFactorHandler(f, false)
	rec := authRequest(t, h, http.MethodPost, "/api/auth/2fa/recovery-codes",
		`{"password":"","code":""}`, adminCookie())
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("empty body = %d body=%s", rec.Code, rec.Body.String())
	}

	f.recoveryErr = auth.ErrInvalidCredentials
	for i := 0; i < 5; i++ {
		rec := authRequest(t, h, http.MethodPost, "/api/auth/2fa/recovery-codes",
			`{"password":"wrong","code":"123456"}`, adminCookie())
		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("attempt %d = %d body=%s", i, rec.Code, rec.Body.String())
		}
	}
	rec = authRequest(t, h, http.MethodPost, "/api/auth/2fa/recovery-codes",
		`{"password":"wrong","code":"123456"}`, adminCookie())
	if rec.Code != http.StatusTooManyRequests || errorCode(t, rec) != "rate_limited" {
		t.Fatalf("locked = %d body=%s", rec.Code, rec.Body.String())
	}
}
