package agentcore

import (
	"context"
	"encoding/json"

	"saopanel/pkg/protocol"
)

// enqueue is the best-effort path: metrics and heartbeats are disposable and
// must never stall a handler when the socket writer is behind.
func enqueue(out chan<- protocol.Frame, f protocol.Frame) {
	select {
	case out <- f:
	default:
	}
}

// sendFrame is enqueue with backpressure. Terminal answers (a job result) must
// not be dropped because the socket writer is a moment behind.
func sendFrame(ctx context.Context, out chan<- protocol.Frame, f protocol.Frame) {
	select {
	case out <- f:
	case <-ctx.Done():
	}
}

// hostInfoFrame wraps the collector snapshot.
func hostInfoFrame(id string, snap protocol.Snapshot) protocol.Frame {
	raw, err := json.Marshal(snap)
	if err != nil {
		return protocol.Frame{Type: protocol.TypeToolResult, ID: id, ToolResult: &protocol.ToolResult{
			OK: false, Code: "internal", Msg: err.Error(),
		}}
	}
	return protocol.Frame{Type: protocol.TypeToolResult, ID: id, ToolResult: &protocol.ToolResult{OK: true, Data: raw}}
}
