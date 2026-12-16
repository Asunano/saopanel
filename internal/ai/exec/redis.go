package exec

// Redis skills: read-only status, one SCAN page of keys and one key's value.
// The agent's /v1/redis surface has no writes after P9-2, so every tool here is
// RiskRead and spends no approval. Key segments are escaped exactly once and
// dot segments are refused before the path is built.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"

	"saopanel/pkg/tool"
)

const (
	redisMatchMaxBytes = 128
	redisKeyMaxBytes   = 1024
	redisCursorMaxLen  = 20
)

type redisKeysArgs struct {
	Match  string `json:"match,omitempty"`
	Cursor string `json:"cursor,omitempty"`
}

type redisKeyArgs struct {
	Key string `json:"key"`
}

const redisKeysSchema = `{"type":"object","properties":{
	"match":{"type":"string","description":"Redis glob 过滤，最长 128 字节"},
	"cursor":{"type":"string","description":"SCAN 游标（数字），省略从 0 开始"}}}`

const redisKeySchema = `{"type":"object","required":["key"],"properties":{
	"key":{"type":"string","description":"Redis key，最长 1024 字节；不能含控制字符，不能含 . 或 .. 路径段"}}}`

func (r *Runner) redisTools() []tool.Tool {
	return []tool.Tool{r.redisStatusTool(), r.redisKeysTool(), r.redisKeyTool()}
}

func validateRedisMatch(raw string) error {
	if len(raw) > redisMatchMaxBytes {
		return fmt.Errorf("args_invalid: match must be at most %d bytes", redisMatchMaxBytes)
	}
	if !utf8.ValidString(raw) || strings.IndexByte(raw, 0) >= 0 {
		return fmt.Errorf("args_invalid: match must be valid UTF-8 without NUL")
	}
	return nil
}

func validateRedisCursor(raw string) (string, error) {
	cursor := strings.TrimSpace(raw)
	if cursor == "" {
		return "", nil
	}
	if len(cursor) > redisCursorMaxLen {
		return "", fmt.Errorf("args_invalid: cursor is not a valid Redis cursor")
	}
	for _, r := range cursor {
		if r < '0' || r > '9' {
			return "", fmt.Errorf("args_invalid: cursor must contain digits only")
		}
	}
	if _, err := strconv.ParseUint(cursor, 10, 64); err != nil {
		return "", fmt.Errorf("args_invalid: cursor is out of range")
	}
	return cursor, nil
}

func validateRedisKey(raw string) error {
	if raw == "" {
		return fmt.Errorf("args_invalid: key is required")
	}
	if len(raw) > redisKeyMaxBytes {
		return fmt.Errorf("args_invalid: key must be at most %d bytes", redisKeyMaxBytes)
	}
	if !utf8.ValidString(raw) || hasControl(raw) {
		return fmt.Errorf("args_invalid: key must be valid UTF-8 without control characters")
	}
	for _, seg := range strings.Split(raw, "/") {
		if seg == "." || seg == ".." {
			return fmt.Errorf("args_invalid: key must not contain '.' or '..' path segments")
		}
	}
	return nil
}

func (r *Runner) redisStatusTool() tool.Tool {
	return tool.Tool{
		Name: "redis.status", Title: "Redis 状态", Risk: tool.RiskRead, Idempotent: true,
		Desc:   "读取节点本地 Redis 的运行状态与 keyspace 概览（GET /v1/redis/status），只读。",
		Schema: json.RawMessage(`{"type":"object","properties":{}}`),
		Call: r.run("redis", "redis.status", func(ctx context.Context, raw json.RawMessage) (any, error) {
			if err := decodeArgs(raw, &struct{}{}); err != nil {
				return nil, argsErr(err)
			}
			out, err := r.call(ctx, "GET", "/v1/redis/status", nil, nil, timeMinute)
			if err != nil {
				return nil, err
			}
			return dataObject(out), nil
		}),
	}
}

func (r *Runner) redisKeysTool() tool.Tool {
	return tool.Tool{
		Name: "redis.keys", Title: "扫描 Redis key", Risk: tool.RiskRead, Idempotent: true,
		Desc:   "按游标扫描一页 Redis key（GET /v1/redis/keys?match=&cursor=），只读；match 最长 128 字节。",
		Schema: json.RawMessage(redisKeysSchema),
		Call: r.run("redis", "redis.keys", func(ctx context.Context, raw json.RawMessage) (any, error) {
			var a redisKeysArgs
			if err := decodeArgs(raw, &a); err != nil {
				return nil, argsErr(err)
			}
			if err := validateRedisMatch(a.Match); err != nil {
				return nil, err
			}
			cursor, err := validateRedisCursor(a.Cursor)
			if err != nil {
				return nil, err
			}
			q := url.Values{}
			if a.Match != "" {
				q.Set("match", a.Match)
			}
			if cursor != "" {
				q.Set("cursor", cursor)
			}
			out, err := r.call(ctx, "GET", withQuery("/v1/redis/keys", q), nil, nil, timeMinute)
			if err != nil {
				return nil, err
			}
			return dataObject(out), nil
		}),
	}
}

func (r *Runner) redisKeyTool() tool.Tool {
	return tool.Tool{
		Name: "redis.key", Title: "读取 Redis key", Risk: tool.RiskRead, Idempotent: true,
		Desc:   "读取一个 Redis key 的值与 TTL（GET /v1/redis/keys/{key}）。key 会按路径段编码，拒绝 . 与 .. 段。",
		Schema: json.RawMessage(redisKeySchema),
		Call: r.run("redis", "redis.key", func(ctx context.Context, raw json.RawMessage) (any, error) {
			var a redisKeyArgs
			if err := decodeArgs(raw, &a); err != nil {
				return nil, argsErr(err)
			}
			if err := validateRedisKey(a.Key); err != nil {
				return nil, err
			}
			path := "/v1/redis/keys/" + url.PathEscape(a.Key)
			out, err := r.call(ctx, "GET", path, nil, nil, timeMinute)
			if err != nil {
				return nil, err
			}
			return dataObject(out), nil
		}),
	}
}
