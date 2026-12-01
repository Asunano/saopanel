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
)

// NormalizeManageRequest validates the action and canonicalizes the fields it
// owns. Fields belonging to another action are rejected rather than ignored.
func NormalizeManageRequest(req *protocol.RedisManageRequest) error {
	if req == nil {
		return requestInvalid("Redis 请求为空")
	}
	switch req.Action {
	case protocol.RedisActionStatus, protocol.RedisActionBackup, protocol.RedisActionListBackups:
		if err := rejectRuntimeFields(req); err != nil {
			return err
		}
		return nil
	case protocol.RedisActionScan:
		return normalizeScan(req)
	case protocol.RedisActionValue:
		return normalizeValue(req)
	case protocol.RedisActionDelete:
		return normalizeDelete(req)
	default:
		return Coded(protocol.CodeRedisUnsupported, "不支持的 Redis 操作")
	}
}

func rejectRuntimeFields(req *protocol.RedisManageRequest) error {
	if req.Cursor != "" || req.Match != "" || req.Key != "" ||
		req.Confirm != "" || req.Count != 0 {
		return requestInvalid("该 Redis 操作不接受 cursor/match/key/confirm/count")
	}
	return nil
}

func normalizeScan(req *protocol.RedisManageRequest) error {
	if req.Key != "" || req.Confirm != "" {
		return requestInvalid("keyspace 扫描不接受 key/confirm")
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
	if req.Cursor != "" || req.Match != "" || req.Confirm != "" || req.Count != 0 {
		return requestInvalid("key 详情不接受 cursor/match/confirm/count")
	}
	key, err := NormalizeKey(req.Key)
	if err != nil {
		return err
	}
	req.Key = key
	return nil
}

func normalizeDelete(req *protocol.RedisManageRequest) error {
	if req.Cursor != "" || req.Match != "" || req.Count != 0 {
		return requestInvalid("删除接受 key/confirm，不接受 cursor/match/count")
	}
	key, err := NormalizeKey(req.Key)
	if err != nil {
		return err
	}
	if req.Confirm != key {
		return Coded(protocol.CodeRedisConfirmInvalid, "confirm 必须与 key 完全一致")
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
