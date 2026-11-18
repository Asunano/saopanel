package nodehub

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"saopanel/internal/core/registry"
	"saopanel/pkg/protocol"
	"saopanel/pkg/tool"
)

// This file is the panel → node direction: pick an online node, send a tool
// call, wait for the result, and publish the node-level tools.

// Call sends one tool call to the most recently active online node.
func (h *Hub) Call(ctx context.Context, name string, args json.RawMessage) (string, json.RawMessage, error) {
	id, sess, why := h.pick()
	if sess == nil {
		return "", nil, &LinkError{CodeName: CodeNodeOffline, Msg: why}
	}

	reqID := fmt.Sprintf("c%d", h.seq.Add(1))
	ch := make(chan protocol.ToolResult, 1)
	sess.expect(reqID, ch)
	defer sess.forget(reqID)

	if !sess.send(protocol.Frame{Type: protocol.TypeToolCall, ID: reqID, ToolCall: &protocol.ToolCall{
		Tool: name, Args: args,
	}}) {
		return id, nil, &LinkError{CodeName: CodeNodeOffline, Msg: "node link is closed"}
	}

	select {
	case <-ctx.Done():
		return id, nil, ctx.Err()
	case res := <-ch:
		if !res.OK {
			code := res.Code
			if code == "" {
				code = "internal"
			}
			return id, nil, &LinkError{CodeName: code, Msg: res.Msg}
		}
		return id, res.Data, nil
	}
}

// pick returns the session of the freshest node that is still online, plus a
// reason when there is none (so the AI gets "stale" rather than "missing").
func (h *Hub) pick() (string, *session, string) {
	now := h.now()
	h.mu.RLock()
	defer h.mu.RUnlock()

	var best *node
	var stale *node
	for _, n := range h.nodes {
		if n.sess == nil {
			continue
		}
		if now.Sub(n.lastSeen) > h.offlineAfter {
			if stale == nil || n.lastSeen.After(stale.lastSeen) {
				stale = n
			}
			continue
		}
		if best == nil || n.lastSeen.After(best.lastSeen) {
			best = n
		}
	}
	switch {
	case best != nil:
		return best.id, best.sess, ""
	case stale != nil:
		return stale.id, nil, fmt.Sprintf("node %s is offline (last seen %.0fs ago)",
			stale.name, now.Sub(stale.lastSeen).Seconds())
	default:
		return "", nil, "no node is connected"
	}
}

// RegisterTools publishes the node-level tools into the registry under the
// "host" namespace (tools are always <namespace>.<verb>; "host" is the node
// itself, not a sidebar module).
func (h *Hub) RegisterTools(reg *registry.Registry) error {
	return reg.RegisterToolProvider("host", h.Tools()...)
}

// Tools is the node capability set available in M0-3.
func (h *Hub) Tools() []tool.Tool {
	return []tool.Tool{{
		Name:       "host.info",
		Title:      "节点主机信息",
		Desc:       "通过节点 agent 读取 /proc 的主机快照：CPU、内存、负载、磁盘、运行时长（只读、不 fork）",
		Risk:       tool.RiskRead,
		Idempotent: true,
		Timeout:    5 * time.Second,
		Call:       h.hostInfo,
	}}
}

// HostInfo is the host.info result: which node answered plus its snapshot.
type HostInfo struct {
	NodeID   string            `json:"node_id"`
	Snapshot protocol.Snapshot `json:"snapshot"`
}

func (h *Hub) hostInfo(ctx context.Context, args json.RawMessage) (any, error) {
	id, raw, err := h.Call(ctx, "host.info", args)
	if err != nil {
		return nil, err
	}
	var snap protocol.Snapshot
	if err := json.Unmarshal(raw, &snap); err != nil {
		return nil, fmt.Errorf("host.info: decode snapshot: %w", err)
	}
	return HostInfo{NodeID: id, Snapshot: snap}, nil
}
