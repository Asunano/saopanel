package redis

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"saopanel/internal/redisctl"
	"saopanel/pkg/protocol"
)

// Caller is the panel-to-agent door. *nodehub.Hub implements it; tests supply
// a fake so no Redis installation is required.
type Caller interface {
	Call(ctx context.Context, name string, args json.RawMessage) (string, json.RawMessage, error)
}

// SetAgent attaches the node link after the hub exists.
func (m *Module) SetAgent(c Caller) {
	m.mu.Lock()
	m.call = c
	m.mu.Unlock()
}

func (m *Module) caller() (Caller, error) {
	m.mu.RLock()
	c := m.call
	m.mu.RUnlock()
	if c == nil {
		return nil, redisctl.Coded(protocol.CodeRedisUnavailable, "没有可用的 agent")
	}
	return c, nil
}

func (m *Module) callRedis(ctx context.Context, req protocol.RedisManageRequest) (json.RawMessage, error) {
	if err := redisctl.NormalizeManageRequest(&req); err != nil {
		return nil, err
	}
	c, err := m.caller()
	if err != nil {
		return nil, err
	}
	runCtx, cancel := redisCallContext(ctx, req.Action)
	defer cancel()
	raw, err := json.Marshal(req)
	if err != nil {
		return nil, redisctl.Coded(protocol.CodeRedisError, "无法编码 Redis 请求")
	}
	_, out, err := c.Call(runCtx, protocol.RedisTool, raw)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return nil, redisctl.Coded(protocol.CodeRedisTimeout, "Redis 操作超时")
		}
		return nil, err
	}
	return out, nil
}

func redisCallContext(ctx context.Context, action string) (context.Context, context.CancelFunc) {
	timeout := 25 * time.Second
	if action == protocol.RedisActionBackup {
		timeout = 16 * time.Minute
	}
	return context.WithTimeout(ctx, timeout)
}
