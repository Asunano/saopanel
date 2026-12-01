package takeover

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"saopanel/pkg/protocol"
)

// Caller is the panel-to-agent door. *nodehub.Hub implements it.
type Caller interface {
	Call(ctx context.Context, name string, args json.RawMessage) (string, json.RawMessage, error)
}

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
		return nil, coded(protocol.CodeTakeoverAgentUnavailable, "没有可用的 agent")
	}
	return c, nil
}

func (m *Module) callAgent(ctx context.Context, tool string, body any) (json.RawMessage, error) {
	c, err := m.caller()
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return nil, coded(protocol.CodeTakeoverRequestInvalid, "无法编码接管请求")
	}
	// Runtime detection is allowed to probe several fixed binaries and units;
	// one stale systemd unit can otherwise consume the whole request budget.
	runCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	_, out, err := c.Call(runCtx, tool, raw)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return nil, coded(protocol.CodeTakeoverUnavailable, "接管操作超时")
		}
		return nil, err
	}
	return out, nil
}

func coded(code, msg string) error { return &codedError{code: code, msg: msg} }

type codedError struct {
	code string
	msg  string
}

func (e *codedError) Error() string { return e.msg }
func (e *codedError) Code() string  { return e.code }

func codeOf(err error) string {
	if err == nil {
		return ""
	}
	var coded interface{ Code() string }
	if errors.As(err, &coded) {
		return coded.Code()
	}
	return ""
}
