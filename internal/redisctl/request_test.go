package redisctl

import (
	"strings"
	"testing"

	"saopanel/pkg/protocol"
)

func TestNormalizeManageRequestRejectsUnknownActionAndFieldSmuggling(t *testing.T) {
	cases := []struct {
		name string
		req  protocol.RedisManageRequest
		code string
	}{
		{"unknown action", protocol.RedisManageRequest{Action: "flushall"}, protocol.CodeRedisUnsupported},
		{"status with key", protocol.RedisManageRequest{Action: protocol.RedisActionStatus, Key: "k"}, protocol.CodeRedisRequestInvalid},
		{"scan with confirm", protocol.RedisManageRequest{Action: protocol.RedisActionScan, Confirm: "k"}, protocol.CodeRedisRequestInvalid},
		{"scan count", protocol.RedisManageRequest{Action: protocol.RedisActionScan, Count: 101}, protocol.CodeRedisRequestInvalid},
		{"value with count", protocol.RedisManageRequest{Action: protocol.RedisActionValue, Key: "k", Count: 100}, protocol.CodeRedisRequestInvalid},
		{"delete wrong confirm", protocol.RedisManageRequest{Action: protocol.RedisActionDelete, Key: "k", Confirm: "K"}, protocol.CodeRedisConfirmInvalid},
		{"empty key", protocol.RedisManageRequest{Action: protocol.RedisActionValue}, protocol.CodeRedisKeyInvalid},
		{"long key", protocol.RedisManageRequest{Action: protocol.RedisActionValue, Key: strings.Repeat("a", MaxKeyBytes+1)}, protocol.CodeRedisKeyInvalid},
	}
	for _, tc := range cases {
		req := tc.req
		if got := CodeOf(NormalizeManageRequest(&req)); got != tc.code {
			t.Fatalf("%s code = %s, want %s", tc.name, got, tc.code)
		}
	}
}

func TestNormalizeManageRequestDefaultsAndExactDelete(t *testing.T) {
	req := protocol.RedisManageRequest{Action: protocol.RedisActionScan}
	if err := NormalizeManageRequest(&req); err != nil {
		t.Fatal(err)
	}
	if req.Cursor != "0" || req.Match != "*" || req.Count != ScanCount {
		t.Fatalf("scan defaults = %+v", req)
	}
	key := "带 空格"
	deleteReq := protocol.RedisManageRequest{
		Action: protocol.RedisActionDelete, Key: key, Confirm: key,
	}
	if err := NormalizeManageRequest(&deleteReq); err != nil {
		t.Fatal(err)
	}
}

func TestCursorAndMatchValidation(t *testing.T) {
	for _, raw := range []string{"-1", "1x", "999999999999999999999", " 0 1"} {
		if _, err := NormalizeCursor(raw); CodeOf(err) != protocol.CodeRedisRequestInvalid {
			t.Fatalf("cursor %q code = %s", raw, CodeOf(err))
		}
	}
	for _, raw := range []string{"0", "18446744073709551615"} {
		if _, err := NormalizeCursor(raw); err != nil {
			t.Fatalf("cursor %q: %v", raw, err)
		}
	}
	if _, err := NormalizeMatch(strings.Repeat("中", MaxPatternBytes)); err == nil {
		t.Fatal("oversized match accepted")
	}
	if _, err := NormalizeMatch("中文 *"); err != nil {
		t.Fatal(err)
	}
}

func TestNormalizeKeyKeepsSpacesAndChinese(t *testing.T) {
	key := " 订单:待支付 "
	got, err := NormalizeKey(key)
	if err != nil || got != key {
		t.Fatalf("key = %q err = %v", got, err)
	}
	for _, key := range []string{"a\x00b", "a\nb", "a\rb", "a\tb", "a\x1fb", "a\x7fb"} {
		if _, err := NormalizeKey(key); CodeOf(err) != protocol.CodeRedisKeyInvalid {
			t.Fatalf("control key %q code = %s", key, CodeOf(err))
		}
	}
	if DisplayableKey([]byte{0xff}) {
		t.Fatal("binary key accepted for the UI")
	}
	if DisplayableKey([]byte("line\nbreak")) || DisplayableKey([]byte("tab\tkey")) {
		t.Fatal("control key accepted for the UI")
	}
	if !DisplayableKey([]byte("中文 key")) {
		t.Fatal("UTF-8 key rejected")
	}
}
