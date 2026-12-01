package redisctl

import (
	"bytes"
	"encoding/json"

	"saopanel/pkg/protocol"
)

func jsonUnsupported() error {
	return Coded(protocol.CodeRedisUnsupported,
		"无法安全解析 Redis --json 输出；请升级内置 Redis/redis-cli 到支持 --json 的版本")
}

// safeJSON replaces malformed UTF-8 bytes inside redis-cli's JSON strings so
// collection values can still be shown with U+FFFD. It is deliberately not
// used for SCAN: a fabricated key must never become an actionable key.
func safeJSON(raw []byte) []byte {
	return []byte(safeText(string(raw)))
}

func jsonArray(raw []byte) ([]json.RawMessage, error) {
	var out []json.RawMessage
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, jsonUnsupported()
	}
	return out, nil
}

func jsonScalar(raw json.RawMessage) (string, error) {
	var text string
	if err := json.Unmarshal(raw, &text); err == nil {
		return text, nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var number json.Number
	if err := dec.Decode(&number); err == nil {
		return number.String(), nil
	}
	return "", jsonUnsupported()
}

func jsonStringArray(raw []byte) ([]string, error) {
	var out []string
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, jsonUnsupported()
	}
	return out, nil
}

func jsonCursorItems(raw []byte) (string, []string, error) {
	parts, err := jsonArray(raw)
	if err != nil || len(parts) != 2 {
		return "", nil, jsonUnsupported()
	}
	cursor, err := normalizeCursorRaw(parts[0])
	if err != nil {
		return "", nil, Coded(protocol.CodeRedisError, "Redis SCAN 返回了非法 cursor")
	}
	items, err := jsonStringArray(parts[1])
	if err != nil {
		return "", nil, err
	}
	return cursor, items, nil
}

func normalizeCursorRaw(raw json.RawMessage) (string, error) {
	text, err := jsonScalar(raw)
	if err != nil {
		return "", err
	}
	cursor, err := NormalizeCursor(text)
	if err != nil {
		return "", Coded(protocol.CodeRedisError, "Redis cursor 不是合法数字")
	}
	return cursor, nil
}

// decodeZSet accepts both RESP2's flat [member, score, ...] array and the
// nested [[member, score], ...] shape newer redis-cli versions may emit.
func decodeZSet(raw []byte) ([]protocol.RedisScoredMember, error) {
	parts, err := jsonArray(raw)
	if err != nil {
		return nil, err
	}
	if len(parts) == 0 {
		return []protocol.RedisScoredMember{}, nil
	}
	var out []protocol.RedisScoredMember
	if first := bytes.TrimSpace(parts[0]); len(first) > 0 && first[0] == '[' {
		for _, part := range parts {
			pair, err := jsonArray(part)
			if err != nil || len(pair) < 2 {
				return nil, jsonUnsupported()
			}
			member, err := jsonScalar(pair[0])
			if err != nil {
				return nil, err
			}
			score, err := jsonScalar(pair[1])
			if err != nil {
				return nil, err
			}
			out = append(out, protocol.RedisScoredMember{Member: member, Score: score})
			if len(out) >= collectionLimit {
				break
			}
		}
		return out, nil
	}
	for i := 0; i+1 < len(parts) && len(out) < collectionLimit; i += 2 {
		member, err := jsonScalar(parts[i])
		if err != nil {
			return nil, err
		}
		score, err := jsonScalar(parts[i+1])
		if err != nil {
			return nil, err
		}
		out = append(out, protocol.RedisScoredMember{Member: member, Score: score})
	}
	if len(parts)%2 != 0 {
		return nil, jsonUnsupported()
	}
	return out, nil
}

func decodeStream(raw []byte) ([]protocol.RedisStreamEntry, error) {
	items, err := jsonArray(raw)
	if err != nil {
		return nil, err
	}
	out := make([]protocol.RedisStreamEntry, 0, len(items))
	for _, item := range items {
		if len(out) >= streamLimit {
			break
		}
		pair, err := jsonArray(item)
		if err != nil || len(pair) < 2 {
			return nil, jsonUnsupported()
		}
		id, err := jsonScalar(pair[0])
		if err != nil {
			return nil, err
		}
		fields, err := jsonStringArray(pair[1])
		if err != nil || len(fields)%2 != 0 {
			return nil, jsonUnsupported()
		}
		entry := protocol.RedisStreamEntry{ID: safeText(id)}
		for i := 0; i+1 < len(fields); i += 2 {
			entry.Fields = append(entry.Fields, protocol.RedisFieldValue{
				Field: safeText(fields[i]), Value: safeText(fields[i+1]),
			})
		}
		out = append(out, entry)
	}
	return out, nil
}
