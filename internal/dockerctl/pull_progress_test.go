package dockerctl

import (
	"testing"

	"saopanel/pkg/protocol"
)

func TestPullProgressFoldsLayers(t *testing.T) {
	tracker := newPullTracker("alpine:3.20")
	tracker.apply(pullItemFor("a", "Pulling fs layer", 0, 0))
	tracker.apply(pullItemFor("a", "Downloading", 30, 100))
	tracker.apply(pullItemFor("b", "Downloading", 10, 50))
	snap := tracker.snapshot()
	if snap.LayersTotal != 2 || snap.BytesCurrent != 40 || snap.BytesTotal != 150 ||
		snap.Phase != protocol.DockerPullPhaseDownloading {
		t.Fatalf("snapshot = %+v", snap)
	}
	if snap.Percent <= 0 || snap.Percent >= 100 {
		t.Fatalf("percent = %v", snap.Percent)
	}
	tracker.apply(pullItemFor("a", "Extracting", 100, 100))
	tracker.apply(pullItemFor("a", "Pull complete", 100, 100))
	snap = tracker.snapshot()
	if snap.LayersDone != 1 || snap.Phase != protocol.DockerPullPhaseExtracting {
		t.Fatalf("after complete = %+v", snap)
	}
	if snap.Percent >= 100 {
		t.Fatalf("a running pull must not read 100%%: %v", snap.Percent)
	}
}

func pullItemFor(id, status string, current, total int64) pullItem {
	return pullItemDetail(id, status, current, total, "")
}

func pullItemDetail(id, status string, current, total int64, units string) pullItem {
	item := pullItem{ID: id, Status: status}
	item.Detail.Current = current
	item.Detail.Total = total
	item.Detail.Units = units
	return item
}

// The daemon's real stream (captured from Docker 29.10.1) puts a tag in the
// first line's id, hides counts with {"hidecounts":true}, and reports
// extraction in seconds. None of those may create a phantom layer or a byte.
func TestPullTrackerFollowsRealStream(t *testing.T) {
	tracker := newPullTracker("alpine:3.19")
	for _, item := range []pullItem{
		{Status: "Pulling from library/alpine", ID: "3.19"},
		pullItemFor("17a3", "Pulling fs layer", 0, 0),
		{Status: "Download complete", ID: "fd18"},
		pullItemFor("17a3", "Downloading", 3419815, 3419815),
		{Status: "Download complete", ID: "17a3"},
		pullItemDetail("17a3", "Extracting", 1, 0, "s"),
		{Status: "Pull complete", ID: "17a3"},
		{Status: "Pull complete", ID: "fd18"},
		{Status: "Digest: sha256:abc"},
	} {
		tracker.apply(item)
	}
	snap := tracker.snapshot()
	if snap.LayersTotal != 2 || snap.LayersDone != 2 {
		t.Fatalf("layers = %d/%d, want 2/2", snap.LayersDone, snap.LayersTotal)
	}
	if snap.BytesTotal != 3419815 || snap.BytesCurrent != 3419815 {
		t.Fatalf("bytes = %d/%d", snap.BytesCurrent, snap.BytesTotal)
	}
	if snap.Phase != protocol.DockerPullPhaseExtracting {
		t.Fatalf("phase = %s", snap.Phase)
	}
}
