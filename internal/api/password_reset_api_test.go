package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func TestPasswordResetTokenHTTP(t *testing.T) {
	h, _ := newPasswordHandler(t)
	admin := rbacLoginCookie(t, h, "admin", "saopanel2026")
	target := createUserHTTP(t, h, admin, "bob", "Operator#12345", "viewer")
	targetCookie := rbacLoginCookie(t, h, "bob", "Operator#12345")
	path := fmt.Sprintf("/api/auth/users/%d/password-reset-token", target.ID)

	assertPasswordError(t, doJSON(t, h, http.MethodPost, path,
		`{"current_password":"wrong"}`, admin, ""),
		http.StatusUnauthorized, "invalid_current_password")
	rec := doJSON(t, h, http.MethodPost, path,
		`{"current_password":"saopanel2026"}`, admin, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("issue = %d: %s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Cache-Control"); !strings.Contains(got, "no-store") {
		t.Fatalf("Cache-Control = %q", got)
	}
	var grant struct {
		Username  string `json:"username"`
		Token     string `json:"token"`
		ExpiresAt int64  `json:"expires_at"`
		ExpiresIn int64  `json:"expires_in"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &grant); err != nil {
		t.Fatal(err)
	}
	if grant.Username != "bob" || !strings.HasPrefix(grant.Token, "spr_") ||
		grant.ExpiresIn != 900 || grant.ExpiresAt <= 0 {
		t.Fatalf("grant = %+v", grant)
	}

	assertPasswordError(t, doJSON(t, h, http.MethodPost, "/api/auth/password/reset",
		`{"username":"bob","token":"spr_wrong","new_password":"Reset#12345"}`, nil, ""),
		http.StatusUnauthorized, "invalid_reset_token")
	assertPasswordError(t, doJSON(t, h, http.MethodPost, "/api/auth/password/reset",
		fmt.Sprintf(`{"username":"ghost","token":%q,"new_password":"Reset#12345"}`, grant.Token), nil, ""),
		http.StatusUnauthorized, "invalid_reset_token")
	rec = doJSON(t, h, http.MethodPost, "/api/auth/password/reset",
		fmt.Sprintf(`{"username":"bob","token":%q,"new_password":"Reset#12345"}`, grant.Token), nil, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("token reset = %d: %s", rec.Code, rec.Body.String())
	}
	if rec := doJSON(t, h, http.MethodGet, "/api/modules", "", targetCookie, ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("target session = %d, want 401", rec.Code)
	}
	if rec := doJSON(t, h, http.MethodPost, "/api/auth/login",
		`{"username":"bob","password":"Operator#12345"}`, nil, ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("old password = %d", rec.Code)
	}
	rbacLoginCookie(t, h, "bob", "Reset#12345")
	assertPasswordError(t, doJSON(t, h, http.MethodPost, "/api/auth/password/reset",
		fmt.Sprintf(`{"username":"bob","token":%q,"new_password":"Another#12345"}`, grant.Token), nil, ""),
		http.StatusUnauthorized, "invalid_reset_token")
}

func TestPasswordResetTokenUnknownTargetHTTP(t *testing.T) {
	h, _ := newPasswordHandler(t)
	admin := rbacLoginCookie(t, h, "admin", "saopanel2026")
	assertPasswordError(t, doJSON(t, h, http.MethodPost,
		fmt.Sprintf("/api/auth/users/%d/password-reset-token", 9999),
		`{"current_password":"saopanel2026"}`, admin, ""),
		http.StatusNotFound, "user_not_found")
}

func TestPasswordResetRateLimitHTTP(t *testing.T) {
	h, _ := newPasswordHandler(t)
	body := `{"username":"ghost","token":"spr_wrong","new_password":"Reset#12345"}`
	for i := 0; i < 5; i++ {
		rec := doJSON(t, h, http.MethodPost, "/api/auth/password/reset", body, nil, "")
		assertPasswordError(t, rec, http.StatusUnauthorized, "invalid_reset_token")
	}
	rec := doJSON(t, h, http.MethodPost, "/api/auth/password/reset", body, nil, "")
	assertPasswordError(t, rec, http.StatusTooManyRequests, "rate_limited")
	if strings.Contains(rec.Body.String(), "spr_wrong") {
		t.Fatal("rate-limit response echoes the token")
	}
}

func TestResetTokenErrorsDoNotEnumerateUsers(t *testing.T) {
	h, _ := newPasswordHandler(t)
	admin := rbacLoginCookie(t, h, "admin", "saopanel2026")
	target := createUserHTTP(t, h, admin, "bob", "Operator#12345", "viewer")
	rec := doJSON(t, h, http.MethodPost,
		fmt.Sprintf("/api/auth/users/%d/password-reset-token", target.ID),
		`{"current_password":"saopanel2026"}`, admin, "")
	var grant struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &grant); err != nil {
		t.Fatal(err)
	}
	wrongToken := doJSON(t, h, http.MethodPost, "/api/auth/password/reset",
		`{"username":"bob","token":"spr_wrong","new_password":"Reset#12345"}`, nil, "")
	unknownUser := doJSON(t, h, http.MethodPost, "/api/auth/password/reset",
		fmt.Sprintf(`{"username":"ghost","token":%q,"new_password":"Reset#12345"}`, grant.Token), nil, "")
	if wrongToken.Code != unknownUser.Code || wrongToken.Body.String() != unknownUser.Body.String() {
		t.Fatalf("responses differ: %d %s / %d %s", wrongToken.Code, wrongToken.Body.String(),
			unknownUser.Code, unknownUser.Body.String())
	}
}
