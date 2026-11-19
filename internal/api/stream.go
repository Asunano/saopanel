package api

import (
	"context"
	"errors"
	"net/http"
	"time"

	"saopanel/internal/core/nodehub"
	"saopanel/internal/core/sse"
)

// handleStreamMetrics is the dashboard's live feed. One event per second, one
// bounded queue per connection: the collector is never slowed down by a tab
// that stopped reading (01 §1.7).
func (o Options) handleStreamMetrics(w http.ResponseWriter, r *http.Request) {
	if o.Streams == nil || o.Nodes == nil {
		writeError(w, http.StatusServiceUnavailable, "internal", "stream is not wired")
		return
	}
	node := r.URL.Query().Get("node")
	key := node
	if key == "" {
		key = "all"
	}
	err := sse.Serve(w, r, o.Streams, key, sse.Metrics, o.Logger,
		func(ctx context.Context, send func(sse.Event)) {
			emit := func() {
				send(sse.Event{Name: "metrics", Data: map[string]any{
					"ts":    time.Now().Unix(),
					"nodes": filterNodes(o.Nodes.List(), node),
				}})
			}
			emit()
			ticker := time.NewTicker(time.Second)
			defer ticker.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
					emit()
				}
			}
		})
	if errors.Is(err, sse.ErrTooMany) {
		writeError(w, http.StatusTooManyRequests, "rate_limited", "too many streams for this node")
	}
}

func filterNodes(list []nodehub.NodeView, node string) []nodehub.NodeView {
	if node == "" {
		return list
	}
	out := make([]nodehub.NodeView, 0, 1)
	for _, n := range list {
		if n.ID == node {
			out = append(out, n)
		}
	}
	return out
}
