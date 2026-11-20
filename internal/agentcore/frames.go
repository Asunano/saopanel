package agentcore

import (
	"context"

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
