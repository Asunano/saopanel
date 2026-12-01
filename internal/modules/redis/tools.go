package redis

// AI tools for Redis. They reuse the fixed redis.manage agent tool, so the
// panel still never reads redis.pass, never forks redis-cli and never sends a
// free-form Redis command.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"time"

	"saopanel/internal/core/approval"
	"saopanel/internal/core/audit"
	"saopanel/internal/redisctl"
	"saopanel/pkg/protocol"
	"saopanel/pkg/tool"
)

type redisKeysArgs struct {
	Match  string `json:"match,omitempty"`
	Cursor string `json:"cursor,omitempty"`
}

type redisKeyArgs struct {
	Key string `json:"key"`
}

type redisDeleteArgs struct {
	Key     string `json:"key"`
	Confirm string `json:"confirm"`
}

func (m *Module) Tools() []tool.Tool {
	items := []tool.Tool{
		m.redisStatusTool(), m.redisKeysTool(), m.redisKeyTool(),
		m.redisDeleteTool(), m.redisBackupTool(), m.redisBackupsTool(),
	}
	for i := range items {
		items[i] = guardRedisTool(items[i])
	}
	return items
}

func guardRedisTool(t tool.Tool) tool.Tool {
	call := t.Call
	if call == nil {
		return t
	}
	t.Call = func(ctx context.Context, raw json.RawMessage) (any, error) {
		ctx, err := redisToolContext(ctx)
		if err != nil {
			return nil, err
		}
		return call(ctx, raw)
	}
	return t
}

func redisToolContext(ctx context.Context) (context.Context, error) {
	switch approval.RoleFrom(ctx) {
	case "", "admin":
		return ctx, nil
	default:
		return ctx, redisctl.Coded(protocol.CodeRedisAdminRequired,
			"administrator role required")
	}
}

func decodeRedisToolArgs(raw json.RawMessage, dst any) error {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		raw = []byte("{}")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return errors.New("extra JSON value")
		}
		return err
	}
	return nil
}

func (m *Module) redisStatusTool() tool.Tool {
	return tool.Tool{
		Name: "redis.status", Title: "Redis 状态",
		Risk: tool.RiskRead, Idempotent: true, Timeout: 30 * time.Second,
		Desc:   "INFO/DBSIZE/CONFIG/SLOWLOG 快照；不返回密码",
		Schema: json.RawMessage(`{"type":"object","properties":{}}`),
		Validate: func(raw json.RawMessage) error {
			var in struct{}
			return decodeRedisToolArgs(raw, &in)
		},
		Call: func(ctx context.Context, _ json.RawMessage) (any, error) {
			raw, err := m.callRedis(ctx, protocol.RedisManageRequest{
				Action: protocol.RedisActionStatus,
			})
			if err != nil {
				return nil, err
			}
			var out protocol.RedisStatus
			if err := json.Unmarshal(raw, &out); err != nil {
				return nil, redisctl.Coded(protocol.CodeRedisError,
					"agent 返回了无法解析的状态")
			}
			return out, nil
		},
	}
}

func (m *Module) redisKeysTool() tool.Tool {
	return tool.Tool{
		Name: "redis.keys", Title: "扫描 Redis key",
		Risk: tool.RiskRead, Idempotent: true, Timeout: 30 * time.Second,
		Desc: "SCAN 一页 100 个 key；match 最长 128 字节，cursor 为十进制",
		Schema: json.RawMessage(`{"type":"object","properties":{
			"match":{"type":"string"},"cursor":{"type":"string"}}}`),
		Validate: func(raw json.RawMessage) error {
			var in redisKeysArgs
			if err := decodeRedisToolArgs(raw, &in); err != nil {
				return err
			}
			if _, err := redisctl.NormalizeMatch(in.Match); err != nil {
				return err
			}
			_, err := redisctl.NormalizeCursor(in.Cursor)
			return err
		},
		Call: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var in redisKeysArgs
			if err := decodeRedisToolArgs(raw, &in); err != nil {
				return nil, err
			}
			req := protocol.RedisManageRequest{
				Action: protocol.RedisActionScan, Match: in.Match, Cursor: in.Cursor,
			}
			out, err := m.callRedis(ctx, req)
			if err != nil {
				return nil, err
			}
			var scan protocol.RedisScanResult
			if err := json.Unmarshal(out, &scan); err != nil {
				return nil, redisctl.Coded(protocol.CodeRedisError,
					"agent 返回了无法解析的 keyspace")
			}
			return scan, nil
		},
	}
}

func (m *Module) redisKeyTool() tool.Tool {
	return tool.Tool{
		Name: "redis.key", Title: "Redis key 详情",
		Risk: tool.RiskRead, Idempotent: true, Timeout: 30 * time.Second,
		Desc: "返回 type/TTL/长度和有界值；值不会超过 agent 的展示上限",
		Schema: json.RawMessage(`{"type":"object","required":["key"],
			"properties":{"key":{"type":"string"}}}`),
		Validate: func(raw json.RawMessage) error {
			var in redisKeyArgs
			if err := decodeRedisToolArgs(raw, &in); err != nil {
				return err
			}
			_, err := redisctl.NormalizeKey(in.Key)
			return err
		},
		Call: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var in redisKeyArgs
			if err := decodeRedisToolArgs(raw, &in); err != nil {
				return nil, err
			}
			out, err := m.callRedis(ctx, protocol.RedisManageRequest{
				Action: protocol.RedisActionValue, Key: in.Key,
			})
			if err != nil {
				return nil, err
			}
			var value protocol.RedisValue
			if err := json.Unmarshal(out, &value); err != nil {
				return nil, redisctl.Coded(protocol.CodeRedisError,
					"agent 返回了无法解析的 key 详情")
			}
			return value, nil
		},
	}
}

func (m *Module) redisDeleteTool() tool.Tool {
	return tool.Tool{
		Name: "redis.delete", Title: "删除 Redis key",
		Risk: tool.RiskDestructive, Idempotent: false, Timeout: 30 * time.Second,
		Desc: "删除单个 key；confirm 必须与 key 完全一致，审计只记哈希和长度",
		Schema: json.RawMessage(`{"type":"object","required":["key","confirm"],
			"properties":{"key":{"type":"string"},"confirm":{"type":"string"}}}`),
		Validate: func(raw json.RawMessage) error {
			var in redisDeleteArgs
			if err := decodeRedisToolArgs(raw, &in); err != nil {
				return err
			}
			req := protocol.RedisManageRequest{
				Action: protocol.RedisActionDelete, Key: in.Key, Confirm: in.Confirm,
			}
			return redisctl.NormalizeManageRequest(&req)
		},
		Call: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var in redisDeleteArgs
			if err := decodeRedisToolArgs(raw, &in); err != nil {
				return nil, err
			}
			req := protocol.RedisManageRequest{
				Action: protocol.RedisActionDelete, Key: in.Key, Confirm: in.Confirm,
			}
			if err := redisctl.NormalizeManageRequest(&req); err != nil {
				auditRedisToolDelete(ctx, in.Key, false, err)
				return nil, err
			}
			out, err := m.callRedis(ctx, req)
			if err != nil {
				auditRedisToolDelete(ctx, req.Key, false, err)
				return nil, err
			}
			var result protocol.RedisDeleteResult
			if err := json.Unmarshal(out, &result); err != nil {
				auditRedisToolDelete(ctx, req.Key, false, err)
				return nil, redisctl.Coded(protocol.CodeRedisError,
					"agent 返回了无法解析的删除结果")
			}
			auditRedisToolDelete(ctx, req.Key, result.Deleted, nil)
			return result, nil
		},
	}
}

func (m *Module) redisBackupTool() tool.Tool {
	return tool.Tool{
		Name: "redis.backup", Title: "创建 Redis RDB 备份",
		Risk: tool.RiskWrite, Idempotent: false, Timeout: 17 * time.Minute,
		Desc:   "触发一次 RDB 备份，返回文件名、大小和 sha256",
		Schema: json.RawMessage(`{"type":"object","properties":{}}`),
		Validate: func(raw json.RawMessage) error {
			var in struct{}
			return decodeRedisToolArgs(raw, &in)
		},
		Call: func(ctx context.Context, _ json.RawMessage) (any, error) {
			out, err := m.callRedis(ctx, protocol.RedisManageRequest{
				Action: protocol.RedisActionBackup,
			})
			if err != nil {
				return nil, err
			}
			var backup protocol.RedisBackup
			if err := json.Unmarshal(out, &backup); err != nil {
				return nil, redisctl.Coded(protocol.CodeRedisError,
					"agent 返回了无法解析的备份结果")
			}
			return backup, nil
		},
	}
}

func (m *Module) redisBackupsTool() tool.Tool {
	return tool.Tool{
		Name: "redis.backups", Title: "Redis 备份列表",
		Risk: tool.RiskRead, Idempotent: true, Timeout: 30 * time.Second,
		Desc:   "列出 state/backups/redis 下的 RDB 备份",
		Schema: json.RawMessage(`{"type":"object","properties":{}}`),
		Validate: func(raw json.RawMessage) error {
			var in struct{}
			return decodeRedisToolArgs(raw, &in)
		},
		Call: func(ctx context.Context, _ json.RawMessage) (any, error) {
			out, err := m.callRedis(ctx, protocol.RedisManageRequest{
				Action: protocol.RedisActionListBackups,
			})
			if err != nil {
				return nil, err
			}
			var list protocol.RedisBackupList
			if err := json.Unmarshal(out, &list); err != nil {
				return nil, redisctl.Coded(protocol.CodeRedisError,
					"agent 返回了无法解析的备份列表")
			}
			return list, nil
		},
	}
}

func auditRedisToolDelete(ctx context.Context, key string, deleted bool, err error) {
	sum := sha256.Sum256([]byte(key))
	extra := map[string]any{
		"key_sha256": hex.EncodeToString(sum[:6]),
		"key_length": len(key),
		"deleted":    deleted,
	}
	if code := redisctl.CodeOf(err); code != "" {
		extra["error"] = code
	}
	audit.Emit(ctx, audit.Event{
		Actor: approval.ActorFrom(ctx), Event: "redis.key_delete",
		Module: Name, Tool: protocol.RedisTool, Extra: extra,
	})
}
