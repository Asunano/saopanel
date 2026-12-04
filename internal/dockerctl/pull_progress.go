package dockerctl

// Pull progress. The daemon streams one JSON line per layer event; the numbers
// the page needs are "how much of how many bytes" and "which phase". Both are
// derived here so the agent can store one snapshot instead of a layer table.

import (
	"strings"

	"saopanel/pkg/protocol"
)

// pullItem is one line of /images/create.
type pullItem struct {
	Status string `json:"status"`
	Error  string `json:"error"`
	ID     string `json:"id"`
	Detail struct {
		Current int64  `json:"current"`
		Total   int64  `json:"total"`
		Units   string `json:"units"`
	} `json:"progressDetail"`
	Aux struct {
		ID string `json:"ID"`
	} `json:"aux"`
}

type pullLayer struct {
	current int64
	total   int64
	done    bool
}

// pullTracker folds the stream into a snapshot. It is not safe for concurrent
// use; the pull loop owns it.
type pullTracker struct {
	ref    string
	layers map[string]*pullLayer
	phase  string
	status string
}

func newPullTracker(ref string) *pullTracker {
	return &pullTracker{
		ref: ref, layers: map[string]*pullLayer{},
		phase: protocol.DockerPullPhaseResolving,
	}
}

// layerStatuses are the lines that describe a layer. "Pulling from X" and
// "Digest:" carry an id too, but the id there is a tag, and counting it would
// invent a layer that never completes.
var layerStatuses = map[string]bool{
	"Pulling fs layer": true, "Waiting": true, "Downloading": true,
	"Verifying Checksum": true, "Download complete": true, "Extracting": true,
	"Pull complete": true, "Already exists": true,
}

func (t *pullTracker) apply(item pullItem) {
	status := strings.TrimSpace(item.Status)
	if item.ID == "" || !layerStatuses[status] {
		if status != "" {
			t.status = status
		}
		return
	}
	layer := t.layers[item.ID]
	if layer == nil {
		layer = &pullLayer{}
		t.layers[item.ID] = layer
	}
	// Extracting reports seconds with units "s"; only byte counts may enter the
	// byte totals.
	if item.Detail.Units == "" {
		if item.Detail.Total > 0 {
			layer.total = item.Detail.Total
		}
		if item.Detail.Current > layer.current {
			layer.current = item.Detail.Current
		}
	}
	switch status {
	case "Downloading", "Verifying Checksum", "Download complete", "Pulling fs layer", "Waiting":
		if t.phase == protocol.DockerPullPhaseResolving {
			t.phase = protocol.DockerPullPhaseDownloading
		}
	case "Extracting":
		t.phase = protocol.DockerPullPhaseExtracting
	case "Pull complete", "Already exists":
		layer.done = true
		if layer.total > 0 {
			layer.current = layer.total
		}
		if t.phase != protocol.DockerPullPhaseExtracting {
			t.phase = protocol.DockerPullPhaseExtracting
		}
	}
	t.status = status
}

func (t *pullTracker) snapshot() protocol.DockerPullProgress {
	out := protocol.DockerPullProgress{
		Reference: t.ref, Running: true, Phase: t.phase, Status: t.status,
		LayersTotal: len(t.layers),
	}
	for _, layer := range t.layers {
		out.BytesCurrent += layer.current
		out.BytesTotal += layer.total
		if layer.done {
			out.LayersDone++
		}
	}
	out.Percent = pullPercent(out)
	return out
}

// pullPercent prefers bytes, falls back to finished layers, and never claims a
// pull is finished while it is still running.
func pullPercent(p protocol.DockerPullProgress) float64 {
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
