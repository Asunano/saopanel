package dockerctl

// Push progress. The daemon streams one line per layer event, exactly like a
// pull; only the status words differ.

import (
	"strings"

	"saopanel/pkg/protocol"
)

type pushItem struct {
	Status         string `json:"status"`
	Error          string `json:"error"`
	ID             string `json:"id"`
	ProgressDetail struct {
		Current int64 `json:"current"`
		Total   int64 `json:"total"`
	} `json:"progressDetail"`
	ErrorDetail struct {
		Message string `json:"message"`
	} `json:"errorDetail"`
}

type pushTracker struct {
	ref    string
	host   string
	layers map[string]*pullLayer
	phase  string
	status string
}

func newPushTracker(ref, host string) *pushTracker {
	return &pushTracker{
		ref: ref, host: host, layers: map[string]*pullLayer{},
		phase: protocol.DockerPushPhasePreparing,
	}
}

func (t *pushTracker) apply(item pushItem) {
	status := strings.TrimSpace(item.Status)
	if status != "" {
		t.status = status
	}
	if item.ID == "" {
		return
	}
	layer := t.layers[item.ID]
	if layer == nil {
		layer = &pullLayer{}
		t.layers[item.ID] = layer
	}
	if item.ProgressDetail.Total > 0 {
		layer.total = item.ProgressDetail.Total
	}
	if item.ProgressDetail.Current > layer.current {
		layer.current = item.ProgressDetail.Current
	}
	switch status {
	case "Pushed", "Layer already exists", "Mounted from":
		layer.done = true
		if layer.total == 0 {
			layer.current = 0
		}
	case "Pushing", "Preparing", "Waiting", "Pushing layer":
		t.phase = protocol.DockerPushPhasePushing
	}
}

func (t *pushTracker) snapshot() protocol.DockerPushProgress {
	out := protocol.DockerPushProgress{
		Reference: t.ref, Registry: t.host, Running: true, Phase: t.phase,
		Status: t.status, LayersTotal: len(t.layers),
	}
	for _, layer := range t.layers {
		out.BytesCurrent += layer.current
		out.BytesTotal += layer.total
		if layer.done {
			out.LayersDone++
		}
	}
	out.Percent = pushPercent(out)
	return out
}

func pushPercent(p protocol.DockerPushProgress) float64 {
	var percent float64
	switch {
	case p.BytesTotal > 0:
		percent = float64(p.BytesCurrent) / float64(p.BytesTotal) * 100
	case p.LayersTotal > 0:
		percent = float64(p.LayersDone) / float64(p.LayersTotal) * 100
	}
	if percent > 99.5 {
		percent = 99.5
	}
	if percent < 0 {
		return 0
	}
	return percent
}
