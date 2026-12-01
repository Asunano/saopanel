package nodehub

import (
	"testing"
	"time"

	"saopanel/pkg/protocol"
)

func TestHistorySinceKeepsRingOrder(t *testing.T) {
	h := New(Options{RingPoints: 3})
	ring := newSnapshotRing(3)
	for _, ts := range []int64{100, 200, 300} {
		ring.add(protocol.Snapshot{TakenAt: ts})
	}
	h.nodes["n1"] = &node{id: "n1", ring: ring}

	points := h.HistorySince("n1", time.Unix(200, 0))
	if len(points) != 2 || points[0].TakenAt != 200 || points[1].TakenAt != 300 {
		t.Fatalf("points = %+v", points)
	}
}
