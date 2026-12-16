package redisctl

import (
	"strconv"
	"strings"
	"unicode/utf8"

	"saopanel/pkg/protocol"
)

const (
	// MaxPatternBytes bounds SCAN MATCH. It is deliberately measured in bytes:
	// the value is a Redis glob, not a display string.
	MaxPatternBytes = 128
	// MaxKeyBytes keeps a single key detail/delete response bounded. SCAN can
	// still observe longer keys, but skips them as not safely manageable.
	MaxKeyBytes = 1024
	// ScanCount is fixed so one request cannot turn into an expensive cursor
	// sweep; the UI walks the cursor one page at a time.
	ScanCount = 100
	// MaxDB is Redis's default configured database count boundary. Requests
	// select db 0..255; out-of-range values are rejected before any CLI call.
	MaxDB = 255
)

// NormalizeManageRequest validates the action and canonicalizes the fields it
// owns. Fields belonging to another action are rejected rather than ignored.
// The vocabulary is read-only: every other action name is unsupported.
func NormalizeManageRequest(req *protocol.RedisManageRequest) error {
	if req == nil {
		return requestInvalid("Redis 请求为空")
	}
	if err := validateDB(req.DB); err != nil {
		return err
	}
	switch req.Action {
	case protocol.RedisActionStatus:
		return rejectRuntimeFields(req)
	case protocol.RedisActionScan:
		return normalizeScan(req)
	case protocol.RedisActionValue:
		return normalizeValue(req)
	default:
		return Coded(protocol.CodeRedisUnsupported, "不支持的 Redis 操作")
	}
}

func rejectRuntimeFields(req *protocol.RedisManageRequest) error {
	if req.Cursor != "" || req.Match != "" || req.Key != "" || req.Count != 0 || req.DB != 0 {
		return requestInvalid("该 Redis 操作不接受 cursor/match/key/count/db")
	}
	return nil
}

// NormalizeDB parses the optional HTTP/agent db query value. Empty means db 0;
// only unsigned decimal digits 0..255 are accepted so "+1", "-1", "1.0" and
// whitespace-only interior text are rejected consistently.
func NormalizeDB(raw string) (int, error) {
	text := strings.TrimSpace(raw)
	if text == "" {
		return 0, nil
	}
	for _, r := range text {
		if r < '0' || r > '9' {
			return 0, requestInvalid("db 必须是 0..255")
		}
	}
	db, err := strconv.Atoi(text)
	if err != nil || db < 0 || db > MaxDB {
		return 0, requestInvalid("db 必须是 0..255")
	}
	return db, nil
}

func validateDB(db int) error {
	if db < 0 || db > MaxDB {
		return requestInvalid("db 必须是 0..255")
	}
	return nil
}

func normalizeScan(req *protocol.RedisManageRequest) error {
	if req.Key != "" {
		return requestInvalid("keyspace 扫描不接受 key")
	}
	if req.Count != 0 && req.Count != ScanCount {
		return requestInvalid("count 只接受 100")
	}
	cursor, err := NormalizeCursor(req.Cursor)
	if err != nil {
		return err
	}
	match, err := NormalizeMatch(req.Match)
	if err != nil {
		return err
	}
	req.Cursor, req.Match, req.Count = cursor, match, ScanCount
	return nil
}

func normalizeValue(req *protocol.RedisManageRequest) error {
	if req.Cursor != "" || req.Match != "" || req.Count != 0 {
		return requestInvalid("key 详情不接受 cursor/match/count")
	}
	key, err := NormalizeKey(req.Key)
	if err != nil {
		return err
	}
	req.Key = key
	return nil
}

// NormalizeCursor accepts only an unsigned decimal cursor. Empty means 0.
func NormalizeCursor(raw string) (string, error) {
	cursor := strings.TrimSpace(raw)
	if cursor == "" {
		return "0", nil
	}
	if len(cursor) > 20 {
		return "", requestInvalid("cursor 不是合法数字")
	}
	for _, r := range cursor {
		if r < '0' || r > '9' {
			return "", requestInvalid("cursor 只能包含数字")
		}
	}
	n, err := strconv.ParseUint(cursor, 10, 64)
	if err != nil {
		return "", requestInvalid("cursor 超出范围")
	}
	return strconv.FormatUint(n, 10), nil
}

// NormalizeMatch accepts a UTF-8 Redis glob up to MaxPatternBytes. Empty means
// "*" so the first page works without a pattern.
func NormalizeMatch(raw string) (string, error) {
	if raw == "" {
		return "*", nil
	}
	if len(raw) > MaxPatternBytes {
		return "", requestInvalid("match 最长 128 字节")
	}
	if !utf8.ValidString(raw) || strings.IndexByte(raw, 0) >= 0 {
		return "", requestInvalid("match 必须是有效的 UTF-8 文本")
	}
	return raw, nil
}

// NormalizeKey keeps spaces and Chinese intact, rejects empty/oversized keys,
// invalid UTF-8 and C0/DEL control bytes. Control bytes are not representable
// unambiguously in the line-oriented parts of redis-cli output and a mangled
// key must never become a delete target.
func NormalizeKey(raw string) (string, error) {
	if raw == "" {
		return "", keyInvalid("key 不能为空")
	}
	if len(raw) > MaxKeyBytes {
		return "", keyInvalid("key 超过 1024 字节上限")
	}
	if !utf8.ValidString(raw) || hasControlByte([]byte(raw)) {
		return "", keyInvalid("key 必须是有效 UTF-8 且不能含控制字符")
	}
	return raw, nil
}

// DisplayableKey reports whether SCAN may offer this raw key to the UI. A
// binary or oversized key is omitted instead of being mangled into a different
// key that a later delete could target.
func DisplayableKey(raw []byte) bool {
	if len(raw) == 0 || len(raw) > MaxKeyBytes {
		return false
	}
	if !utf8.Valid(raw) {
		return false
	}
	for _, b := range raw {
		if isControlByte(b) {
			return false
		}
	}
	return true
}

func hasControlByte(raw []byte) bool {
	for _, b := range raw {
		if isControlByte(b) {
			return true
		}
	}
	return false
}

func isControlByte(b byte) bool {
	return b < 0x20 || b == 0x7f
}
