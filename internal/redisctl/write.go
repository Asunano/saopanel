package redisctl

import (
	"math"
	"strconv"
	"strings"
	"unicode/utf8"

	"saopanel/pkg/protocol"
)

// Write-side limits. One request body is capped at 4 MiB by the HTTP layer;
// these keep individual commands and responses bounded inside that envelope.
const (
	// MaxTTLSeconds is ten years, the largest expiry a panel key may request.
	MaxTTLSeconds = 315360000
	// MaxStringValueBytes bounds one string value (256 KiB).
	MaxStringValueBytes = 256 << 10
	// MaxCollectionItems bounds hash/list/set/zset entries per key.
	MaxCollectionItems = 1000
	// MaxElementBytes bounds one field, member or collection value.
	MaxElementBytes = 8 << 10
	// MaxKeysPerBatch bounds one delete or expiry request.
	MaxKeysPerBatch = 100

	// RedisConfirmDelete is the literal confirm of a batch delete.
	RedisConfirmDelete = "DELETE"
	// RedisConfirmFlush is the literal confirm of FLUSHDB.
	RedisConfirmFlush = "FLUSHDB"
)

// NormalizeKeyWrite validates and canonicalizes one create/update body.
func NormalizeKeyWrite(req *protocol.RedisKeyWriteRequest) error {
	if req == nil {
		return requestInvalid("Redis 请求为空")
	}
	if _, err := NormalizeKey(req.Key); err != nil {
		return err
	}
	kind, err := normalizeWriteType(req.Type)
	if err != nil {
		return err
	}
	req.Type = kind
	if err := normalizeTTLSeconds(req.TTLSeconds); err != nil {
		return err
	}
	switch kind {
	case "string":
		return normalizeStringField(req)
	case "hash":
		return normalizeHashField(req)
	case "list":
		return normalizeStringListField(req, false)
	case "set":
		return normalizeStringListField(req, true)
	default:
		return normalizeZSetField(req)
	}
}

func normalizeWriteType(raw string) (string, error) {
	switch raw {
	case "string", "hash", "list", "set", "zset":
		return raw, nil
	case "stream":
		return "", Coded(protocol.CodeRedisUnsupported, "暂不支持编辑 stream 类型")
	default:
		return "", requestInvalid("type 必须是 string/hash/list/set/zset")
	}
}

func normalizeTTLSeconds(ttl int64) error {
	if ttl == 0 {
		return nil
	}
	if ttl < 1 || ttl > MaxTTLSeconds {
		return requestInvalid("ttl_seconds 必须是 0 或 1..315360000")
	}
	return nil
}

func normalizeStringField(req *protocol.RedisKeyWriteRequest) error {
	if req.Value == nil {
		return requestInvalid("string 类型必须提供 value")
	}
	if req.Hash != nil || req.List != nil || req.Set != nil || req.ZSet != nil {
		return requestInvalid("string 类型不接受 hash/list/set/zset 字段")
	}
	return validateTextElement(*req.Value, "value", MaxStringValueBytes)
}

func normalizeHashField(req *protocol.RedisKeyWriteRequest) error {
	if req.Value != nil || req.List != nil || req.Set != nil || req.ZSet != nil {
		return requestInvalid("hash 类型只接受 hash 字段")
	}
	if req.Hash == nil || len(*req.Hash) < 1 || len(*req.Hash) > MaxCollectionItems {
		return requestInvalid("hash 必须包含 1..1000 个条目")
	}
	for _, entry := range *req.Hash {
		if err := validateTextElement(entry.Field, "hash.field", MaxElementBytes); err != nil {
			return err
		}
		if err := validateTextElement(entry.Value, "hash.value", MaxElementBytes); err != nil {
			return err
		}
	}
	return nil
}

func normalizeStringListField(req *protocol.RedisKeyWriteRequest, wantSet bool) error {
	label := "list"
	if wantSet {
		label = "set"
	}
	if req.Value != nil || req.Hash != nil || req.ZSet != nil {
		return requestInvalid(label + " 类型只接受 " + label + " 字段")
	}
	items := req.List
	if wantSet {
		if req.List != nil {
			return requestInvalid("set 类型只接受 set 字段")
		}
		items = req.Set
	} else if req.Set != nil {
		return requestInvalid("list 类型只接受 list 字段")
	}
	if items == nil || len(*items) < 1 || len(*items) > MaxCollectionItems {
		return requestInvalid(label + " 必须包含 1..1000 个元素")
	}
	for _, item := range *items {
		if err := validateTextElement(item, label, MaxElementBytes); err != nil {
			return err
		}
	}
	return nil
}

func normalizeZSetField(req *protocol.RedisKeyWriteRequest) error {
	if req.Value != nil || req.Hash != nil || req.List != nil || req.Set != nil {
		return requestInvalid("zset 类型只接受 zset 字段")
	}
	if req.ZSet == nil || len(*req.ZSet) < 1 || len(*req.ZSet) > MaxCollectionItems {
		return requestInvalid("zset 必须包含 1..1000 个条目")
	}
	for _, entry := range *req.ZSet {
		if err := validateTextElement(entry.Member, "zset.member", MaxElementBytes); err != nil {
			return err
		}
		if err := validateScore(entry.Score); err != nil {
			return err
		}
	}
	return nil
}

func validateTextElement(raw, field string, maxBytes int) error {
	if len(raw) > maxBytes {
		return requestInvalid(field + " 超过 " + strconv.Itoa(maxBytes) + " 字节上限")
	}
	if !utf8.ValidString(raw) {
		return requestInvalid(field + " 必须是有效 UTF-8")
	}
	if strings.IndexByte(raw, 0) >= 0 {
		return requestInvalid(field + " 不能包含 NUL 字符")
	}
	return nil
}

func validateScore(raw string) error {
	if raw == "" {
		return requestInvalid("zset score 必须是合法浮点数")
	}
	value, err := strconv.ParseFloat(raw, 64)
	if err != nil || math.IsNaN(value) || math.IsInf(value, 0) {
		return requestInvalid("zset score 必须是合法浮点数")
	}
	return nil
}

// NormalizeDeleteKeys validates the destructive batch delete: confirm must be
// the literal DELETE, then keys are deduplicated and normalized.
func NormalizeDeleteKeys(req *protocol.RedisDeleteKeysRequest) error {
	if req == nil {
		return requestInvalid("Redis 请求为空")
	}
	if req.Confirm != RedisConfirmDelete {
		return Coded(protocol.CodeRedisConfirmInvalid, `confirm 必须是 "DELETE"`)
	}
	keys, err := normalizeBatchKeys(req.Keys)
	if err != nil {
		return err
	}
	req.Keys = keys
	return nil
}

// NormalizeExpire validates a batch expiry request. Zero means PERSIST.
func NormalizeExpire(req *protocol.RedisExpireRequest) error {
	if req == nil {
		return requestInvalid("Redis 请求为空")
	}
	keys, err := normalizeBatchKeys(req.Keys)
	if err != nil {
		return err
	}
	if err := normalizeTTLSeconds(req.TTLSeconds); err != nil {
		return err
	}
	req.Keys = keys
	return nil
}

// NormalizeFlushConfirm requires the literal FLUSHDB confirmation.
func NormalizeFlushConfirm(confirm string) error {
	if confirm != RedisConfirmFlush {
		return Coded(protocol.CodeRedisConfirmInvalid, `confirm 必须是 "FLUSHDB"`)
	}
	return nil
}

// NormalizeBackupDelete validates a backup name and requires confirm to equal
// that exact name.
func NormalizeBackupDelete(name, confirm string) error {
	if err := ValidateBackupName(name); err != nil {
		return err
	}
	if confirm != name {
		return Coded(protocol.CodeRedisConfirmInvalid, "confirm 必须与备份名完全一致")
	}
	return nil
}

func normalizeBatchKeys(raw []string) ([]string, error) {
	if len(raw) < 1 || len(raw) > MaxKeysPerBatch {
		return nil, requestInvalid("keys 必须包含 1..100 个 key")
	}
	out := make([]string, 0, len(raw))
	seen := make(map[string]struct{}, len(raw))
	for _, key := range raw {
		normalized, err := NormalizeKey(key)
		if err != nil {
			return nil, err
		}
		if _, dup := seen[normalized]; dup {
			continue
		}
		seen[normalized] = struct{}{}
		out = append(out, normalized)
	}
	return out, nil
}
