package api

import (
	"net/http"
	"strings"
	"testing"

	"saopanel/internal/auth"
)

func TestTwoFactorStatusUsesSessionUser(t *testing.T) {
	f := twoFactorAuth()
	f.user = auth.User{ID: 7, Username: "viewer", Role: "viewer"}
	h := twoFactorHandler(f, false)
	cookie := &http.Cookie{Name: auth.SessionCookie, Value: "test-token"}
	rec := getWithCookie(t, h, "/api/auth/2fa/status", cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	if f.totpUserID != 7 {
		t.Fatalf("handler queried user %d, want the session user 7", f.totpUserID)
	}
	if !strings.Contains(rec.Body.String(), `"account":"viewer"`) {
		t.Fatalf("body does not name the session account: %s", rec.Body.String())
	}
}
