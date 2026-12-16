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

// nodeContextKey carries an explicit node selector through invoke.
type nodeContextKey struct{}

// WithNodeID binds a tool call to one node. CallNode still validates the id and
// liveness; this helper only carries the selector through module code.
func WithNodeID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, nodeContextKey{}, id)
}

// NodeIDFromContext returns the explicit selector, if the transport supplied
// one. Without a selector the hub uses the home node, never the freshest one.
func NodeIDFromContext(ctx context.Context) (string, bool) {
	id, ok := ctx.Value(nodeContextKey{}).(string)
	return id, ok && id != ""
}

// CodeNodeRequired is "no node was selected and this panel has no home node".
// It is a panel-side code: the agent never sends it.
const CodeNodeRequired = "node_required"

// Call sends one tool call to the node selected by the context, or to the home
// node when no selector is present. It never falls back to the freshest node:
// old modules that do not know about nodes still land on home, and a panel
// without a home answers node_required instead of guessing.
func (h *Hub) Call(ctx context.Context, name string, args json.RawMessage) (string, json.RawMessage, error) {
	if nodeID, ok := NodeIDFromContext(ctx); ok {
		return h.CallNode(ctx, nodeID, name, args)
	}
	return h.CallHome(ctx, name, args)
}

// CallHome sends one tool call to the persisted home node. A home that the
// registry knows but that has no live session is node_offline, not
// node_not_found: the panel knows the machine, it just cannot reach it.
func (h *Hub) CallHome(ctx context.Context, name string, args json.RawMessage) (string, json.RawMessage, error) {
	id, sess, err := h.homeSession()
	if err != nil {
		return id, nil, err
	}
	return h.callSession(ctx, id, sess, name, args)
}

// homeSession resolves the home node to a live session. It is the one
// selection rule for everything that carries no explicit node: old modules,
// host.info and terminals all land on home, never on the freshest agent. A
// panel without a home answers node_required instead of guessing between
// connected machines.
func (h *Hub) homeSession() (string, *session, error) {
	id, ok := h.HomeNodeID()
	if !ok {
		return "", nil, &LinkError{CodeName: CodeNodeRequired,
			Msg: "no node was selected and no home node is set"}
	}
	n, sess, why := h.selectNode(id)
	if sess == nil {
		if n == nil {
			why = "home node " + id + " is not connected to this panel"
		}
		return id, nil, &LinkError{CodeName: CodeNodeOffline, Msg: why}
	}
	return id, sess, nil
}

// CallNode sends one tool call to exactly nodeID. It never falls back to a
// different node: an unknown id is node_not_found and a known but stale node is
// node_offline (the selected-node HTTP path maps that to 409).
func (h *Hub) CallNode(ctx context.Context, nodeID, name string, args json.RawMessage) (string, json.RawMessage, error) {
	id, err := protocol.NormalizeNodeID(nodeID)
	if err != nil {
		return "", nil, &LinkError{CodeName: "args_invalid", Msg: err.Error()}
	}
	n, sess, why := h.selectNode(id)
	if sess == nil {
		code := CodeNodeOffline
		if n == nil {
			code = protocol.CodeNodeNotFound
		}
		return id, nil, &LinkError{CodeName: code, Msg: why}
	}
	return h.callSession(ctx, id, sess, name, args)
}

// callSession performs the frame round-trip on a session that was already
// selected. Keeping this separate makes Call and CallNode share one timeout and
// one result path.
func (h *Hub) callSession(ctx context.Context, id string, sess *session, name string, args json.RawMessage) (string, json.RawMessage, error) {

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

// selectNode returns the selected node row and session. n is nil only for an
// id the hub has never seen; a known node with no live session returns n with a
// nil session so the caller can answer "offline" instead of "unknown".
func (h *Hub) selectNode(id string) (*node, *session, string) {
	now := h.now()
	h.mu.RLock()
	defer h.mu.RUnlock()
	n := h.nodes[id]
	if n == nil {
		return nil, nil, "node " + id + " is not connected to this panel"
	}
	if n.sess == nil {
		return n, nil, "node " + id + " is offline"
	}
	if now.Sub(n.lastSeen) > h.offlineAfter {
		return n, nil, fmt.Sprintf("node %s is offline (last seen %.0fs ago)",
			id, now.Sub(n.lastSeen).Seconds())
	}
	return n, n.sess, ""
}

// pick returns the session of the freshest node that is still online, plus a
// reason when there is none (so the AI gets "stale" rather than "missing").
//
// It is not a routing decision any more: Call, CallHome, CallNode, the job path
// and the terminal all select a node explicitly. Only Online() (and therefore
// the executor's readiness check) still asks "is anything connected", which is
// what pick answers.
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
