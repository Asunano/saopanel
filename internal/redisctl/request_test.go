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
		{"status with match", protocol.RedisManageRequest{Action: protocol.RedisActionStatus, Match: "*"}, protocol.CodeRedisRequestInvalid},
		{"scan count", protocol.RedisManageRequest{Action: protocol.RedisActionScan, Count: 101}, protocol.CodeRedisRequestInvalid},
		{"value with count", protocol.RedisManageRequest{Action: protocol.RedisActionValue, Key: "k", Count: 100}, protocol.CodeRedisRequestInvalid},
		// P9-2: the removed write actions are not silently ignored.
		{"delete", protocol.RedisManageRequest{Action: "delete", Key: "k"}, protocol.CodeRedisUnsupported},
		{"backup", protocol.RedisManageRequest{Action: "backup"}, protocol.CodeRedisUnsupported},
		{"list_backups", protocol.RedisManageRequest{Action: "list_backups"}, protocol.CodeRedisUnsupported},
		{"command", protocol.RedisManageRequest{Action: "command"}, protocol.CodeRedisUnsupported},
		{"empty key", protocol.RedisManageRequest{Action: protocol.RedisActionValue}, protocol.CodeRedisKeyInvalid},
		{"long key", protocol.RedisManageRequest{Action: protocol.RedisActionValue, Key: strings.Repeat("a", MaxKeyBytes+1)}, protocol.CodeRedisKeyInvalid},
		{"db negative", protocol.RedisManageRequest{Action: protocol.RedisActionScan, DB: -1}, protocol.CodeRedisRequestInvalid},
		{"db too large scan", protocol.RedisManageRequest{Action: protocol.RedisActionScan, DB: 256}, protocol.CodeRedisRequestInvalid},
		{"db too large value", protocol.RedisManageRequest{Action: protocol.RedisActionValue, Key: "k", DB: 256}, protocol.CodeRedisRequestInvalid},
		{"status with db", protocol.RedisManageRequest{Action: protocol.RedisActionStatus, DB: 1}, protocol.CodeRedisRequestInvalid},
	}
	for _, tc := range cases {
		req := tc.req
		if got := CodeOf(NormalizeManageRequest(&req)); got != tc.code {
			t.Fatalf("%s code = %s, want %s", tc.name, got, tc.code)
		}
	}
}

func TestNormalizeManageRequestDefaults(t *testing.T) {
	req := protocol.RedisManageRequest{Action: protocol.RedisActionScan}
	if err := NormalizeManageRequest(&req); err != nil {
		t.Fatal(err)
	}
	if req.Cursor != "0" || req.Match != "*" || req.Count != ScanCount {
		t.Fatalf("scan defaults = %+v", req)
	}
	key := "带 空格"
	valueReq := protocol.RedisManageRequest{Action: protocol.RedisActionValue, Key: key}
	if err := NormalizeManageRequest(&valueReq); err != nil {
		t.Fatal(err)
	}
	if valueReq.Key != key {
		t.Fatalf("value key = %q", valueReq.Key)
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

func TestNormalizeManageRequestAllowsDBBoundaries(t *testing.T) {
	for _, db := range []int{0, 15, 255} {
		scan := protocol.RedisManageRequest{Action: protocol.RedisActionScan, DB: db}
		if err := NormalizeManageRequest(&scan); err != nil {
			t.Fatalf("scan db %d: %v", db, err)
		}
		if scan.DB != db {
			t.Fatalf("scan db = %d, want %d", scan.DB, db)
		}
		value := protocol.RedisManageRequest{Action: protocol.RedisActionValue, Key: "k", DB: db}
		if err := NormalizeManageRequest(&value); err != nil {
			t.Fatalf("value db %d: %v", db, err)
		}
		if value.DB != db {
			t.Fatalf("value db = %d, want %d", value.DB, db)
		}
	}
	for _, db := range []int{-1, 256, 1000} {
		req := protocol.RedisManageRequest{Action: protocol.RedisActionScan, DB: db}
		err := NormalizeManageRequest(&req)
		if CodeOf(err) != protocol.CodeRedisRequestInvalid || err.Error() != "db 必须是 0..255" {
			t.Fatalf("db %d: code=%s err=%v", db, CodeOf(err), err)
		}
	}
	status := protocol.RedisManageRequest{Action: protocol.RedisActionStatus, DB: 2}
	if err := NormalizeManageRequest(&status); CodeOf(err) != protocol.CodeRedisRequestInvalid {
		t.Fatalf("status db code = %s err=%v", CodeOf(err), err)
	}
}

func TestNormalizeDB(t *testing.T) {
	valid := map[string]int{"": 0, "   ": 0, "0": 0, "15": 15, " 255 ": 255}
	for raw, want := range valid {
		got, err := NormalizeDB(raw)
		if err != nil || got != want {
			t.Fatalf("NormalizeDB(%q) = %d, %v; want %d", raw, got, err, want)
		}
	}
	for _, raw := range []string{"abc", "-1", "+1", "1.5", "256", "999999999999999999999", "1 2", "０"} {
		if _, err := NormalizeDB(raw); CodeOf(err) != protocol.CodeRedisRequestInvalid ||
			err.Error() != "db 必须是 0..255" {
			t.Fatalf("NormalizeDB(%q) code=%s err=%v", raw, CodeOf(err), err)
		}
	}
}
