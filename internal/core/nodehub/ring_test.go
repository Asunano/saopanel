package nodehub

import (
	"testing"

	"saopanel/pkg/protocol"
)

func TestSnapshotRingKeepsNewestPoints(t *testing.T) {
	r := newSnapshotRing(720)
	for i := 0; i < 800; i++ {
		r.add(protocol.Snapshot{TakenAt: int64(i)})
	}
	got := r.list()
	if len(got) != 720 {
		t.Fatalf("len = %d, want 720", len(got))
	}
	if got[0].TakenAt != 80 || got[len(got)-1].TakenAt != 799 {
		t.Fatalf("window = [%d..%d], want [80..799]", got[0].TakenAt, got[len(got)-1].TakenAt)
	}
	if r.len() != 720 {
		t.Fatalf("len() = %d", r.len())
	}
}

func TestSnapshotRingPartialWindowIsOldestFirst(t *testing.T) {
	r := newSnapshotRing(4)
	for i := 0; i < 3; i++ {
		r.add(protocol.Snapshot{TakenAt: int64(i)})
	}
	got := r.list()
	if len(got) != 3 || got[0].TakenAt != 0 || got[2].TakenAt != 2 {
		t.Fatalf("window = %+v", got)
	}
}

func TestSnapshotRingDisabled(t *testing.T) {
	var r *snapshotRing
	r.add(protocol.Snapshot{TakenAt: 1})
	if r.list() != nil || r.len() != 0 {
		t.Fatal("nil ring must stay empty")
	}
}
